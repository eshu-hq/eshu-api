// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/shared"
)

type fixedRawStatusReader struct {
	raw status.RawSnapshot
}

func (r fixedRawStatusReader) ReadStatusSnapshot(_ context.Context, asOf time.Time) (status.RawSnapshot, error) {
	snap := r.raw
	if snap.AsOf.IsZero() {
		snap.AsOf = asOf.UTC()
	}
	return snap, nil
}

func (r fixedRawStatusReader) ReadStatusSnapshotFiltered(ctx context.Context, asOf time.Time, _ status.SnapshotSelection) (status.RawSnapshot, error) {
	return r.ReadStatusSnapshot(ctx, asOf)
}

// TestIndexStatusHealthAfterFilteringSupersededAndStalePending13681 verifies
// getIndexStatus end-to-end health states for #13681:
//   - healthy when active queue has zero dead letters and coordinator has zero
//     active pending items (e.g. after superseded projector dead letters and
//     deactivated/abandoned pending workflow rows are excluded),
//   - degraded when an active-generation projector dead letter IS present,
//   - stalled when a live non-expired pending workflow item exceeds StallAfter
//     with zero active claims.
func TestIndexStatusHealthAfterFilteringSupersededAndStalePending13681(t *testing.T) {
	t.Parallel()

	asOf := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	callIndexStatus := func(raw status.RawSnapshot) map[string]any {
		h := &StatusHandler{StatusReader: fixedRawStatusReader{raw: raw}}
		mux := http.NewServeMux()
		h.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/status/index", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v0/status/index = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		return payload
	}

	// 1. Clean steady state: superseded projector dead letters and
	// deactivated/abandoned workflow pending rows excluded.
	healthyPayload := callIndexStatus(status.RawSnapshot{
		AsOf: asOf,
		Queue: status.QueueSnapshot{
			Total:     45,
			Succeeded: 45,
		},
		Coordinator: &status.CoordinatorSnapshot{
			WorkItemStatusCounts: []shared.NamedCount{
				{Name: "completed", Count: 42},
				{Name: "failed_terminal", Count: 3},
			},
			RecentFailures: &status.CoordinatorRecentFailures{
				Window: 30 * time.Minute,
			},
		},
	})
	if got := healthyPayload["status"]; got != "healthy" {
		t.Fatalf("clean steady-state index status = %v (reasons=%v), want healthy", got, healthyPayload["reasons"])
	}

	// 2. Positive contrast: active-generation projector dead letter MUST still
	// trigger degraded.
	degradedPayload := callIndexStatus(status.RawSnapshot{
		AsOf: asOf,
		StageCounts: []status.StageStatusCount{
			{Stage: "projector", Status: "dead_letter", Count: 1},
		},
		Queue: status.QueueSnapshot{
			Total:      46,
			Succeeded:  45,
			DeadLetter: 1,
		},
	})
	if got := degradedPayload["status"]; got != "degraded" {
		t.Fatalf("active projector dead-letter index status = %v (reasons=%v), want degraded", got, degradedPayload["reasons"])
	}

	// 3. Positive contrast: live active-instance pending workflow work item
	// past StallAfter with zero active claims MUST still trigger stalled.
	stalledPayload := callIndexStatus(status.RawSnapshot{
		AsOf: asOf,
		Coordinator: &status.CoordinatorSnapshot{
			WorkItemStatusCounts: []shared.NamedCount{
				{Name: "pending", Count: 1},
			},
			OldestPendingAge: 30 * time.Minute,
			RecentFailures: &status.CoordinatorRecentFailures{
				Window: 30 * time.Minute,
			},
		},
	})
	if got := stalledPayload["status"]; got != "stalled" {
		t.Fatalf("active stalled workflow pending index status = %v (reasons=%v), want stalled", got, stalledPayload["reasons"])
	}
}
