// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// acceptCounter is a bare TCP core listener that records the remote
// address of every accepted connection, so a test can prove whether a
// /readyz verdict dialed the core.
type acceptCounter struct {
	ln    net.Listener
	mu    sync.Mutex
	addrs []string
}

func newAcceptCounter(t *testing.T) *acceptCounter {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen core: %v", err)
	}
	c := &acceptCounter{ln: ln}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			c.mu.Lock()
			c.addrs = append(c.addrs, conn.RemoteAddr().String())
			c.mu.Unlock()
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return c
}

// sentinel dials the core itself and waits until that connection is
// accepted. Accepts drain the backlog in arrival order, so once the
// sentinel lands every earlier dial (a probe's, if any) is counted too.
func (c *acceptCounter) sentinel(t *testing.T) int {
	t.Helper()
	conn, err := net.Dial("tcp", c.ln.Addr().String())
	if err != nil {
		t.Fatalf("sentinel dial: %v", err)
	}
	defer conn.Close()
	local := conn.LocalAddr().String()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for i, a := range c.addrs {
			if a == local {
				c.mu.Unlock()
				return i + 1
			}
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("sentinel connection %s never accepted", local)
	return 0
}

func drainGet(t *testing.T, h http.Handler, path string) (int, []byte) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	body, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		t.Fatalf("read %s body: %v", path, err)
	}
	return rec.Code, body
}

// TestDrainReadyzAnswersDrainingWithoutCoreDial pins the readiness half
// of the graceful drain (eshu-hq/eshu-api#499): before BeginDrain a
// reachable core reads ready; after it /readyz answers the 503
// not-ready body with reason draining, never dials the core, and files
// the not_ready/draining verdict, while /health keeps its exact bytes.
func TestDrainReadyzAnswersDrainingWithoutCoreDial(t *testing.T) {
	t.Parallel()

	core := newAcceptCounter(t)
	srv := NewServer("http://"+core.ln.Addr().String(), skeletonTestKey)
	h := srv.Handler(DefaultV0Sunset)

	healthCode, healthBefore := drainGet(t, h, "/health")
	if healthCode != http.StatusOK {
		t.Fatalf("GET /health before drain = %d, want 200", healthCode)
	}
	if code, body := drainGet(t, h, "/readyz"); code != http.StatusOK {
		t.Fatalf("GET /readyz before drain = %d (%s), want 200", code, body)
	}
	if got := core.sentinel(t); got != 2 {
		t.Fatalf("core accepts after ready probe + sentinel = %d, want 2 (the probe dials while not draining)", got)
	}

	srv.BeginDrain()
	srv.BeginDrain() // idempotent

	code, body := drainGet(t, h, "/readyz")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz after BeginDrain = %d, want 503", code)
	}
	want := `{"service":"eshu-api","probe":"readyz","status":"unavailable","details":{"reason":"draining"}}`
	if got := string(bytes.TrimSpace(body)); got != want {
		t.Errorf("GET /readyz after BeginDrain body = %s, want %s", got, want)
	}
	if got := core.sentinel(t); got != 3 {
		t.Errorf("core accepts after draining probe + sentinel = %d, want 3 (a draining probe must not dial the core)", got)
	}

	if got := srv.telemetry.snapshot().readiness[readinessNotReady][reasonDraining]; got != 1 {
		t.Errorf("readiness[not_ready][draining] = %d, want 1 (snapshot %v)", got, srv.telemetry.snapshot().readiness)
	}
	if rendered := srv.telemetry.render(); !strings.Contains(rendered, `eshu_api_readiness_total{result="not_ready",reason="draining"} 1`) {
		t.Errorf("/metrics lacks the draining row:\n%s", rendered)
	}

	healthCode, healthAfter := drainGet(t, h, "/health")
	if healthCode != http.StatusOK || !bytes.Equal(healthBefore, healthAfter) {
		t.Errorf("GET /health after drain = %d %s, want 200 with unchanged bytes %s", healthCode, healthAfter, healthBefore)
	}
}

// TestDrainBeginDrainConcurrent pins BeginDrain as safe for concurrent
// use with in-flight probes (run under -race).
func TestDrainBeginDrainConcurrent(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://127.0.0.1:1", skeletonTestKey)
	h := srv.Handler(DefaultV0Sunset)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() { defer wg.Done(); srv.BeginDrain() }()
		go func() { defer wg.Done(); drainGet(t, h, "/readyz") }()
	}
	wg.Wait()
	if code, _ := drainGet(t, h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz after concurrent BeginDrain = %d, want 503", code)
	}
	if got := srv.telemetry.snapshot().readiness[readinessNotReady][reasonDraining]; got == 0 {
		t.Errorf("readiness[not_ready][draining] = 0 after drain, want at least the final probe")
	}
}
