// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// benchDeltaUnionRows is the fact-row count one benchmark read scans:
// large enough that per-call constants vanish from the per-row figure.
const benchDeltaUnionRows = 50000

// clonedFactRows serves staged fact records and hands each Scan fresh
// string copies, the way pgx allocates a new string per text column,
// so the per-row figure counts the scanned strings the reader interns.
type clonedFactRows struct{ deltaFakeRows }

func (r *clonedFactRows) Scan(dest ...any) error {
	if r.pos >= len(r.records) {
		return errDeltaFakeShape
	}
	rec := r.records[r.pos]
	cloned := make([]any, len(rec))
	for i, v := range rec {
		if s, ok := v.(string); ok {
			cloned[i] = strings.Clone(s)
			continue
		}
		cloned[i] = v
	}
	r.records[r.pos] = cloned
	return r.deltaFakeRows.Scan(dest...)
}

// benchDeltaPool answers the five statements with one delta-active
// scope over its base, the facts split between the two generations.
type benchDeltaPool struct{ facts [][]any }

func (p *benchDeltaPool) Query(_ context.Context, statement string, _ ...any) (pgx.Rows, error) {
	switch statement {
	case deltaUnionPrimaryQuery:
		return &deltaFakeRows{records: [][]any{{false}}}, nil
	case deltaUnionActiveGenerationsQuery:
		return &deltaFakeRows{records: [][]any{{"scope-0123456789abcdef", "gen-delta-0123456789abcdef0123456789", true, "c0ffee0123456789abcdef0123456789abcdef01"}}}, nil
	case deltaUnionActiveBaseQuery:
		return &deltaFakeRows{records: [][]any{{"scope-0123456789abcdef", "gen-base-0123456789abcdef01234567890"}}}, nil
	case deltaUnionActiveFactsQuery:
		staged := make([][]any, len(p.facts))
		copy(staged, p.facts)
		return &clonedFactRows{deltaFakeRows{records: staged}}, nil
	case deltaUnionActiveDeltaRepoQuery:
		return &deltaFakeRows{records: [][]any{{"scope-0123456789abcdef", `["src/pkg/file-1.go"]`, `[]`}}}, nil
	}
	return nil, fmt.Errorf("bench pool: unknown statement")
}

func (p *benchDeltaPool) Close() {}

// benchFacts builds realistic fact rows: a repo-relative path shared
// by ten rows (one file plus nine function entities) and a unique
// stable key per row, the shape the facts statement returns.
func benchFacts(n int) [][]any {
	out := make([][]any, 0, n)
	for i := 0; i < n; i++ {
		gen := "gen-base-0123456789abcdef01234567890"
		isDelta := false
		if i%5 == 0 {
			gen, isDelta = "gen-delta-0123456789abcdef0123456789", true
		}
		path := fmt.Sprintf("src/pkg/component-%05d/file-%05d.go", i/100, i/10)
		kind, entity := "content_entity", true
		if i%10 == 0 {
			kind, entity = "file", false
		}
		key := fmt.Sprintf("%s:%s#symbol-%08d:0123456789abcdef0123456789abcdef", kind, path, i)
		out = append(out, factRecord("scope-0123456789abcdef", "repository:github.com/eshu-hq/example-repository",
			gen, "active", isDelta, kind, key, path, false, entity))
	}
	return out
}

// BenchmarkDeltaUnionFactRowBytes measures the per-fact-row memory the
// lane holds at its peak: the ACTIVE snapshot plus the assembled
// expectations, both live, which is the state inside the apilib
// checker before the graph walk. It reports allocated bytes per row
// (an upper bound that includes the fake's own staging copies) and
// retained heap bytes per row (HeapAlloc after GC with both
// structures reachable, minus the pre-read baseline). The census
// row-cap arithmetic uses peak-live-B/row doubled for the GOGC=100
// heap goal; net-alloc-B/row (reader plus assembly allocation with the
// fake's own scan cost subtracted, nothing collected) is the no-GC
// upper bound.
func BenchmarkDeltaUnionFactRowBytes(b *testing.B) {
	facts := benchFacts(benchDeltaUnionRows)
	store := NewStoreFromPool(&benchDeltaPool{facts: facts})
	ctx := context.Background()
	var retainedPerRow, allocPerRow float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		snap, err := store.ReadDeltaUnionActive(ctx, []string{"scope-0123456789abcdef"})
		if err != nil {
			b.Fatalf("read: %v", err)
		}
		exp := apilibadmin.AssembleDeltaUnionExpectations(snap.Rows, snap.Deltas)
		runtime.GC()
		runtime.ReadMemStats(&after)
		if len(snap.Rows) != benchDeltaUnionRows || len(exp) != 1 {
			b.Fatalf("rows = %d, expectations = %d: the work did not run", len(snap.Rows), len(exp))
		}
		retainedPerRow = float64(after.HeapAlloc-before.HeapAlloc) / benchDeltaUnionRows
		allocPerRow = float64(after.TotalAlloc-before.TotalAlloc) / benchDeltaUnionRows
		runtime.KeepAlive(snap)
		runtime.KeepAlive(exp)
	}
	b.StopTimer()
	fakePerRow := fakeScanBytesPerRow(facts)
	peakPerRow := peakLiveBytesPerRow(b, store, facts)
	b.ReportMetric(peakPerRow, "peak-live-B/row")
	b.ReportMetric(retainedPerRow, "retained-B/row")
	b.ReportMetric(allocPerRow, "alloc-B/row")
	b.ReportMetric(fakePerRow, "fake-B/row")
	b.ReportMetric(allocPerRow-fakePerRow, "net-alloc-B/row")
}

// peakLiveBytesPerRow samples live heap objects every 200us while one
// read plus assembly runs under GOGC=5, so garbage is collected almost
// as soon as it appears and the sampled maximum tracks the live peak
// (snapshot, the assembly's per-scope copy and merge maps, and the
// expectations) within a few percent. The fake's staged records are
// built before the baseline sample and stay reachable, so they do not
// count.
func peakLiveBytesPerRow(b *testing.B, store *Store, facts [][]any) float64 {
	b.Helper()
	old := debug.SetGCPercent(5)
	defer debug.SetGCPercent(old)
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	read := func() uint64 { metrics.Read(sample); return sample[0].Value.Uint64() }
	runtime.GC()
	base := read()
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(200 * time.Microsecond)
		defer tick.Stop()
		for {
			if v := read(); v > peak.Load() {
				peak.Store(v)
			}
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	snap, err := store.ReadDeltaUnionActive(context.Background(), []string{"scope-0123456789abcdef"})
	if err != nil {
		b.Fatalf("read: %v", err)
	}
	exp := apilibadmin.AssembleDeltaUnionExpectations(snap.Rows, snap.Deltas)
	close(stop)
	<-done
	runtime.KeepAlive(snap)
	runtime.KeepAlive(exp)
	runtime.KeepAlive(facts)
	return float64(peak.Load()-base) / float64(len(facts))
}

// fakeScanBytesPerRow measures the fake's own per-row allocation (the
// staged copy, the cloned record, and the cloned strings) by scanning
// every record into throwaway values, so the benchmark can subtract it
// from the reader-plus-assembly figure.
func fakeScanBytesPerRow(facts [][]any) float64 {
	pool := &benchDeltaPool{facts: facts}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rows, _ := pool.Query(context.Background(), deltaUnionActiveFactsQuery)
	var (
		scope, gen, status, kind, key, path string
		repo                                *string
		isDelta, tomb, entity               bool
	)
	for rows.Next() {
		_ = rows.Scan(&scope, &repo, &gen, &status, &isDelta, &kind, &key, &path, &tomb, &entity)
	}
	runtime.ReadMemStats(&after)
	return float64(after.TotalAlloc-before.TotalAlloc) / float64(len(facts))
}
