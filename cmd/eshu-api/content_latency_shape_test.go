// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Hermetic checks on the shape of the content latency measurement: the
// reference pool's ceiling and the caller fan-out both warm-up and
// timed calls run through.

import (
	"sync"
	"testing"
	"time"
)

func TestContentReferencePoolSizedLikeCore(t *testing.T) {
	// sql.Open is lazy: no server is contacted.
	db := openContentReferencePool(t, "postgres://nobody@127.0.0.1:1/none?sslmode=disable")
	if got := db.Stats().MaxOpenConnections; got != 30 {
		t.Errorf("reference pool MaxOpenConnections = %d, want core-api's 30", got)
	}
}

func TestContentFanOutRunsEveryCaller(t *testing.T) {
	const callers, total = 16, 50
	var mu sync.Mutex
	var started, running, peak int
	gate := make(chan struct{})
	samples := contentFanOut(callers, total, func() time.Duration {
		mu.Lock()
		started++
		running++
		peak = max(peak, running)
		if started == callers {
			close(gate)
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-time.After(10 * time.Second):
			t.Error("fewer concurrent calls than callers")
		}
		mu.Lock()
		running--
		mu.Unlock()
		return time.Millisecond
	})
	if len(samples) != total || started != total || peak != callers {
		t.Errorf("samples %d, calls %d, peak %d; want %d, %d, %d", len(samples), started, peak, total, total, callers)
	}
}
