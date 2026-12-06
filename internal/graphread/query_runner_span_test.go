// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

// Per-lane span names on the shared QueryRunner (findings drive,
// eshu-hq/eshu-api#271): a lane that reuses the impact runner may name
// its own store span without a second runner, pool, or semaphore. The
// impact name stays the default and unchanged.

import (
	"context"
	"testing"
	"time"
)

// TestQueryRunner_WithSpanNameNamesOnlyTheDerivedRunner pins that the
// derived runner records the findings span name while the runner it
// came from keeps the impact name, and that the names are fixed text.
func TestQueryRunner_WithSpanNameNamesOnlyTheDerivedRunner(t *testing.T) {
	t.Parallel()

	if FindingsSpanName != "graphread.findings_graph_query" {
		t.Fatalf("FindingsSpanName = %q", FindingsSpanName)
	}
	fake := &fakeFactory{rows: []map[string]any{{"n": int64(1)}}}
	impact := newTestQueryRunner(t, fake)
	findings := impact.WithSpanName(FindingsSpanName)
	if findings == impact {
		t.Fatal("WithSpanName must return a new runner, not mutate the shared one")
	}

	ctx, rec := withRecorder(context.Background())
	if _, err := findings.Run(ctx, "MATCH (n) RETURN n.name", nil); err != nil {
		t.Fatalf("findings Run: %v", err)
	}
	if _, err := impact.Run(ctx, "MATCH (n) RETURN n.name", nil); err != nil {
		t.Fatalf("impact Run: %v", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 2 {
		t.Fatalf("spans = %v, want two", spans)
	}
	if spans[0].Name != FindingsSpanName || spans[0].System != "neo4j" || spans[0].Operation != "read" {
		t.Errorf("derived span = %+v, want the findings span", spans[0])
	}
	if spans[1].Name != ImpactSpanName {
		t.Errorf("source span = %+v, want the impact span unchanged", spans[1])
	}
}

// TestQueryRunner_WithSpanNameDefaults pins the edge inputs: an empty
// name keeps the impact default, and a nil runner stays nil.
func TestQueryRunner_WithSpanNameDefaults(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{rows: []map[string]any{{"n": int64(1)}}}
	blank := newTestQueryRunner(t, fake).WithSpanName("")
	ctx, rec := withRecorder(context.Background())
	if _, err := blank.Run(ctx, "MATCH (n) RETURN n.name", nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if spans := rec.Snapshot(); len(spans) != 1 || spans[0].Name != ImpactSpanName {
		t.Fatalf("spans = %v, want the impact default for an empty name", spans)
	}
	var nilRunner *QueryRunner
	if got := nilRunner.WithSpanName(FindingsSpanName); got != nil {
		t.Fatalf("nil WithSpanName = %v, want nil", got)
	}
}

// TestQueryRunner_WithSpanNameSharesTheSlots pins that the derived
// runner contends on the source's one semaphore: with the only slot
// held by the impact runner, a findings statement waits and serves
// after the release, so the fleet ceiling is unchanged.
func TestQueryRunner_WithSpanNameSharesTheSlots(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 2)}
	src, err := NewSource(fake, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	impact := src.QueryRunner()
	findings := impact.WithSpanName(FindingsSpanName)
	done := holdSlot(t, fake, impact)
	waited := make(chan error, 1)
	go func() {
		_, runErr := findings.Run(context.Background(), "MATCH (n) RETURN n", nil)
		waited <- runErr
	}()
	time.Sleep(40 * time.Millisecond)
	select {
	case runErr := <-waited:
		t.Fatalf("findings call returned %v while impact holds the shared slot, want it waiting", runErr)
	default:
	}
	close(fake.block)
	if runErr := <-done; runErr != nil {
		t.Fatalf("impact run: %v", runErr)
	}
	if runErr := <-waited; runErr != nil {
		t.Fatalf("findings run after release: %v, want served on the shared slot", runErr)
	}
}

// TestQueryRunner_ForRuntimeDeclarationsLane pins the runtime-declarations
// derivation: fixed span name, raw caller-deadline policy, shared slots,
// and nil receiver handling.
func TestQueryRunner_ForRuntimeDeclarationsLane(t *testing.T) {
	t.Parallel()

	if RuntimeDeclarationsSpanName != "graphread.runtime_declaration_query" {
		t.Fatalf("RuntimeDeclarationsSpanName = %q", RuntimeDeclarationsSpanName)
	}
	var nilRunner *QueryRunner
	if got := nilRunner.ForRuntimeDeclarationsLane(); got != nil {
		t.Fatalf("nil ForRuntimeDeclarationsLane = %v, want nil", got)
	}

	fake := &fakeFactory{rows: []map[string]any{{"repo_id": "r1"}}}
	base := newTestQueryRunner(t, fake)
	derived := base.ForRuntimeDeclarationsLane()
	if derived == base {
		t.Fatal("ForRuntimeDeclarationsLane must return a derived copy")
	}
	if !derived.callerDeadlineRaw || base.callerDeadlineRaw {
		t.Fatalf("callerDeadlineRaw = (derived %v, base %v), want (true, false)", derived.callerDeadlineRaw, base.callerDeadlineRaw)
	}
	ctx, rec := withRecorder(context.Background())
	if _, err := derived.Run(ctx, "MATCH (d:RuntimeDeclaration) RETURN d.repo_id AS repo_id", nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 || spans[0].Name != RuntimeDeclarationsSpanName || spans[0].System != "neo4j" || spans[0].Operation != "read" {
		t.Fatalf("spans = %+v, want one %s neo4j read span", spans, RuntimeDeclarationsSpanName)
	}
}

// TestQueryRunner_ForEntitiesLane pins the entities lane span name,
// raw caller-deadline policy, shared slots, and nil receiver handling.
func TestQueryRunner_ForEntitiesLane(t *testing.T) {
	t.Parallel()

	if EntitiesSpanName != "graphread.entities_query" {
		t.Fatalf("EntitiesSpanName = %q", EntitiesSpanName)
	}
	var nilRunner *QueryRunner
	if got := nilRunner.ForEntitiesLane(); got != nil {
		t.Fatalf("nil ForEntitiesLane = %v, want nil", got)
	}

	fake := &fakeFactory{rows: []map[string]any{{"id": "e1"}}}
	base := newTestQueryRunner(t, fake)
	derived := base.ForEntitiesLane()
	if derived == base {
		t.Fatal("ForEntitiesLane must return a derived copy")
	}
	if !derived.callerDeadlineRaw || base.callerDeadlineRaw {
		t.Fatalf("callerDeadlineRaw = (derived %v, base %v), want (true, false)", derived.callerDeadlineRaw, base.callerDeadlineRaw)
	}
	ctx, rec := withRecorder(context.Background())
	if _, err := derived.Run(ctx, "CALL () { MATCH (e:Repository {id: $id}) RETURN e } RETURN e", map[string]any{"id": "r1"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 || spans[0].Name != EntitiesSpanName || spans[0].System != "neo4j" || spans[0].Operation != "read" {
		t.Fatalf("spans = %+v, want one %s neo4j read span", spans, EntitiesSpanName)
	}
}
