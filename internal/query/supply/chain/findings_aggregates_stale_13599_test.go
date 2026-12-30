// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

type stubAggregateFreshnessStore struct {
	count     impact.AggregateCount
	inventory impact.AggregateInventoryPage
	err       error
}

func (s stubAggregateFreshnessStore) CountSupplyChainImpactFindings(context.Context, impact.AggregateFilter) (impact.AggregateCount, error) {
	if s.err != nil {
		return impact.AggregateCount{}, s.err
	}
	return s.count, nil
}

func (s stubAggregateFreshnessStore) SupplyChainImpactInventory(context.Context, impact.AggregateFilter, impact.InventoryDimension, int, int) (impact.AggregateInventoryPage, error) {
	if s.err != nil {
		return impact.AggregateInventoryPage{}, s.err
	}
	return s.inventory, nil
}

// TestImpactAggregatesFreshnessEnvelopeMatrix13599 pins HTTP status, body
// freshness, and truth freshness across present+fresh (200), present+stale
// (200 stale-labeled with reducer_backlog cause matching findings_handler),
// missing watermark (503), and probe error (503) for both aggregate routes.
func TestImpactAggregatesFreshnessEnvelopeMatrix13599(t *testing.T) {
	t.Parallel()

	observed := time.Date(2026, 11, 22, 11, 50, 0, 0, time.UTC)
	observedNano := observed.Format(time.RFC3339Nano)
	observedSec := observed.Format(time.RFC3339)

	routes := []struct {
		name   string
		target string
	}{
		{"count", "/api/v0/supply-chain/impact/findings/count?impact_status=affected_exact"},
		{"inventory", "/api/v0/supply-chain/impact/inventory?group_by=impact_status&limit=10"},
	}

	cases := []struct {
		name           string
		store          stubAggregateFreshnessStore
		wantStatus     int
		wantBodyState  string
		wantTruthState querycontract.FreshnessState
		wantCause      querycontract.FreshnessCause
	}{
		{
			name: "present and fresh serves 200 fresh",
			store: stubAggregateFreshnessStore{
				count: impact.AggregateCount{
					TotalFindings: 3,
					Freshness:     impact.AggregateFreshness{State: packet.FreshnessLabelFresh, LatestObservedAt: observedNano},
				},
				inventory: impact.AggregateInventoryPage{
					Rows:      []impact.InventoryRow{{Dimension: impact.InventoryByStatus, Value: "affected_exact", Count: 3}},
					Freshness: impact.AggregateFreshness{State: packet.FreshnessLabelFresh, LatestObservedAt: observedNano},
				},
			},
			wantStatus:     http.StatusOK,
			wantBodyState:  packet.FreshnessLabelFresh,
			wantTruthState: querycontract.FreshnessFresh,
		},
		{
			name: "present and stale serves 200 stale-labeled",
			store: stubAggregateFreshnessStore{
				count: impact.AggregateCount{
					TotalFindings: 3,
					Freshness:     impact.AggregateFreshness{State: packet.FreshnessLabelStale, LatestObservedAt: observedNano},
				},
				inventory: impact.AggregateInventoryPage{
					Rows:      []impact.InventoryRow{{Dimension: impact.InventoryByStatus, Value: "affected_exact", Count: 3}},
					Freshness: impact.AggregateFreshness{State: packet.FreshnessLabelStale, LatestObservedAt: observedNano},
				},
			},
			wantStatus:     http.StatusOK,
			wantBodyState:  packet.FreshnessLabelStale,
			wantTruthState: querycontract.FreshnessStale,
			wantCause:      querycontract.FreshnessCauseReducerBacklog,
		},
		{
			name: "missing watermark returns 503",
			store: stubAggregateFreshnessStore{
				err: impact.ErrAggregateReadModelUnavailable,
			},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "probe error returns 503",
			store: stubAggregateFreshnessStore{
				err: impact.ErrAggregateReadModelUnavailable,
			},
			wantStatus: http.StatusServiceUnavailable,
		},
	}

	for _, tc := range cases {
		for _, rt := range routes {
			t.Run(tc.name+"/"+rt.name, func(t *testing.T) {
				t.Parallel()
				handler := &Handler{ImpactAggregates: tc.store, Profile: querycontract.ProfileProduction}
				mux := http.NewServeMux()
				handler.Mount(mux)

				req := httptest.NewRequest(http.MethodGet, rt.target, nil)
				req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if tc.wantStatus == http.StatusServiceUnavailable {
					if got := rec.Header().Get("Retry-After"); got != "120" {
						t.Fatalf("Retry-After = %q, want 120", got)
					}
					return
				}
				var env querycontract.ResponseEnvelope
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("decode envelope: %v; body = %s", err, rec.Body.String())
				}
				data, ok := env.Data.(map[string]any)
				if !ok {
					t.Fatalf("envelope data = %#v, want object", env.Data)
				}
				freshness, ok := data["freshness"].(map[string]any)
				if !ok {
					t.Fatalf("data.freshness = %#v, want object", data["freshness"])
				}
				if freshness["state"] != tc.wantBodyState {
					t.Fatalf("data.freshness.state = %#v, want %q", freshness["state"], tc.wantBodyState)
				}
				if freshness["latest_observed_at"] != observedNano {
					t.Fatalf("data.freshness.latest_observed_at = %#v, want %q", freshness["latest_observed_at"], observedNano)
				}
				if env.Truth == nil {
					t.Fatalf("envelope truth = nil, want non-nil")
				}
				if env.Truth.Freshness.State != tc.wantTruthState {
					t.Fatalf("truth.freshness.state = %q, want %q", env.Truth.Freshness.State, tc.wantTruthState)
				}
				if env.Truth.Freshness.ObservedAt != observedSec {
					t.Fatalf("truth.freshness.observed_at = %q, want %q", env.Truth.Freshness.ObservedAt, observedSec)
				}
				if env.Truth.Freshness.Cause != tc.wantCause {
					t.Fatalf("truth.freshness.cause = %q, want %q", env.Truth.Freshness.Cause, tc.wantCause)
				}
			})
		}
	}
}
