// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestDrainCleanPathCountsAbandonedHandler pins the clean path when a
// tracked handler outlives Shutdown. Shutdown does not track a hijacked
// connection, so a handler still running after its hijack (the window
// abortRelayCopy opens) keeps the tracker above zero past the settle
// bound. The complete line must not claim a clean drain: it reports
// outcome abandoned with the remaining count, and the pools still close
// after the settle bound.
func TestDrainCleanPathCountsAbandonedHandler(t *testing.T) {
	t.Parallel()

	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
		close(entered)
		<-release
	})
	var handlerDone atomic.Bool
	rec := &poolRecorder{}
	cfg := drainConfig{budget: minDrainBudget, settle: 200 * time.Millisecond, poolClose: time.Second}
	hn := startDrain(t, h, nil, rec.pools(&handlerDone), cfg)
	go func() {
		if resp, err := http.Get(hn.base + "/hijack"); err == nil {
			_ = resp.Body.Close()
		}
	}()
	awaitSignal(t, entered, "the hijacking handler")
	hn.sigs <- syscall.SIGTERM

	if err := hn.wait(t, 10*time.Second); err != nil {
		t.Errorf("serve() = %v, want nil (the drain forced nothing)", err)
	}
	complete := hn.logs.one(t, "eshu-api drain complete")
	if complete["outcome"] != "abandoned" || logInt(complete, "abandoned_requests") != 1 || complete["level"] != "WARN" {
		t.Errorf("drain complete log = %v, want WARN outcome abandoned with abandoned_requests 1", complete)
	}
	if closed, _ := rec.snapshot(); len(closed) != 3 {
		t.Errorf("pools closed = %v, want all three after the settle bound", closed)
	}
}

// closeErrListener fails its Close with an error whose text must never
// reach the log.
type closeErrListener struct{ net.Listener }

var errListenerCloseText = errors.New("secret-net-layer-detail")

func (l closeErrListener) Close() error {
	_ = l.Listener.Close()
	return errListenerCloseText
}

// TestDrainShutdownErrorNotClean pins a non-deadline Shutdown error
// (http.Server.Shutdown returns the listener close error): the drain
// still completes, but the complete line reports outcome
// shutdown_error with the fixed label listener_close and none of the
// net-layer error text.
func TestDrainShutdownErrorNotClean(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	logs := &syncBuffer{}
	d := newDrainer(ln.Addr().String(), http.NotFoundHandler(), nil, nil, testDrainConfig(minDrainBudget, 0), slog.New(slog.NewJSONHandler(logs, nil)))
	sigs := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- d.serve(closeErrListener{ln}, sigs) }()
	// One answered request proves Serve is accepting before the signal.
	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatalf("GET before the drain: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	sigs <- syscall.SIGTERM

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve() = %v, want nil (no request was forced)", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return")
	}
	complete := logs.one(t, "eshu-api drain complete")
	if complete["outcome"] != "shutdown_error" || complete["shutdown_error"] != "listener_close" ||
		logInt(complete, "abandoned_requests") != 0 || complete["level"] != "WARN" {
		t.Errorf("drain complete log = %v, want WARN outcome shutdown_error, shutdown_error listener_close, abandoned 0", complete)
	}
	logs.mu.Lock()
	raw := logs.b.String()
	logs.mu.Unlock()
	if strings.Contains(raw, errListenerCloseText.Error()) {
		t.Errorf("drain logs carry the net-layer error text: %s", raw)
	}
}
