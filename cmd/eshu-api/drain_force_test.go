// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDrainAbandonedHandlerBoundsExit pins the worst case: a handler
// that ignores its cancelled context and a pool whose close blocks.
// The drain counts the handler as abandoned, logs the pool timeout for
// the blocked pool and every pool after it, and still returns within
// budget + settle + pool-close bounds.
func TestDrainAbandonedHandlerBoundsExit(t *testing.T) {
	t.Parallel()

	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	})
	poolRelease := make(chan struct{})
	t.Cleanup(func() { close(poolRelease) })
	graphClosed := make(chan struct{})
	pools := []poolCloser{
		{name: "graph_read", close: func(context.Context) { close(graphClosed) }},
		{name: "auth_read", close: func(context.Context) { <-poolRelease }},
		{name: "admin_read", close: func(context.Context) {}},
	}
	cfg := drainConfig{budget: 100 * time.Millisecond, settle: 200 * time.Millisecond, poolClose: 300 * time.Millisecond}
	hn := startDrain(t, h, nil, pools, cfg)

	go func() {
		if resp, err := http.Get(hn.base + "/hang"); err == nil {
			_ = resp.Body.Close()
		}
	}()
	awaitSignal(t, entered, "the hanging handler")
	start := time.Now()
	hn.sigs <- syscall.SIGTERM
	if err := hn.wait(t, 5*time.Second); !errors.Is(err, errDrainForced) {
		t.Fatalf("serve() = %v, want errDrainForced", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("drain took %s, want it bounded near budget+settle+pool close (600ms)", elapsed)
	}
	awaitSignal(t, graphClosed, "the graph pool close")
	forced := hn.logs.one(t, "eshu-api drain forced")
	if logInt(forced, "forced_requests") != 1 || logInt(forced, "abandoned_requests") != 1 || forced["reason"] != "budget_exceeded" {
		t.Errorf("drain forced log = %v, want forced 1, abandoned 1, budget_exceeded", forced)
	}
	var timedOut []string
	for _, rec := range hn.logs.find(t, "eshu-api pool close timed out") {
		if rec["level"] != "ERROR" {
			t.Errorf("pool timeout log level = %v, want ERROR", rec["level"])
		}
		timedOut = append(timedOut, rec["pool"].(string))
	}
	if got := strings.Join(timedOut, ","); got != "auth_read,admin_read" {
		t.Errorf("timed-out pools = %s, want auth_read,admin_read (blocked pool and the one after it)", got)
	}
}

// TestDrainSecondSignalForcesClose pins escalation during Shutdown: a
// second signal cuts the wait short, cancels the in-flight request
// with errDrainForced, and logs reason second_signal.
func TestDrainSecondSignalForcesClose(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	cause := make(chan error, 1)
	h := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		cause <- context.Cause(r.Context())
	})
	hn := startDrain(t, h, nil, nil, testDrainConfig(minDrainBudget, 0))
	go func() {
		if resp, err := http.Get(hn.base + "/wait"); err == nil {
			_ = resp.Body.Close()
		}
	}()
	awaitSignal(t, entered, "the in-flight handler")
	hn.sigs <- syscall.SIGTERM
	hn.waitListenerClosed(t)
	hn.sigs <- syscall.SIGINT

	if err := hn.wait(t, 10*time.Second); !errors.Is(err, errDrainForced) {
		t.Fatalf("serve() = %v, want errDrainForced on the second signal", err)
	}
	if got := <-cause; !errors.Is(got, errDrainForced) {
		t.Errorf("handler context cause = %v, want errDrainForced", got)
	}
	forced := hn.logs.one(t, "eshu-api drain forced")
	if forced["reason"] != "second_signal" || logInt(forced, "forced_requests") != 1 || logInt(forced, "abandoned_requests") != 0 {
		t.Errorf("drain forced log = %v, want second_signal, forced 1, abandoned 0", forced)
	}
	if started := hn.logs.one(t, "eshu-api drain started"); started["signal"] != "SIGTERM" {
		t.Errorf("drain started signal = %v, want SIGTERM (the first signal)", started["signal"])
	}
}

// failingListener fails its first Accept with a non-temporary error,
// the shape that makes http.Server.Serve return on its own.
type failingListener struct{ net.Listener }

var errAcceptBroken = errors.New("accept broken")

func (failingListener) Accept() (net.Conn, error) { return nil, errAcceptBroken }

// TestDrainServeFailureClosesPools pins the non-drain exit: a Serve
// failure closes every pool and returns the Serve error, with no drain
// log lines.
func TestDrainServeFailureClosesPools(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	rec := &poolRecorder{}
	logs := &syncBuffer{}
	d := newDrainer(ln.Addr().String(), http.NotFoundHandler(), nil, rec.pools(nil), testDrainConfig(minDrainBudget, 0), slog.New(slog.NewJSONHandler(logs, nil)))
	if err := d.serve(failingListener{ln}, nil); !errors.Is(err, errAcceptBroken) {
		t.Fatalf("serve() = %v, want the accept error", err)
	}
	if closed, _ := rec.snapshot(); strings.Join(closed, ",") != "graph_read,auth_read,admin_read" {
		t.Errorf("pools closed = %v, want all three in order", closed)
	}
	if recs := logs.records(t); len(recs) != 0 {
		t.Errorf("serve failure logged %v, want no drain lines", recs)
	}
}

// TestDrainRealSIGTERM runs the production path end to end through
// runWith (run with only the listener handed in): a real SIGTERM to this process, sent only after /health
// answered (so signal.Notify is registered), drains cleanly. Not
// parallel: it pins the environment and signals the test process.
func TestDrainRealSIGTERM(t *testing.T) {
	t.Setenv(apiKeyEnvVar, "test-shared-key")
	t.Setenv(drainReadinessDelayEnvVar, "0s")
	t.Setenv(drainBudgetEnvVar, "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(core.Close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	listen := func(network, address string) (net.Listener, error) {
		if network != "tcp" || address != addr {
			return nil, errors.New("unexpected listen " + network + " " + address)
		}
		return ln, nil
	}

	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- runWith([]string{"--addr", addr, "--core-base-url", core.URL}, slog.New(slog.NewJSONHandler(logs, nil)), listen)
	}()

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get("http://" + addr + "/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		select {
		case err := <-done:
			t.Fatalf("run() returned %v before serving", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("/health never answered 200")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run() after SIGTERM = %v, want nil (clean drain)", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run() did not return after SIGTERM")
	}
	if started := logs.one(t, "eshu-api drain started"); started["signal"] != "SIGTERM" {
		t.Errorf("drain started signal = %v, want SIGTERM", started["signal"])
	}
	if complete := logs.one(t, "eshu-api drain complete"); complete["outcome"] != "clean" {
		t.Errorf("drain complete = %v, want outcome clean", complete)
	}
}

// TestDrainSignalName pins the closed signal vocabulary.
func TestDrainSignalName(t *testing.T) {
	t.Parallel()

	for sig, want := range map[syscall.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT", syscall.SIGHUP: "other"} {
		if got := signalName(sig); got != want {
			t.Errorf("signalName(%v) = %q, want %q", sig, got, want)
		}
	}
}

// TestDrainTrackerCountsLateRequests pins the tracker under a request
// that begins while waitIdle already waits: the wait covers it.
func TestDrainTrackerCountsLateRequests(t *testing.T) {
	t.Parallel()

	tr := newInflightTracker()
	if !tr.waitIdle(time.Millisecond) {
		t.Fatal("waitIdle on an idle tracker = false, want true")
	}
	tr.begin()
	waited := make(chan bool, 1)
	go func() { waited <- tr.waitIdle(5 * time.Second) }()
	tr.begin() // late request while waitIdle waits
	tr.end()
	if tr.count() != 1 {
		t.Fatalf("count = %d, want 1", tr.count())
	}
	tr.end()
	if !<-waited {
		t.Error("waitIdle = false, want true once both requests ended")
	}
	tr.begin()
	if tr.waitIdle(20 * time.Millisecond) {
		t.Error("waitIdle with a request still in flight = true, want false at the bound")
	}
	tr.end()
}
