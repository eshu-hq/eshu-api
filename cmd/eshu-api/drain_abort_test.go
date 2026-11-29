// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// readUntilClose reads everything conn delivers until EOF, a reset, or
// the deadline. A connection the server keeps open (a keep-alive after
// a response) ends at the deadline, so the bytes read decide the case.
func readUntilClose(conn net.Conn, within time.Duration) []byte {
	_ = conn.SetReadDeadline(time.Now().Add(within))
	got, _ := io.ReadAll(conn)
	return got
}

// TestDrainForcedCauseAbortsUnwrittenResponse pins the window between
// the forced close cancelling request contexts and srv.Close reaching
// the connection: a handler that returns on the errDrainForced cause
// without writing must not get net/http's implicit 200 with an empty
// body. The test opens that window deterministically by cancelling the
// base context without ever closing the server. The connection must be
// aborted, the tracker must still count the request out, and the abort
// must not print a panic stack through the server error log.
func TestDrainForcedCauseAbortsUnwrittenResponse(t *testing.T) {
	t.Parallel()

	entered, returned := make(chan struct{}), make(chan struct{})
	h := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		defer close(returned)
		close(entered)
		<-r.Context().Done()
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	d := newDrainer(ln.Addr().String(), h, nil, nil, testDrainConfig(minDrainBudget, 0), slog.New(slog.DiscardHandler))
	errLog := &syncBuffer{}
	d.srv.ErrorLog = log.New(errLog, "", 0)
	done := make(chan error, 1)
	go func() { done <- d.serve(ln, make(chan os.Signal)) }()
	t.Cleanup(func() {
		_ = d.srv.Close()
		<-done
	})

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := io.WriteString(conn, "GET /cut HTTP/1.1\r\nHost: drain\r\n\r\n"); err != nil {
		t.Fatalf("write request: %v", err)
	}
	awaitSignal(t, entered, "the in-flight handler")
	d.cancelBase(errDrainForced)
	awaitSignal(t, returned, "the handler return")

	if got := readUntilClose(conn, 3*time.Second); len(got) != 0 {
		t.Errorf("client read %q, want the connection aborted with no response", got)
	}
	if !d.tracker.waitIdle(2 * time.Second) {
		t.Errorf("tracker count = %d after the abort, want 0", d.tracker.count())
	}
	errLog.mu.Lock()
	logged := errLog.b.String()
	errLog.mu.Unlock()
	if strings.Contains(logged, "panic") {
		t.Errorf("server error log = %q, want no panic stack for the abort", logged)
	}
}

// TestDrainForcedGETNeverAnswers200 runs a GET through the whole forced
// path: a handler that returns on cancellation without writing outlives
// the budget and the client sees the connection end with no response,
// never a 200. It is an end-to-end smoke check; srv.Close usually wins
// the race on its own, so the deterministic guard for the abort panic is
// TestDrainForcedCauseAbortsUnwrittenResponse.
func TestDrainForcedGETNeverAnswers200(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	h := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	})
	hn := startDrain(t, h, nil, nil, testDrainConfig(200*time.Millisecond, 0))
	conn, err := net.Dial("tcp", strings.TrimPrefix(hn.base, "http://"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := io.WriteString(conn, "GET /cut HTTP/1.1\r\nHost: drain\r\n\r\n"); err != nil {
		t.Fatalf("write request: %v", err)
	}
	clientGot := make(chan []byte, 1)
	go func() { clientGot <- readUntilClose(conn, 10*time.Second) }()
	awaitSignal(t, entered, "the in-flight handler")
	hn.sigs <- syscall.SIGTERM

	if err := hn.wait(t, 10*time.Second); !errors.Is(err, errDrainForced) {
		t.Fatalf("serve() = %v, want errDrainForced after the budget", err)
	}
	select {
	case got := <-clientGot:
		if len(got) != 0 {
			t.Errorf("client read %q, want a connection closed with no response", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("client never saw the connection close")
	}
	forced := hn.logs.one(t, "eshu-api drain forced")
	if logInt(forced, "forced_requests") != 1 || logInt(forced, "abandoned_requests") != 0 {
		t.Errorf("drain forced log = %v, want forced 1, abandoned 0", forced)
	}
}
