// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// syncBuffer is a log sink safe to read while the drain goroutine
// writes to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// records decodes every JSON log line written so far.
func (s *syncBuffer) records(t *testing.T) []map[string]any {
	t.Helper()
	s.mu.Lock()
	raw := s.b.String()
	s.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

// find returns every record carrying msg.
func (s *syncBuffer) find(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, rec := range s.records(t) {
		if rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

// one returns the single record carrying msg, failing otherwise.
func (s *syncBuffer) one(t *testing.T, msg string) map[string]any {
	t.Helper()
	got := s.find(t, msg)
	if len(got) != 1 {
		t.Fatalf("log %q appears %d times, want once; logs: %v", msg, len(got), s.records(t))
	}
	return got[0]
}

// drainHarness runs one drainer over a real 127.0.0.1:0 listener with a
// test-owned signal channel standing in for signal.Notify.
type drainHarness struct {
	base string
	sigs chan os.Signal
	done chan error
	logs *syncBuffer
}

func startDrain(t *testing.T, h http.Handler, ready readinessFlipper, pools []poolCloser, cfg drainConfig) *drainHarness {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	logs := &syncBuffer{}
	d := newDrainer(ln.Addr().String(), h, ready, pools, cfg, slog.New(slog.NewJSONHandler(logs, nil)))
	hn := &drainHarness{base: "http://" + ln.Addr().String(), sigs: make(chan os.Signal, 2), done: make(chan error, 1), logs: logs}
	go func() { hn.done <- d.serve(ln, hn.sigs) }()
	t.Cleanup(func() {
		_ = d.srv.Close()
		select {
		case <-hn.done:
		case <-time.After(10 * time.Second):
		}
	})
	return hn
}

// wait returns serve's result, failing when it does not return in time.
func (h *drainHarness) wait(t *testing.T, within time.Duration) error {
	t.Helper()
	select {
	case err := <-h.done:
		h.done <- err
		return err
	case <-time.After(within):
		t.Fatalf("serve did not return within %s", within)
		return nil
	}
}

// waitListenerClosed polls until the drain's Shutdown has closed the
// listener, so the test knows the drain reached the Shutdown phase.
func (h *drainHarness) waitListenerClosed(t *testing.T) {
	t.Helper()
	addr := strings.TrimPrefix(h.base, "http://")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("listener %s still accepting 5s after the drain signal", addr)
}

// poolRecorder fakes the three backing pools and records close order.
type poolRecorder struct {
	mu     sync.Mutex
	closed []string
	// returned reports, per pool, whether the in-flight handler had
	// already returned when that pool closed.
	returned []bool
}

func (p *poolRecorder) pools(handlerDone *atomic.Bool) []poolCloser {
	var out []poolCloser
	for _, name := range []string{"graph_read", "auth_read", "admin_read"} {
		out = append(out, poolCloser{name: name, close: func(context.Context) {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.closed = append(p.closed, name)
			p.returned = append(p.returned, handlerDone == nil || handlerDone.Load())
		}})
	}
	return out
}

func (p *poolRecorder) snapshot() ([]string, []bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.closed...), append([]bool(nil), p.returned...)
}

func testDrainConfig(budget, delay time.Duration) drainConfig {
	return drainConfig{budget: budget, readinessDelay: delay, settle: 2 * time.Second, poolClose: time.Second}
}

func awaitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func logInt(rec map[string]any, key string) int {
	v, _ := rec[key].(float64)
	return int(v)
}

// TestDrainInFlightRequestCompletes is the first acceptance case of
// eshu-hq/eshu-api#499: a request in flight when the drain starts gets
// its full 200 after the listener has closed, serve returns nil, and
// every pool closes only after that handler returned, graph first.
func TestDrainInFlightRequestCompletes(t *testing.T) {
	t.Parallel()

	entered, release := make(chan struct{}), make(chan struct{})
	var handlerDone atomic.Bool
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		defer handlerDone.Store(true)
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "in-flight-body-complete")
	})
	rec := &poolRecorder{}
	hn := startDrain(t, h, nil, rec.pools(&handlerDone), testDrainConfig(10*time.Second, 0))

	type result struct {
		code int
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		resp, err := http.Get(hn.base + "/slow")
		if err != nil {
			got <- result{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		got <- result{code: resp.StatusCode, body: string(body), err: err}
	}()
	awaitSignal(t, entered, "the in-flight handler")
	hn.sigs <- syscall.SIGTERM
	hn.waitListenerClosed(t)
	close(release)

	res := <-got
	if res.err != nil || res.code != http.StatusOK || res.body != "in-flight-body-complete" {
		t.Errorf("in-flight request = %d %q (err %v), want 200 with the full body", res.code, res.body, res.err)
	}
	if err := hn.wait(t, 10*time.Second); err != nil {
		t.Errorf("serve() = %v, want nil after a clean drain", err)
	}
	closed, returned := rec.snapshot()
	if strings.Join(closed, ",") != "graph_read,auth_read,admin_read" {
		t.Errorf("pool close order = %v, want graph_read, auth_read, admin_read", closed)
	}
	for i, ok := range returned {
		if !ok {
			t.Errorf("pool %s closed before the in-flight handler returned", closed[i])
		}
	}
	started := hn.logs.one(t, "eshu-api drain started")
	if started["signal"] != "SIGTERM" || logInt(started, "inflight") != 1 || logInt(started, "drain_budget_ms") != 10000 {
		t.Errorf("drain started log = %v, want signal SIGTERM, inflight 1, drain_budget_ms 10000", started)
	}
	complete := hn.logs.one(t, "eshu-api drain complete")
	if complete["outcome"] != "clean" || logInt(complete, "inflight_at_shutdown") != 1 || complete["level"] != "INFO" ||
		logInt(complete, "abandoned_requests") != 0 || complete["shutdown_error"] != "none" {
		t.Errorf("drain complete log = %v, want INFO outcome clean, inflight_at_shutdown 1, abandoned 0, shutdown_error none", complete)
	}
	if forced := hn.logs.find(t, "eshu-api drain forced"); len(forced) != 0 {
		t.Errorf("clean drain logged a forced line: %v", forced)
	}
}

// TestDrainReadinessFalseImmediately is the second acceptance case:
// the first signal turns /readyz into the 503 draining verdict at once,
// while the listener stays open through the readiness delay and other
// requests keep their normal answers.
func TestDrainReadinessFalseImmediately(t *testing.T) {
	t.Parallel()

	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(core.Close)
	apiSrv := api.NewServer("test-shared-key")
	hn := startDrain(t, apiSrv.Handler(api.DefaultV0Sunset), apiSrv, nil, testDrainConfig(minDrainBudget, 30*time.Second))
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}

	get := func(path string) (int, string) {
		resp, err := client.Get(hn.base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := get("/readyz"); code != http.StatusOK {
		t.Fatalf("GET /readyz before the drain = %d %s, want 200", code, body)
	}
	hn.sigs <- syscall.SIGTERM

	deadline := time.Now().Add(5 * time.Second)
	code, body := get("/readyz")
	for code != http.StatusServiceUnavailable && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		code, body = get("/readyz")
	}
	if code != http.StatusServiceUnavailable || !strings.Contains(body, `"reason":"draining"`) {
		t.Fatalf("GET /readyz after the signal = %d %s, want 503 with reason draining", code, body)
	}
	if code, _ := get("/health"); code != http.StatusOK {
		t.Errorf("GET /health during the readiness delay = %d, want 200 (still served)", code)
	}

	hn.sigs <- syscall.SIGTERM
	if err := hn.wait(t, 10*time.Second); !errors.Is(err, errDrainForced) {
		t.Errorf("serve() after a second signal in the delay = %v, want errDrainForced", err)
	}
	forced := hn.logs.one(t, "eshu-api drain forced")
	if forced["reason"] != "second_signal" || logInt(forced, "forced_requests") != 0 {
		t.Errorf("drain forced log = %v, want reason second_signal with forced_requests 0", forced)
	}
}

// TestDrainBudgetExceededForcesClose is the third acceptance case: a
// POST whose body never finishes outlives the Shutdown budget; the
// forced close cancels its context with errDrainForced as the cause,
// counts it, logs the ERROR line, and serve returns errDrainForced.
func TestDrainBudgetExceededForcesClose(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	cause := make(chan error, 1)
	h := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		cause <- context.Cause(r.Context())
	})
	hn := startDrain(t, h, nil, nil, testDrainConfig(200*time.Millisecond, 0))

	// A raw connection, so the client side never blocks on its own
	// body writer: it sends the header and a partial body, then reads
	// what the server answers (nothing, once the connection closes).
	conn, err := net.Dial("tcp", strings.TrimPrefix(hn.base, "http://"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := io.WriteString(conn, "POST /stuck HTTP/1.1\r\nHost: drain\r\nContent-Length: 1048576\r\n\r\npartial"); err != nil {
		t.Fatalf("write partial request: %v", err)
	}
	// ReadAll returns on EOF or a reset: either way the connection
	// closed, and the server must have written no response at all.
	clientGot := make(chan []byte, 1)
	go func() {
		got, _ := io.ReadAll(conn)
		clientGot <- got
	}()
	awaitSignal(t, entered, "the stuck POST handler")
	hn.sigs <- syscall.SIGTERM

	if err := hn.wait(t, 10*time.Second); !errors.Is(err, errDrainForced) {
		t.Fatalf("serve() = %v, want errDrainForced after the budget", err)
	}
	select {
	case got := <-cause:
		if !errors.Is(got, errDrainForced) {
			t.Errorf("handler context cause = %v, want errDrainForced", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("forced close never cancelled the handler context")
	}
	select {
	case got := <-clientGot:
		if len(got) != 0 {
			t.Errorf("client read %q, want a connection closed with no response", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client never saw the connection close")
	}
	forced := hn.logs.one(t, "eshu-api drain forced")
	if forced["level"] != "ERROR" || forced["reason"] != "budget_exceeded" || logInt(forced, "forced_requests") != 1 ||
		logInt(forced, "abandoned_requests") != 0 || logInt(forced, "drain_budget_ms") != 200 {
		t.Errorf("drain forced log = %v, want ERROR budget_exceeded, forced 1, abandoned 0, budget 200", forced)
	}
}
