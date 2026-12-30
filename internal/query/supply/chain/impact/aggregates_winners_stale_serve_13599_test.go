// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

// Regression proof for the transient-503 windows on the aggregate count and
// inventory routes (#13599 Part A): a present-but-older-than-window winners
// watermark still names a complete atomic snapshot from the last finished
// resweep, so the read serves it labeled stale instead of answering
// ErrAggregateReadModelUnavailable. Only an absent watermark or a failed
// probe keeps the 503.

import (
	"errors"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
)

func TestAggregateWinnersStaleWatermarkServesStale13599(t *testing.T) {
	t.Parallel()

	staleAt := aggregateWinnersTestNow().Add(-10 * time.Minute)
	probe := &winnersUnavailableQueryer{watermarkRows: [][]any{{staleAt}}}
	probe.onRow = func(string) db.Row { return aggregateWinnersCountRow() }
	probe.onRows = func(string) (db.Rows, error) { return aggregateWinnersInventoryRows() }
	store := NewPostgresAggregateStoreWithReadStore(probe, true)
	store.Now = aggregateWinnersTestNow

	count, err := store.CountSupplyChainImpactFindings(t.Context(), AggregateFilter{Status: "affected_exact"})
	if err != nil {
		t.Fatalf("stale count err = %v, want served snapshot", err)
	}
	if count.TotalFindings != 3 {
		t.Fatalf("stale count total = %d, want 3", count.TotalFindings)
	}
	if count.Freshness.State != packet.FreshnessLabelStale {
		t.Fatalf("stale count freshness state = %q, want %q", count.Freshness.State, packet.FreshnessLabelStale)
	}
	if count.Freshness.LatestObservedAt != staleAt.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("stale count observed_at = %q, want watermark %q", count.Freshness.LatestObservedAt, staleAt.UTC().Format(time.RFC3339Nano))
	}

	page, err := store.SupplyChainImpactInventory(t.Context(), AggregateFilter{Status: "affected_exact"}, InventoryByStatus, 10, 0)
	if err != nil {
		t.Fatalf("stale inventory err = %v, want served snapshot", err)
	}
	if len(page.Rows) != 1 || page.Rows[0].Count != 3 {
		t.Fatalf("stale inventory rows = %+v, want one bucket of 3", page.Rows)
	}
	if page.Freshness.State != packet.FreshnessLabelStale {
		t.Fatalf("stale inventory freshness state = %q, want %q", page.Freshness.State, packet.FreshnessLabelStale)
	}
	if page.Freshness.LatestObservedAt != staleAt.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("stale inventory observed_at = %q, want watermark %q", page.Freshness.LatestObservedAt, staleAt.UTC().Format(time.RFC3339Nano))
	}

	probeErrQueryer := &winnersUnavailableQueryer{watermarkErr: errors.New("db timeout")}
	probeErrQueryer.onRow = func(string) db.Row { return aggregateWinnersCountRow() }
	probeErrQueryer.onRows = func(string) (db.Rows, error) { return aggregateWinnersInventoryRows() }
	probeErrStore := NewPostgresAggregateStoreWithReadStore(probeErrQueryer, true)
	probeErrStore.Now = aggregateWinnersTestNow
	if _, err := probeErrStore.CountSupplyChainImpactFindings(t.Context(), AggregateFilter{Status: "affected_exact"}); !errors.Is(err, ErrAggregateReadModelUnavailable) {
		t.Fatalf("probe error count err = %v, want ErrAggregateReadModelUnavailable", err)
	}
	if _, err := probeErrStore.SupplyChainImpactInventory(t.Context(), AggregateFilter{Status: "affected_exact"}, InventoryByStatus, 10, 0); !errors.Is(err, ErrAggregateReadModelUnavailable) {
		t.Fatalf("probe error inventory err = %v, want ErrAggregateReadModelUnavailable", err)
	}
}
