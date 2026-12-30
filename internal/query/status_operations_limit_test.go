// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/collector"
)

// TestGetOperationsAppliesLimitToCollectors proves
// GET /api/v0/status/operations?limit=20 bounds the collectors list to limit
// and reports collectors_total and collectors_truncated (eshu#13597).
func TestGetOperationsAppliesLimitToCollectors(t *testing.T) {
	t.Parallel()

	asOf := time.Date(2026, 7, 12, 3, 0, 0, 0, time.UTC)
	instances := make([]collector.InstanceSummary, 35)
	for i := range instances {
		instances[i] = collector.InstanceSummary{
			InstanceID:     fmt.Sprintf("collector-%02d", i),
			CollectorKind:  fmt.Sprintf("kind-%02d", i),
			Enabled:        true,
			LastObservedAt: asOf,
			UpdatedAt:      asOf,
		}
	}
	snapshot := statuspkg.RawSnapshot{
		AsOf: asOf,
		Coordinator: &statuspkg.CoordinatorSnapshot{
			CollectorInstances: instances,
		},
	}

	t.Run("limit below total slices deterministically and marks truncated", func(t *testing.T) {
		t.Parallel()

		rec := operationsRequest(t, "/api/v0/status/operations?limit=20", &fakeLiveActivityReader{}, snapshot)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		payload := decodeOperationsPayload(t, rec)
		collectors, ok := payload["collectors"].([]any)
		if !ok {
			t.Fatalf("collectors = %#v, want slice", payload["collectors"])
		}
		if len(collectors) != 20 {
			t.Fatalf("len(collectors) = %d, want 20 (bounded by limit=20)", len(collectors))
		}
		total, ok := payload["collectors_total"].(float64)
		if !ok || int(total) != 35 {
			t.Fatalf("collectors_total = %#v, want 35", payload["collectors_total"])
		}
		if payload["collectors_truncated"] != true {
			t.Fatalf("collectors_truncated = %#v, want true", payload["collectors_truncated"])
		}
		for i, raw := range collectors {
			row, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("collectors[%d] = %#v, want object", i, raw)
			}
			wantID := fmt.Sprintf("collector-%02d", i)
			if got := row["instance_id"]; got != wantID {
				t.Fatalf("collectors[%d].instance_id = %#v, want %q", i, got, wantID)
			}
		}
	})

	t.Run("limit at or above total returns all collectors without truncation", func(t *testing.T) {
		t.Parallel()

		for _, limit := range []int{35, 50} {
			rec := operationsRequest(t, fmt.Sprintf("/api/v0/status/operations?limit=%d", limit), &fakeLiveActivityReader{}, snapshot)
			if rec.Code != http.StatusOK {
				t.Fatalf("limit=%d status = %d, want 200; body=%s", limit, rec.Code, rec.Body.String())
			}
			payload := decodeOperationsPayload(t, rec)
			collectors, ok := payload["collectors"].([]any)
			if !ok {
				t.Fatalf("limit=%d collectors = %#v, want slice", limit, payload["collectors"])
			}
			if len(collectors) != 35 {
				t.Fatalf("limit=%d len(collectors) = %d, want 35", limit, len(collectors))
			}
			total, ok := payload["collectors_total"].(float64)
			if !ok || int(total) != 35 {
				t.Fatalf("limit=%d collectors_total = %#v, want 35", limit, payload["collectors_total"])
			}
			if payload["collectors_truncated"] != false {
				t.Fatalf("limit=%d collectors_truncated = %#v, want false", limit, payload["collectors_truncated"])
			}
			for i, raw := range collectors {
				row, ok := raw.(map[string]any)
				if !ok {
					t.Fatalf("limit=%d collectors[%d] = %#v, want object", limit, i, raw)
				}
				wantID := fmt.Sprintf("collector-%02d", i)
				if got := row["instance_id"]; got != wantID {
					t.Fatalf("limit=%d collectors[%d].instance_id = %#v, want %q", limit, i, got, wantID)
				}
			}
		}
	})
}
