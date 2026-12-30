// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// ErrAggregateReadModelUnavailable is the sentinel a winners-served
// aggregate call answers when the maintained
// supply_chain_impact_canonical_winners read model cannot serve a snapshot:
// the gate is on for a winners-eligible filter but the maintainer watermark
// is absent (never populated) or its probe failed. The handler answers the
// 503 backend_unavailable envelope; there is no fallback to the legacy
// canonical-facts CTE, which is the shape that misses the relay bound on
// QA-sized data. A present watermark older than WinnersFreshnessWindow still
// names a complete atomic snapshot from the last finished resweep and is
// served labeled stale instead of returning 503 (#13599).
var ErrAggregateReadModelUnavailable = errors.New(
	"supply chain impact aggregate winners read model is unavailable",
)

// AggregateFreshness reports how fresh the evidence behind an aggregate
// count or inventory answer is, using the readiness freshness labels
// (packet.FreshnessLabelFresh and packet.FreshnessLabelStale). A present
// winners watermark older than WinnersFreshnessWindow is served labeled
// stale; an absent or unprobed winners model answers
// ErrAggregateReadModelUnavailable instead. The legacy live-facts read is
// always current, so it reports fresh with no watermark timestamp.
type AggregateFreshness struct {
	State            string `json:"state"`
	LatestObservedAt string `json:"latest_observed_at,omitempty"`
}

// AggregateInventoryPage is one page of inventory buckets plus the
// freshness of the evidence behind it.
type AggregateInventoryPage struct {
	Rows      []InventoryRow
	Freshness AggregateFreshness
}

// aggregateWinnersProbeFailedEvent is the event_name of the one WARN line a
// failed aggregate winners watermark probe emits. The operator also sees the
// 503 backend_unavailable answer the handler serves for the call.
const aggregateWinnersProbeFailedEvent = "supply_chain_impact.aggregate_winners_probe_failed"

// aggregateWinnersProbeErrorMaxBytes bounds the error text on that WARN line.
const aggregateWinnersProbeErrorMaxBytes = 256

// resolveAggregateFreshness decides how one aggregate call is served, from the one
// route function every read and freshness method shares (read_route.go).
// A route that reads the winners table (plain, or with the supplement) probes the
// maintainer watermark and refuses with ErrAggregateReadModelUnavailable when it
// is absent or unprobed; when present but older than WinnersFreshnessWindow it
// serves the last finished snapshot labeled stale. The supplement route needs
// both, and the older source bounds the answer, so its freshness is the winners
// watermark's. A route that reads only the supports table is current by
// construction and reports fresh with no watermark. The legacy route reports
// fresh and issues no probe, so the legacy read costs exactly one statement as
// before.
func (s PostgresAggregateStore) resolveAggregateFreshness(
	ctx context.Context,
	filter AggregateFilter,
	readAt time.Time,
) (freshness AggregateFreshness, route ReadRoute, err error) {
	route = filter.route(s.ReadFromWinners)
	countRoute(ctx, s.Instruments, route)
	if !route.servesWinners() {
		return AggregateFreshness{State: packet.FreshnessLabelFresh}, route, nil
	}
	probe := PostgresFindingStore{DB: s.DB, reader: s.reader, ReadFromWinners: true}
	watermark, probeErr := probe.SupplyChainImpactWinnersWatermark(ctx)
	if probeErr != nil {
		s.logAggregateWinnersProbeFailure(ctx, probeErr)
		return AggregateFreshness{}, route, ErrAggregateReadModelUnavailable
	}
	if !watermark.Present {
		return AggregateFreshness{}, route, ErrAggregateReadModelUnavailable
	}
	freshness = AggregateFreshness{
		State:            packet.FreshnessLabelFresh,
		LatestObservedAt: watermark.MaterializedAt.UTC().Format(time.RFC3339Nano),
	}
	if readAt.Sub(watermark.MaterializedAt.UTC()) > WinnersFreshnessWindow {
		freshness.State = packet.FreshnessLabelStale
	}
	return freshness, route, nil
}

func (s PostgresAggregateStore) logAggregateWinnersProbeFailure(ctx context.Context, err error) {
	if s.Logger == nil {
		return
	}
	text := err.Error()
	if len(text) > aggregateWinnersProbeErrorMaxBytes {
		text = text[:aggregateWinnersProbeErrorMaxBytes]
	}
	s.Logger.LogAttrs(
		ctx, slog.LevelWarn, "supply chain impact aggregate winners probe failed",
		telemetry.EventAttr(aggregateWinnersProbeFailedEvent),
		slog.String("error", text),
	)
}
