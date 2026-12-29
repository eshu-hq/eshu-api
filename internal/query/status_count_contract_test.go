// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/collector"
)

// #931 criterion 2: collector-readiness status_counts must sum strictly to
// pagination.total over ALL entries, including paginated subsets.
func TestCollectorReadinessStatusCountsSumToTotal(t *testing.T) {
	t.Parallel()
	entries := []collectorReadinessEntry{
		{PromotionState: collector.PromotionImplemented},
		{PromotionState: collector.PromotionImplemented},
		{PromotionState: collector.PromotionPartial},
		{PromotionState: collector.PromotionFailed},
		{PromotionState: collector.PromotionStale},
		{PromotionState: collector.PromotionGated},
		{PromotionState: collector.PromotionDisabled},
		{PromotionState: collector.PromotionPermissionHidden},
		{PromotionState: collector.PromotionUnsupported},
		{PromotionState: "some_future_state"},
		{PromotionState: ""},
	}
	counts := collectorReadinessStatusCounts(entries)
	sum := 0
	for _, n := range counts {
		sum += n
	}
	if sum != len(entries) {
		t.Fatalf("status_counts sum = %d, want %d (counts=%v)", sum, len(entries), counts)
	}
	for _, state := range []string{
		collector.PromotionImplemented, collector.PromotionPartial, collector.PromotionFailed,
		collector.PromotionStale, collector.PromotionGated, collector.PromotionDisabled,
		collector.PromotionPermissionHidden, collector.PromotionUnsupported,
	} {
		if _, ok := counts[state]; !ok {
			t.Fatalf("status_counts missing canonical state %q (counts=%v)", state, counts)
		}
	}
	if counts[collector.PromotionImplemented] != 2 {
		t.Fatalf("implemented = %d, want 2", counts[collector.PromotionImplemented])
	}
	if counts["unknown"] != 1 {
		t.Fatalf("empty state must bucket as unknown, counts=%v", counts)
	}
	if counts["some_future_state"] != 1 {
		t.Fatalf("future state must keep its own bucket, counts=%v", counts)
	}
}

func TestCollectorReadinessHTTPStatusCountsCoverAllEntries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC)
	reader := fakeStatusReader{snapshot: statuspkg.RawSnapshot{AsOf: now}}
	handler := &StatusHandler{StatusReader: reader}
	mux := http.NewServeMux()
	handler.Mount(mux)
	// limit=2 forces a paginated subset; status_counts must still cover all.
	req := httptest.NewRequest(http.MethodGet, "/api/v0/status/collector-readiness?limit=2", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var payload struct {
		StatusCounts map[string]int `json:"status_counts"`
		Pagination   struct {
			TotalCount int `json:"total_count"`
		} `json:"pagination"`
		Readiness []map[string]any `json:"readiness"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Readiness) != 2 {
		t.Fatalf("page size = %d, want 2", len(payload.Readiness))
	}
	sum := 0
	for _, n := range payload.StatusCounts {
		sum += n
	}
	if sum != payload.Pagination.TotalCount {
		t.Fatalf("sum(status_counts) = %d, want pagination.total_count = %d (counts=%v)", sum, payload.Pagination.TotalCount, payload.StatusCounts)
	}
	if payload.Pagination.TotalCount == 0 {
		t.Fatal("pagination.total_count = 0, want the full catalog size")
	}
}

// #931 criterion 3 (queue): the domain table merges fact domains with
// shared-projection domains (pending intents + live leases), while the
// headline queue counts fact work items only. queueToMapWithDomainTotals
// exposes both universes and their exact difference so headline and table
// can never contradict silently.
func TestQueueToMapWithDomainTotalsReconcilesFactAndShared(t *testing.T) {
	t.Parallel()
	q := statuspkg.QueueSnapshot{Total: 100, Outstanding: 23, Pending: 18, InFlight: 2, Retrying: 3, DeadLetter: 1, Failed: 1}
	domains := []statuspkg.DomainBacklog{
		{Domain: "repository_projection", Outstanding: 23, InFlight: 2, Retrying: 3, DeadLetter: 1, Failed: 1},
		{Domain: "advisory_catalog_rollup", Outstanding: 0, InFlight: 1},
	}
	m := queueToMapWithDomainTotals(q, domains)
	checks := map[string]any{
		"fact_outstanding":                 23,
		"fact_in_flight":                   2,
		"domain_backlog_outstanding_total": 23,
		"domain_backlog_in_flight_total":   3,
		"shared_projection_outstanding":    0,
		"shared_projection_in_flight":      1,
		"combined_outstanding":             23,
		"combined_in_flight":               3,
		"domain_backlog_retrying_total":    3,
		"domain_backlog_dead_letter_total": 1,
		"domain_backlog_failed_total":      1,
	}
	for key, want := range checks {
		if m[key] != want {
			t.Fatalf("%s = %#v, want %#v (queue=%v)", key, m[key], want, m)
		}
	}
	// The fact-clock identity stays intact on the headline fields.
	if m["outstanding"] != 23 || m["in_flight"] != 2 {
		t.Fatalf("headline changed: outstanding=%v in_flight=%v", m["outstanding"], m["in_flight"])
	}
}

func TestQueueToMapWithDomainTotalsSharedPendingIntents(t *testing.T) {
	t.Parallel()
	// The #931 operations shape: fact queue fully drained, one shared
	// projection lease live, plus pending shared intents.
	q := statuspkg.QueueSnapshot{}
	domains := []statuspkg.DomainBacklog{
		{Domain: "advisory_catalog_rollup", Outstanding: 7, InFlight: 1},
	}
	m := queueToMapWithDomainTotals(q, domains)
	if m["shared_projection_outstanding"] != 7 || m["shared_projection_in_flight"] != 1 {
		t.Fatalf("shared = %v/%v, want 7/1 (queue=%v)", m["shared_projection_outstanding"], m["shared_projection_in_flight"], m)
	}
	if m["combined_outstanding"] != 7 || m["combined_in_flight"] != 1 {
		t.Fatalf("combined = %v/%v, want 7/1", m["combined_outstanding"], m["combined_in_flight"])
	}
}

// graphTotalsGraph serves the index-status graph reads by cypher shape.
type graphTotalsGraph struct {
	nodes         int64
	relationships int64
	errOn         string
	cyphers       []string
}

func (g *graphTotalsGraph) Run(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	g.cyphers = append(g.cyphers, cypher)
	if strings.Contains(cypher, "AS src") {
		return []map[string]any{{"src": "projector/canonical", "count": int64(3)}}, nil
	}
	return nil, nil
}

func (g *graphTotalsGraph) RunSingle(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
	g.cyphers = append(g.cyphers, cypher)
	if g.errOn != "" && strings.Contains(cypher, g.errOn) {
		return nil, errors.New("graph down")
	}
	switch {
	case strings.Contains(cypher, "AS node_count"):
		return map[string]any{"node_count": g.nodes}, nil
	case strings.Contains(cypher, "AS relationship_count"):
		return map[string]any{"relationship_count": g.relationships}, nil
	default:
		return map[string]any{"count": int64(3)}, nil
	}
}

// #931 criterion 4: index status exposes whole-graph node/relationship
// totals when a graph is configured, and omits them (never zero-fills)
// when it is not.
func TestIndexStatusExposesGraphTotals(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	graph := &graphTotalsGraph{nodes: 12345, relationships: 67890}
	handler := &StatusHandler{
		StatusReader: fakeStatusReader{snapshot: statuspkg.RawSnapshot{AsOf: asOf}},
		Neo4j:        graph,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/index", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	block, ok := payload["graph"].(map[string]any)
	if !ok {
		t.Fatalf("graph block missing: %v", payload)
	}
	if block["node_count"] != float64(12345) || block["relationship_count"] != float64(67890) {
		t.Fatalf("graph = %v, want node_count 12345 relationship_count 67890", block)
	}
}

func TestIndexStatusGraphTotalsOmittedWithoutGraphBackend(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	handler := &StatusHandler{
		StatusReader: fakeStatusReader{snapshot: statuspkg.RawSnapshot{AsOf: asOf}},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/index", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, present := payload["graph"]; present {
		t.Fatalf("graph block present without a graph backend: %v", payload["graph"])
	}
	if payload["repository_count"] != float64(0) {
		t.Fatalf("repository_count = %v, want historical 0 with no graph wired", payload["repository_count"])
	}
}

func TestIndexStatusGraphTotalsFailureSurfaces(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	graph := &graphTotalsGraph{nodes: 1, relationships: 2, errOn: "AS node_count"}
	handler := &StatusHandler{
		StatusReader: fakeStatusReader{snapshot: statuspkg.RawSnapshot{AsOf: asOf}},
		Neo4j:        graph,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/index", nil))
	if rec.Code == http.StatusOK {
		t.Fatalf("failed graph totals answered 200 (body=%s), want a surfaced error, never silent zeros", rec.Body.String())
	}
}

// #931 criterion 5: ecosystem overview repo_count uses the same indexed-only
// contract as GET /repositories (default), so the two counts agree on the
// same authorized dataset.
func TestEcosystemOverviewRepoCountUsesIndexedContract(t *testing.T) {
	t.Parallel()
	const indexed = `(coalesce(r.name, '') <> '' AND coalesce(r.evidence_source, '') IN ['projector/canonical', 'retirement/repository'])`
	for _, entry := range ecosystemOverviewCounts {
		if entry.field != "repo_count" {
			continue
		}
		if !strings.Contains(entry.cypher, indexed) {
			t.Fatalf("unscoped repo cypher missing indexed condition:\n%s", entry.cypher)
		}
		if !strings.Contains(entry.scopedCypher, indexed) {
			t.Fatalf("scoped repo cypher missing indexed condition:\n%s", entry.scopedCypher)
		}
		return
	}
	t.Fatal("no repo_count entry in ecosystemOverviewCounts")
}

// #931 criterion 3, HTTP level: on one snapshot where the fact queue is
// drained but a shared-projection lease is live, /status/operations must
// show headline 0/0 AND the exact shared remainder — never one without
// the other.
func TestGetOperationsQueueReconcilesFactAndShared(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 7, 12, 3, 0, 0, 0, time.UTC)
	reader := &fakeLiveActivityReader{}
	snapshot := statuspkg.RawSnapshot{
		AsOf:  asOf,
		Queue: statuspkg.QueueSnapshot{Total: 10, Outstanding: 0, InFlight: 0},
		DomainBacklogs: []statuspkg.DomainBacklog{
			{Domain: "advisory_catalog_rollup", Outstanding: 7, InFlight: 1},
		},
	}
	rec := operationsRequest(t, "/api/v0/status/operations", reader, snapshot)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	payload := decodeOperationsPayload(t, rec)
	queue, ok := payload["queue"].(map[string]any)
	if !ok {
		t.Fatalf("queue missing: %v", payload)
	}
	if queue["outstanding"] != float64(0) || queue["in_flight"] != float64(0) {
		t.Fatalf("fact headline = %v/%v, want 0/0", queue["outstanding"], queue["in_flight"])
	}
	if queue["shared_projection_outstanding"] != float64(7) || queue["shared_projection_in_flight"] != float64(1) {
		t.Fatalf("shared remainder = %v/%v, want 7/1 (queue=%v)", queue["shared_projection_outstanding"], queue["shared_projection_in_flight"], queue)
	}
	if queue["combined_outstanding"] != float64(7) || queue["combined_in_flight"] != float64(1) {
		t.Fatalf("combined = %v/%v, want 7/1", queue["combined_outstanding"], queue["combined_in_flight"])
	}
	if payload["domain_backlogs_truncated"] != false {
		t.Fatalf("domain_backlogs_truncated = %v, want false", payload["domain_backlogs_truncated"])
	}
}

// #931 criterion 3, HTTP level: /status/ingesters reports the same fact
// headline as operations on the same snapshot, plus the domain-table
// totals that include the shared-projection queue.
func TestListIngestersQueueTotalsAgreeWithFactHeadline(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 7, 12, 3, 0, 0, 0, time.UTC)
	snapshot := statuspkg.RawSnapshot{
		AsOf:  asOf,
		Queue: statuspkg.QueueSnapshot{Total: 10, Outstanding: 2, InFlight: 1},
		DomainBacklogs: []statuspkg.DomainBacklog{
			{Domain: "repository_projection", Outstanding: 2, InFlight: 1},
			{Domain: "advisory_catalog_rollup", Outstanding: 3, InFlight: 1},
		},
		Coordinator: &statuspkg.CoordinatorSnapshot{
			CollectorInstances: []collector.InstanceSummary{
				{InstanceID: "collector-a", CollectorKind: "git", Enabled: true, LastObservedAt: asOf, UpdatedAt: asOf},
				{InstanceID: "collector-b", CollectorKind: "aws", Enabled: true, LastObservedAt: asOf, UpdatedAt: asOf},
			},
		},
	}
	handler := &StatusHandler{StatusReader: fakeStatusReader{snapshot: snapshot}}
	mux := http.NewServeMux()
	handler.Mount(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/status/ingesters", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var payload struct {
		Ingesters []map[string]any `json:"ingesters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Ingesters) != 1 {
		t.Fatalf("ingesters = %v, want 1 row", payload.Ingesters)
	}
	entry := payload.Ingesters[0]
	if entry["queue_outstanding"] != float64(2) {
		t.Fatalf("queue_outstanding = %v, want fact headline 2", entry["queue_outstanding"])
	}
	if entry["domain_backlog_outstanding_total"] != float64(5) || entry["domain_backlog_in_flight_total"] != float64(2) {
		t.Fatalf("domain totals = %v/%v, want 5/2 (fact+shared)", entry["domain_backlog_outstanding_total"], entry["domain_backlog_in_flight_total"])
	}
	if entry["collector_instances"] != float64(2) {
		t.Fatalf("collector_instances = %v, want 2 registered instances", entry["collector_instances"])
	}
}

var _ = collector.PromotionImplemented
