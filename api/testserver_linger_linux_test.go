// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestLingerServerLeavesNoServerTimeWait pins the #501 contract: when
// the helper's server is closed with an idle keep-alive connection, the
// server side leaves no socket on its port (an RST close frees it at
// once), while a plain httptest.Server (the control) leaves at least one
// socket on the way to TIME_WAIT (a CI runner has shown two, so the control
// is a lower bound; the helper's zero is exact). The observe hook waits for
// StateIdle so Close always takes the idle-connection path.
func TestLingerServerLeavesNoServerTimeWait(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skipf("no /proc/net/tcp: %v", err)
	}

	for _, tc := range []struct {
		name  string
		start func(http.Handler, func(net.Conn, http.ConnState)) *httptest.Server
		minTW int
		maxTW int // -1: unbounded
	}{
		{"plain httptest control", func(h http.Handler, observe func(net.Conn, http.ConnState)) *httptest.Server {
			srv := httptest.NewUnstartedServer(h)
			srv.Config.ConnState = observe
			srv.Start()
			return srv
		}, 1, -1},
		{"linger helper", func(h http.Handler, observe func(net.Conn, http.ConnState)) *httptest.Server {
			return startLingerServer(t, h, observe)
		}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idle := make(chan struct{}, 1)
			observe := func(_ net.Conn, s http.ConnState) {
				if s == http.StateIdle {
					select {
					case idle <- struct{}{}:
					default:
					}
				}
			}
			srv := tc.start(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "ok")
			}), observe)
			client := &http.Client{Transport: &http.Transport{}}
			res, err := client.Get(srv.URL)
			if err != nil {
				t.Fatalf("GET: %v", err)
			}
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
			select {
			case <-idle:
			case <-time.After(10 * time.Second):
				t.Fatal("server connection never reached StateIdle")
			}
			addr := srv.Listener.Addr().(*net.TCPAddr)
			srv.Close()
			got := activeCloseSocketsOn(t, addr)
			if got < tc.minTW || (tc.maxTW >= 0 && got > tc.maxTW) {
				t.Fatalf("server-side active-close sockets on %s = %d, want between %d and %d (-1 = no upper bound)", addr, got, tc.minTW, tc.maxTW)
			}
		})
	}
}

// TestLingerServerKeepsDefaultLingerWhileActive pins that an in-flight
// response runs with the kernel's default close (SO_LINGER off), so a
// close after the reply cannot discard unsent response bytes; only
// StateNew and StateIdle connections carry SO_LINGER on (with a zero timeout).
func TestLingerServerKeepsDefaultLingerWhileActive(t *testing.T) {
	t.Parallel()

	got := make(chan string, 8)
	observe := func(c net.Conn, s http.ConnState) {
		if s == http.StateActive || s == http.StateIdle {
			got <- fmt.Sprintf("%v=%s", s, socketLinger(t, c))
		}
	}
	srv := startLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}), observe)
	client := &http.Client{Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	res, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	for _, want := range []string{"active=off", "idle=on"} {
		select {
		case g := <-got:
			if g != want {
				t.Fatalf("linger = %q, want %q", g, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no state change, want %q", want)
		}
	}
}

// TestLingerServerCleanupClosesUnclosedServer pins the t.Cleanup
// safety net: a server the test never closes is closed when the test
// ends, so its port refuses connections afterwards.
func TestLingerServerCleanupClosesUnclosedServer(t *testing.T) {
	t.Parallel()

	var addr string
	t.Run("leaves server open", func(t *testing.T) {
		srv := newLingerServer(t, http.NotFoundHandler())
		addr = srv.Listener.Addr().String()
		if c, err := net.Dial("tcp", addr); err != nil {
			t.Fatalf("dial while open: %v", err)
		} else {
			_ = c.Close()
		}
	})
	if c, err := net.Dial("tcp", addr); err == nil {
		_ = c.Close()
		t.Fatalf("dial %s after cleanup succeeded, want refused", addr)
	}
}

// socketLinger reads SO_LINGER's l_onoff from the server side of c.
// GetsockoptInt reads the first int of struct linger (Linux copies
// min(optlen, sizeof(struct linger)) bytes); the l_linger value of 0 is
// what TestLingerServerLeavesNoServerTimeWait proves end to end.
func socketLinger(t *testing.T, c net.Conn) string {
	t.Helper()
	raw, err := c.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatalf("SyscallConn: %v", err)
	}
	var onoff int
	var gerr error
	if err := raw.Control(func(fd uintptr) {
		onoff, gerr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_LINGER)
	}); err != nil || gerr != nil {
		t.Fatalf("getsockopt SO_LINGER: %v %v", err, gerr)
	}
	if onoff == 0 {
		return "off"
	}
	return "on"
}

// activeCloseSocketsOn counts sockets on local port addr that the local
// side closed first and that end in TIME_WAIT: FIN_WAIT1 (04), FIN_WAIT2
// (05), TIME_WAIT (06), and CLOSING (0B). A FIN close sits in FIN_WAIT2
// until the client's transport closes its end, so counting only 06
// would race the client. Read from /proc/net/tcp (IPv4) or
// /proc/net/tcp6 (IPv6, httptest's fallback).
func activeCloseSocketsOn(t *testing.T, addr *net.TCPAddr) int {
	t.Helper()
	path := "/proc/net/tcp"
	if addr.IP.To4() == nil {
		path = "/proc/net/tcp6"
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	suffix := fmt.Sprintf(":%04X", addr.Port)
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// fields[1] is local_address (hex ip:port); fields[3] is st.
		if len(fields) > 3 && activeCloseStates[fields[3]] && strings.HasSuffix(fields[1], suffix) {
			n++
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return n
}

// activeCloseStates are the /proc/net/tcp st codes activeCloseSocketsOn
// counts.
var activeCloseStates = map[string]bool{"04": true, "05": true, "06": true, "0B": true}
