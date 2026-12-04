// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// contentLatencyDSNEnv gates TestContentPointReadsLatencyTable. It is
// not the live-proof DSN on purpose: no CI lane runs this measurement
// (its name matches neither '^TestContent.*Live$' nor 'Live'), and the
// live-proof registration walk only tracks the live-proof DSN.
const contentLatencyDSNEnv = "ESHU_CONTENT_LATENCY_PG_DSN"

// contentLatencyOps are the measured requests: one 200 row per point
// read route.
var contentLatencyOps = []struct{ route, body string }{
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":2,"end_line":5}`},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main"}`},
}

// contentLatencyRelayFirstEnv set to "1" measures the relay lane before
// the local lane, so repeat runs can alternate the order.
const contentLatencyRelayFirstEnv = "ESHU_CONTENT_LATENCY_RELAY_FIRST"

// Measurement shape: per cell, contentLatencyWarmup warm-up calls then
// contentLatencySamples timed calls, both sequential or both spread over
// the cell's callers (1 or contentLatencyWorkers goroutines).
const (
	contentLatencyWarmup  = 50
	contentLatencySamples = 512
	contentLatencyWorkers = 16
)

// TestContentPointReadsLatencyTable measures per-op p50 and p95 for the
// local lane against the relay, with the reader pool at 2 and 4
// connections, sequential and at contentLatencyWorkers concurrent
// callers, and per cell the sql.DBStats deltas over the timed calls: the
// reader pool's WaitCount and WaitDuration on the local lane, the
// reference pool's WaitCount and MaxIdleClosed on the relay. It is a
// measurement, not a gate: it fails only when a
// call answers anything but 200 or the lane touches the wrong side. The
// boundary is dest's ServeHTTP in process (request log included). The
// local lane reads through the manifest role's reader pool; the relay
// forwards over loopback HTTP to the reference library mux (core-api's
// chain over a superuser pool sized like core-api's, see
// contentRefMaxOpenConns), so relay numbers carry no network and no
// load from other core traffic, and the relay never opens the reader
// pool. The corpus is the small live-harness corpus. Run:
//
//	ESHU_CONTENT_LATENCY_PG_DSN=postgres://... go test ./cmd/eshu-api/ \
//	  -run '^TestContentPointReadsLatencyTable$' -count=1 -v
func TestContentPointReadsLatencyTable(t *testing.T) {
	base := strings.TrimSpace(os.Getenv(contentLatencyDSNEnv))
	if base == "" {
		t.Skip(contentLatencyDSNEnv + " unset: the latency table is a manual measurement")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	t.Logf("| op | lane | max conns | callers | p50 ms | p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |")
	t.Logf("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	lanes := []bool{true, false}
	if os.Getenv(contentLatencyRelayFirstEnv) == "1" {
		slices.Reverse(lanes)
	}
	for _, op := range contentLatencyOps {
		for _, conns := range []int{2, 4} {
			for _, local := range lanes {
				env := onlyContentFlag(op.route, strconv.FormatBool(local))
				env[contentread.MaxConnsEnv] = strconv.Itoa(conns)
				d := h.dest(t, contentDestOptions{env: env, coreDown: local})
				for _, callers := range []int{1, contentLatencyWorkers} {
					t.Logf("%s", measureContentCell(t, d, h.refDB, op.route, op.body, local, conns, callers))
				}
			}
		}
	}
}

// measureContentCell runs one cell and returns its table row.
func measureContentCell(t *testing.T, d *contentDest, refDB *sql.DB, route, body string, local bool, conns, callers int) string {
	t.Helper()
	coreBefore, libraryBefore := d.coreHits.Load(), d.libraryHits.Load()
	call := func() time.Duration {
		req := contentLivePost(route, body)
		req.Header.Set("X-Correlation-ID", contentDestCorrelationID)
		start := time.Now()
		rec := serveContentLive(d.handler, req)
		elapsed := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Errorf("POST %s (local %v) = %d, want 200", route, local, rec.Code)
		}
		return elapsed
	}
	contentFanOut(callers, contentLatencyWarmup, call)
	var reader sql.DBStats
	if d.rt != nil && d.rt.db != nil {
		reader = d.rt.db.Stats()
	}
	ref := refDB.Stats()
	samples := contentFanOut(callers, contentLatencySamples, call)
	pool, poolDur := "n/a (reader pool not opened)", "n/a"
	if d.rt != nil && d.rt.db != nil {
		s := d.rt.db.Stats()
		pool = strconv.FormatInt(s.WaitCount-reader.WaitCount, 10)
		poolDur = (s.WaitDuration - reader.WaitDuration).Round(time.Microsecond).String()
	}
	refWaits, refClosed := "n/a", "n/a"
	if !local {
		s := refDB.Stats()
		refWaits = strconv.FormatInt(s.WaitCount-ref.WaitCount, 10)
		refClosed = strconv.FormatInt(s.MaxIdleClosed-ref.MaxIdleClosed, 10)
	}
	calls := int32(contentLatencyWarmup + contentLatencySamples)
	wantCore, wantLibrary := int32(0), calls
	if !local {
		wantCore, wantLibrary = calls, 0
	}
	if core, library := d.coreHits.Load()-coreBefore, d.libraryHits.Load()-libraryBefore; core != wantCore || library != wantLibrary {
		t.Errorf("POST %s (local %v): core %d library %d over %d calls, want core %d library %d", route, local, core, library, calls, wantCore, wantLibrary)
	}
	slices.Sort(samples)
	lane := "relay"
	if local {
		lane = "local"
	}
	return fmt.Sprintf("| %s | %s | %d | %d | %.3f | %.3f | %s | %s | %s | %s |",
		strings.TrimPrefix(route, "/api/v0/content/"), lane, conns, callers,
		contentPercentileMS(samples, 50), contentPercentileMS(samples, 95), pool, poolDur, refWaits, refClosed)
}

// contentFanOut runs total calls spread evenly over callers goroutines
// and returns each call's duration.
func contentFanOut(callers, total int, call func() time.Duration) []time.Duration {
	samples := make([]time.Duration, 0, total)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := range callers {
		n := total / callers
		if w < total%callers {
			n++
		}
		wg.Go(func() {
			mine := make([]time.Duration, 0, n)
			for range n {
				mine = append(mine, call())
			}
			mu.Lock()
			samples = append(samples, mine...)
			mu.Unlock()
		})
	}
	wg.Wait()
	return samples
}

// contentPercentileMS is the nearest-rank percentile p of sorted, in
// milliseconds.
func contentPercentileMS(sorted []time.Duration, p int) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	return float64(sorted[max(rank, 1)-1].Microseconds()) / 1000
}
