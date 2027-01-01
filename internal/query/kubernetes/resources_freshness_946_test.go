// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"net/http"
	"testing"
	"time"
)

// TestListAndSummarizeResourcesZeroTimestampReconciliation946 pins #946 item 2:
// when matched live Kubernetes objects carry zero observation timestamps, both
// ListResources and SummarizeResources report freshness unavailable with the
// same explicit detail instead of ListResources claiming fresh while
// SummarizeResources claims unavailable.
func TestListAndSummarizeResourcesZeroTimestampReconciliation946(t *testing.T) {
	t.Parallel()
	row := liveRow("c", "n", "Deployment", "api", "o1")
	row.ObservedAt = time.Time{}
	store := &fakeLiveObjectStore{
		rows: []ResourceRow{row},
		summary: ResourceSummary{
			Buckets:       []ResourceSummaryBucket{{Value: "Deployment", Count: 1}},
			TotalBuckets:  1,
			TotalObjects:  1,
			MaxObservedAt: time.Time{},
		},
	}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	h := &Handler{LiveObjects: store, Now: func() time.Time { return now }}

	for _, tc := range []struct {
		name   string
		target string
	}{
		{"list", "/api/v0/kubernetes/resources?limit=5"},
		{"summary", "/api/v0/kubernetes/resources/summary?limit=5&group_by=kind"},
	} {
		w, body := serve(t, h, tc.target, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d; body = %s", tc.name, w.Code, w.Body.String())
		}
		fresh := body["truth"].(map[string]any)["freshness"].(map[string]any)
		if fresh["state"] != "unavailable" {
			t.Fatalf("%s zero-timestamp freshness = %v, want state=unavailable", tc.name, fresh)
		}
		if fresh["detail"] != "live kubernetes objects carry no observation timestamp" {
			t.Fatalf("%s zero-timestamp detail = %v, want explicit missing-timestamp detail", tc.name, fresh["detail"])
		}
		if _, ok := fresh["observed_at"]; ok {
			t.Fatalf("%s zero-timestamp freshness carries observed_at: %v", tc.name, fresh)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("%s zero-timestamp freshness invented cause: %v", tc.name, fresh)
		}
		if _, ok := fresh["next_check"]; ok {
			t.Fatalf("%s zero-timestamp freshness attached next_check: %v", tc.name, fresh)
		}
	}
}
