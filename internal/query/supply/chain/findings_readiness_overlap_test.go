// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// rendezvousFindingStore returns its canned rows only after the readiness
// read has started, so a handler that reads the two sequentially cannot pass.
type rendezvousFindingStore struct {
	*graph.FakeRuntimeContextFindingStore
	readinessStarted *atomic.Bool
}

func (s rendezvousFindingStore) ListSupplyChainImpactFindings(
	ctx context.Context,
	filter impact.FindingFilter,
) ([]impact.FindingRow, error) {
	deadline := time.After(2 * time.Second)
	for !s.readinessStarted.Load() {
		select {
		case <-deadline:
			return nil, errors.New("readiness read never overlapped the findings read")
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	return s.FakeRuntimeContextFindingStore.ListSupplyChainImpactFindings(ctx, filter)
}

type signalingReadinessStore struct {
	started *atomic.Bool
}

func (s signalingReadinessStore) ReadSupplyChainImpactReadiness(
	context.Context,
	impact.ReadinessQuery,
) (packet.ReadinessSnapshot, error) {
	s.started.Store(true)
	return packet.ReadinessSnapshot{}, nil
}

// TestImpactFindingsReadinessOverlapsTheFindingsQuery pins the #930 fix for
// the 14.6s readiness_snapshot stall: the snapshot only needs the request
// scope, so it starts alongside the findings query instead of after the
// runtime, hydration, and pagination stages.
func TestImpactFindingsReadinessOverlapsTheFindingsQuery(t *testing.T) {
	t.Parallel()

	var started atomic.Bool
	row := failedStageRow()
	handler := &Handler{
		ImpactFindings: rendezvousFindingStore{
			FakeRuntimeContextFindingStore: &graph.FakeRuntimeContextFindingStore{
				Rows: []impact.FindingRow{row}, ByRepo: map[string]impact.RuntimeContext{},
			},
			readinessStarted: &started,
		},
		Readiness: signalingReadinessStore{started: &started},
	}
	rec := serveImpactFindings(t, handler)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (readiness must overlap the findings read); body = %s", rec.Code, rec.Body.String())
	}
}

type stalledReadinessStore struct{}

func (stalledReadinessStore) ReadSupplyChainImpactReadiness(
	ctx context.Context,
	_ impact.ReadinessQuery,
) (packet.ReadinessSnapshot, error) {
	<-ctx.Done()
	return packet.ReadinessSnapshot{}, ctx.Err()
}

// TestImpactFindingsReadinessStallDegradesWithinItsOwnBudget proves a stalled
// readiness snapshot is cut at its own budget and the already-read findings
// page is still served with a readiness_unavailable envelope.
func TestImpactFindingsReadinessStallDegradesWithinItsOwnBudget(t *testing.T) {
	t.Parallel()

	row := failedStageRow()
	handler := &Handler{
		ImpactFindings: &graph.FakeRuntimeContextFindingStore{
			Rows: []impact.FindingRow{row}, ByRepo: map[string]impact.RuntimeContext{},
		},
		Readiness:       stalledReadinessStore{},
		readinessBudget: 50 * time.Millisecond,
	}
	start := time.Now()
	rec := serveImpactFindings(t, handler)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("request took %s, want the stalled readiness cut at its 50ms budget", elapsed)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "readiness_unavailable") {
		t.Fatalf("body = %s, want a readiness_unavailable envelope beside the findings page", body)
	}
}

// TestImpactExplainReadinessStallDegradesWithinItsOwnBudget covers the same
// budget on the explain route.
func TestImpactExplainReadinessStallDegradesWithinItsOwnBudget(t *testing.T) {
	t.Parallel()

	row := failedStageRow()
	handler := &Handler{
		ImpactFindings:     &graph.FakeRuntimeContextFindingStore{Rows: []impact.FindingRow{row}, ByRepo: map[string]impact.RuntimeContext{}},
		ImpactExplanations: &evidenceExplanationStore{row: impact.ExplanationRow{Finding: row}},
		Readiness:          stalledReadinessStore{},
		readinessBudget:    50 * time.Millisecond,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	rec := httptest.NewRecorder()
	start := time.Now()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/impact/explain?finding_id=finding-environment-evidence-parity", nil))
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("request took %s, want the stalled readiness cut at its 50ms budget", elapsed)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "readiness_unavailable") {
		t.Fatalf("status = %d body = %s, want 200 with readiness_unavailable", rec.Code, rec.Body.String())
	}
}
