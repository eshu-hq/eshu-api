// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

func TestSupplyChainImpactAggregateInventoryNullsNextOffsetAtOffsetCeiling(t *testing.T) {
	t.Parallel()

	rows := make([]impact.InventoryRow, 6)
	for i := range rows {
		rows[i] = impact.InventoryRow{
			Dimension: impact.InventoryByRepository,
			Value:     "repo",
			Count:     i,
		}
	}
	store := &stubSupplyChainImpactAggregateStore{inventory: rows}
	handler := &SupplyChainHandler{ImpactAggregates: store}
	mux := http.NewServeMux()
	handler.Mount(mux)

	// offset=10000, limit=5 → truncated=true but offset+limit=10005 > max(10000).
	// The handler must serialize next_offset as JSON null instead of a value
	// callers cannot re-request without violating the documented offset bound.
	req := httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/impact/inventory?group_by=repository_id&limit=5&offset=10000", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	var body struct {
		Truncated  bool `json:"truncated"`
		NextOffset *int `json:"next_offset"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body = %s", err, w.Body.String())
	}
	if !body.Truncated {
		t.Fatalf("truncated = false, want true")
	}
	if body.NextOffset != nil {
		t.Fatalf("next_offset = %d, want null when offset+limit exceeds documented max", *body.NextOffset)
	}
}

func TestNextSupplyChainImpactAggregateOffsetBound(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		offset    int
		limit     int
		truncated bool
		want      any
	}{
		{"not truncated returns nil", 0, 100, false, nil},
		{"normal next offset", 200, 100, true, 300},
		{"exactly at ceiling boundary returns ceiling", 9900, 100, true, 10000},
		{"would exceed ceiling returns nil", 9950, 100, true, nil},
		{"already past ceiling returns nil", 10001, 100, true, nil},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := nextSupplyChainImpactAggregateOffset(tc.offset, tc.limit, tc.truncated)
			if got != tc.want {
				t.Fatalf("nextSupplyChainImpactAggregateOffset(%d, %d, %v) = %v, want %v",
					tc.offset, tc.limit, tc.truncated, got, tc.want)
			}
		})
	}
}

// TestSupplyChainImpactAggregateRoutesReturn503WhenReadModelUnavailable
// pins the #11169 fail-closed contract: a winners-eligible call the
// maintainer cannot serve exactly answers 503 backend_unavailable, never
// an approximate total or bucket.
func TestSupplyChainImpactAggregateRoutesReturn503WhenReadModelUnavailable(t *testing.T) {
	t.Parallel()

	for _, target := range []string{
		"/api/v0/supply-chain/impact/findings/count",
		"/api/v0/supply-chain/impact/inventory",
	} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			// Each parallel subtest owns its store, handler and mux: the stub
			// records its calls in plain fields, so sharing one store across
			// parallel subtests is a data race under -race.
			store := &stubSupplyChainImpactAggregateStore{
				countErr:     impact.ErrAggregateReadModelUnavailable,
				inventoryErr: impact.ErrAggregateReadModelUnavailable,
			}
			handler := &SupplyChainHandler{ImpactAggregates: store}
			mux := http.NewServeMux()
			handler.Mount(mux)
			req := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if got, want := w.Code, http.StatusServiceUnavailable; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
			}
			body := w.Body.String()
			if !strings.Contains(body, "winners read model is not fresh") {
				t.Fatalf("body = %s, want text naming the stale winners model", body)
			}
			if strings.Contains(body, "require the Postgres reducer read model") {
				t.Fatalf("body = %s, reads like a gate-off or missing deployment", body)
			}
		})
	}
}

// TestSupplyChainImpactAggregateEnvelopesDiscloseFreshness pins the #11169
// freshness disclosure: the count and inventory envelopes carry the store
// freshness so a caller can tell a live-facts answer from a
// winners-watermarked one.
func TestSupplyChainImpactAggregateEnvelopesDiscloseFreshness(t *testing.T) {
	t.Parallel()

	store := &stubSupplyChainImpactAggregateStore{
		count: impact.AggregateCount{
			TotalFindings: 7,
			Freshness:     impact.AggregateFreshness{State: "fresh", LatestObservedAt: "2026-11-22T12:00:00Z"},
		},
		inventory: []impact.InventoryRow{
			{Dimension: impact.InventoryByStatus, Value: "affected_exact", Count: 7},
		},
	}
	handler := &SupplyChainHandler{ImpactAggregates: store}
	mux := http.NewServeMux()
	handler.Mount(mux)

	decode := func(t *testing.T, target string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v; body = %s", err, w.Body.String())
		}
		return body
	}

	countBody := decode(t, "/api/v0/supply-chain/impact/findings/count?repository_id=repo-A")
	freshness, ok := countBody["freshness"].(map[string]any)
	if !ok {
		t.Fatalf("count body = %v, want freshness object", countBody)
	}
	if freshness["state"] != "fresh" || freshness["latest_observed_at"] != "2026-11-22T12:00:00Z" {
		t.Fatalf("count freshness = %v, want fresh with the stub watermark", freshness)
	}

	store.inventoryFreshness = impact.AggregateFreshness{State: "fresh", LatestObservedAt: "2026-11-22T12:05:00Z"}
	invBody := decode(t, "/api/v0/supply-chain/impact/inventory?group_by=impact_status&limit=10")
	invFreshness, ok := invBody["freshness"].(map[string]any)
	if !ok {
		t.Fatalf("inventory body = %v, want freshness object", invBody)
	}
	if invFreshness["state"] != "fresh" || invFreshness["latest_observed_at"] != "2026-11-22T12:05:00Z" {
		t.Fatalf("inventory freshness = %v, want fresh with the stub watermark", invFreshness)
	}
}
