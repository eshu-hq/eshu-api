// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"net/http"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

// TestListResourcesFreshnessObservedAtIsNewestReturnedRow proves #941: a
// non-empty ListResources page reports truth.freshness.observed_at as the
// newest non-zero ObservedAt across the returned rows (RFC3339, matching
// summaryFreshness), instead of a bare {"state":"fresh"}.
func TestListResourcesFreshnessObservedAtIsNewestReturnedRow(t *testing.T) {
	t.Parallel()
	older := time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 12, 2, 3, 4, 5, 0, time.UTC)
	rowA := liveRow("c", "n", "Deployment", "a", "o1")
	rowA.ObservedAt = older
	rowB := liveRow("c", "n", "Deployment", "b", "o2")
	rowB.ObservedAt = newest
	rowC := liveRow("c", "n", "Deployment", "c", "o3")
	rowC.ObservedAt = time.Time{}
	store := &fakeLiveObjectStore{rows: []ResourceRow{rowA, rowB, rowC}}
	w, body := serve(t, &Handler{LiveObjects: store, Now: func() time.Time { return newest.Add(time.Hour) }}, "/api/v0/kubernetes/resources?limit=5", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	fresh := body["truth"].(map[string]any)["freshness"].(map[string]any)
	if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-12-02T03:04:05Z" {
		t.Fatalf("freshness = %v, want fresh at newest row observed_at", fresh)
	}

	// Past DefaultSnapshotStaleAfter (24h), the snapshot must report stale with
	// closed cause missing_collector_completion rather than fresh (#941).
	w, body = serve(t, &Handler{LiveObjects: store, Now: func() time.Time { return newest.Add(48 * time.Hour) }}, "/api/v0/kubernetes/resources?limit=5", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("stale status=%d body=%s", w.Code, w.Body.String())
	}
	stale := body["truth"].(map[string]any)["freshness"].(map[string]any)
	if stale["state"] != "stale" || stale["observed_at"] != "2026-12-02T03:04:05Z" || stale["cause"] != "missing_collector_completion" {
		t.Fatalf("stale freshness = %v, want stale + missing_collector_completion", stale)
	}
	if stale["next_check"] == nil {
		t.Fatalf("stale freshness missing next_check: %v", stale)
	}
}

// TestListResourcesFreshnessEmptyReadIsUnavailable proves a read that matched
// no live objects reports unavailable (mirroring summaryFreshness), while a
// no-backend-read page keeps its existing envelope untouched.
func TestListResourcesFreshnessEmptyReadIsUnavailable(t *testing.T) {
	t.Parallel()
	store := &fakeLiveObjectStore{}
	w, body := serve(t, &Handler{LiveObjects: store}, "/api/v0/kubernetes/resources?limit=5", nil)
	if w.Code != http.StatusOK || store.calls != 1 {
		t.Fatalf("status=%d calls=%d body=%s", w.Code, store.calls, w.Body.String())
	}
	fresh := body["truth"].(map[string]any)["freshness"].(map[string]any)
	if fresh["state"] != "unavailable" {
		t.Fatalf("empty read freshness = %v, want unavailable", fresh)
	}
	if _, ok := fresh["observed_at"]; ok {
		t.Fatalf("empty read freshness carries observed_at: %v", fresh)
	}

	_, body = serve(t, &Handler{LiveObjects: store}, "/api/v0/kubernetes/resources?limit=5",
		&auth.AuthContext{Mode: auth.AuthModeScoped, TenantID: "t"})
	fresh = body["truth"].(map[string]any)["freshness"].(map[string]any)
	if fresh["state"] != "fresh" {
		t.Fatalf("no-read freshness state = %v, want fresh (untouched)", fresh)
	}
	if _, ok := fresh["detail"]; ok {
		t.Fatalf("no-read freshness carries detail: %v", fresh)
	}
	if _, ok := fresh["observed_at"]; ok {
		t.Fatalf("no-read freshness carries observed_at: %v", fresh)
	}
}
