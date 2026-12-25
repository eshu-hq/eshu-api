// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRelationshipSourceToolBreakdownsCypherGroupsSourceLabels guards that the
// aggregate query scans each source-owner label once while retaining the exact
// verb and source_tool grouping contract.
func TestRelationshipSourceToolBreakdownsCypherGroupsSourceLabels(t *testing.T) {
	t.Parallel()

	breakdowns := relationshipSourceToolBreakdownCyphers()
	breakdown := strings.Join(breakdowns, "\n")
	seenOwners := make(map[string]bool)
	for _, entry := range relationshipVerbCatalog {
		if entry.carriesSourceTool != (entry.sourceToolSourceLabel != "") {
			t.Fatalf(
				"%s carriesSourceTool = %t, sourceToolSourceLabel = %q; want both configured together",
				entry.verb,
				entry.carriesSourceTool,
				entry.sourceToolSourceLabel,
			)
		}
		if !entry.carriesSourceTool {
			continue
		}
		if entry.verb == "DEPENDS_ON" && entry.sourceToolSourceLabel != "Repository" {
			t.Fatalf(
				"DEPENDS_ON source_tool owner = %q, want Repository because stamped edges are repository-to-repository",
				entry.sourceToolSourceLabel,
			)
		}
		if entry.verb != "DEPENDS_ON" && entry.sourceToolSourceLabel != entry.sourceLabel {
			t.Fatalf(
				"%s source_tool owner %q differs from edge-slice source %q",
				entry.verb,
				entry.sourceToolSourceLabel,
				entry.sourceLabel,
			)
		}
		if !strings.Contains(breakdown, entry.verb) {
			t.Fatalf("aggregate breakdown cypher missing verb %s: %s", entry.verb, breakdown)
		}
		seenOwners[entry.sourceToolSourceLabel] = true
	}
	for owner := range seenOwners {
		anchor := "MATCH (s:" + owner + ")-[r:"
		if got := strings.Count(breakdown, anchor); got != 1 {
			t.Fatalf("aggregate breakdown owner %s scans = %d, want 1: %s", owner, got, breakdown)
		}
	}
	if got, want := len(breakdowns), len(seenOwners); got != want {
		t.Fatalf("aggregate breakdown queries = %d, want one per %d source owners", got, want)
	}
	for _, want := range []string{
		"source_tool IS NOT NULL",
		"type(r) AS verb",
		"r.source_tool AS source_tool",
		"count(r) AS count",
		"ORDER BY verb, source_tool",
	} {
		if !strings.Contains(breakdown, want) {
			t.Fatalf("aggregate breakdown cypher missing %q: %s", want, breakdown)
		}
	}
}

func TestGetRelationshipsCatalogPaginationAndEmptyBody(t *testing.T) {
	t.Parallel()

	reader := &fakeRelationshipsGraphReader{countByVerb: map[string]int{"CALLS": 10, "IMPORTS": 20}}
	handler := &InfraHandler{Neo4j: reader, Profile: ProfileProduction}

	// Nil/empty body succeeds with default pagination.
	reqEmpty := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/catalog", nil)
	reqEmpty.Header.Set("Accept", EnvelopeMIMEType)
	recEmpty := httptest.NewRecorder()
	handler.getRelationshipsCatalog(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("empty body status=%d, want 200; body=%s", recEmpty.Code, recEmpty.Body.String())
	}

	// Reject unknown fields and out-of-range limit/offset.
	for _, bad := range []string{`{"unknown":1}`, `{"limit":0}`, `{"limit":201}`, `{"offset":-1}`, `{"offset":10001}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/catalog", strings.NewReader(bad))
		rec := httptest.NewRecorder()
		handler.getRelationshipsCatalog(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d, want 400", bad, rec.Code)
		}
	}

	// Paged request slices verbs while preserving whole-catalog verb_count/total_edges.
	req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/catalog", strings.NewReader(`{"limit":5,"offset":2}`))
	req.Header.Set("Accept", EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	handler.getRelationshipsCatalog(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env ResponseEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	data := env.Data.(map[string]any)
	verbs := data["verbs"].([]any)
	if len(verbs) != 5 || data["count"] != float64(5) || int(data["verb_count"].(float64)) != len(relationshipVerbCatalog) {
		t.Fatalf("unexpected catalog page: %#v", data)
	}
	if data["limit"] != float64(5) || data["offset"] != float64(2) || data["truncated"] != true || data["next_offset"] != float64(7) {
		t.Fatalf("unexpected catalog pagination fields: %#v", data)
	}
	pm := data["pagination"].(map[string]any)
	if pm["mode"] != "offset" || int(pm["total_count"].(float64)) != len(relationshipVerbCatalog) || pm["total_count_accuracy"] != "exact" || pm["has_more"] != true {
		t.Fatalf("pagination = %#v", pm)
	}
}
