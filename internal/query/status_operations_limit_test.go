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

	reader := &fakeLiveActivityReader{}
	rec := operationsRequest(t, "/api/v0/status/operations?limit=20", reader, snapshot)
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
	if !ok || int(total) < 35 {
		t.Fatalf("collectors_total = %#v, want >= 35", payload["collectors_total"])
	}
	if payload["collectors_truncated"] != true {
		t.Fatalf("collectors_truncated = %#v, want true", payload["collectors_truncated"])
	}
}
