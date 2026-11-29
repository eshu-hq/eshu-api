// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// newLingerServer starts an httptest.Server for handler and closes it
// in t.Cleanup unless the caller already closed it. Use it instead of
// httptest.NewServer in this package's tests.
//
// Why (Refs eshu-hq/eshu-api#501): httptest.Server.Close closes idle
// keep-alive connections from the server side, so the server becomes
// the active closer and its socket sits in TIME_WAIT for 60s on the
// server's ephemeral port. The parity tables start two servers per leg
// across thousands of legs, and one `go test ./api` run peaked at about
// 13,500 TIME_WAIT sockets on 11,700 ports. With
// net.ipv4.ip_autobind_reuse=0 (the default) Linux counts those ports
// as taken for bind(port 0) and connect source-port selection, so
// concurrent runs on a shared host exhaust the 32768-60999 range and
// legs fail with EADDRINUSE or a 503 from an upstream that was never
// reached.
//
// The hook sets SO_LINGER {on, 0} while a connection is new or idle, so
// the close of an idle connection is an RST with no TIME_WAIT, and
// restores the default (SO_LINGER off) while a request is active, so a
// close after a reply still sends FIN and cannot drop unsent response
// bytes. A connection that goes idle after Close already started is
// closed by httptest before this hook runs and keeps one TIME_WAIT;
// that is the only server-side residue. Client-side closes still leave
// TIME_WAIT on the client's port; this helper does not change those.
func newLingerServer(t testing.TB, handler http.Handler) *httptest.Server {
	t.Helper()
	return startLingerServer(t, handler, nil)
}

// startLingerServer is newLingerServer with an optional observe hook
// that runs after the linger hook on every connection state change.
func startLingerServer(t testing.TB, handler http.Handler, observe func(net.Conn, http.ConnState)) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	// Set before Start: Start wraps Config.ConnState with httptest's
	// own connection tracking and calls this hook after it.
	srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew, http.StateIdle:
			setLinger(c, 0)
		case http.StateActive:
			setLinger(c, -1)
		}
		if observe != nil {
			observe(c, s)
		}
	}
	ln := &closeTrackingListener{Listener: srv.Listener}
	srv.Listener = ln
	srv.Start()
	// Skip a second Close: every Close, even a repeat, calls
	// http.DefaultTransport.CloseIdleConnections, which races any
	// in-flight DefaultTransport request in the process
	// (eshu-hq/eshu-api#490).
	t.Cleanup(func() {
		if !ln.closed.Load() {
			srv.Close()
		}
	})
	return srv
}

// closeTrackingListener records that httptest.Server.Close (which
// closes the listener first) has run.
type closeTrackingListener struct {
	net.Listener
	closed atomic.Bool
}

// Close marks the listener closed and closes it.
func (l *closeTrackingListener) Close() error {
	l.closed.Store(true)
	return l.Listener.Close()
}

// setLinger applies SetLinger to c, or to the conn a TLS wrapper holds.
// Errors are ignored: a conn closed concurrently by Server.Close fails
// the setsockopt, and the only cost of a miss is one TIME_WAIT socket.
func setLinger(c net.Conn, sec int) {
	if w, ok := c.(interface{ NetConn() net.Conn }); ok {
		c = w.NetConn()
	}
	if l, ok := c.(interface{ SetLinger(int) error }); ok {
		_ = l.SetLinger(sec)
	}
}
