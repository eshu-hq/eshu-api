// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshness

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/changedsince"
)

// TestServiceChangedSinceNormalizesCanonicalServiceIDs pins #13600:
// lineage rows are keyed by the bare catalog service name, so graph-form
// ids (service:<name>, workload:<name>, and the repo-scoped workload
// handle) resolve to that name before the exact-match lineage read.
func TestServiceChangedSinceNormalizesCanonicalServiceIDs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		requestID string
		want      string
	}{
		{"bare name unchanged", "svc-checkout", "svc-checkout"},
		{"service prefix", "service%3Asvc-checkout", "svc-checkout"},
		{"workload prefix", "workload%3Asvc-checkout", "svc-checkout"},
		{"repo scoped workload", "workload%3Arepository%3Arepository%3Ar_abc%3Asvc-checkout", "svc-checkout"},
		{"repo scoped workload bare repo", "workload%3Arepository%3Ar_abc%3Asvc-checkout", "svc-checkout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := &recordingServiceChangedSinceReader{summary: changedsince.ServiceSummary{
				ServiceID:                 "svc-checkout",
				SinceGenerationID:         "gen-prior",
				CurrentActiveGenerationID: "gen-current",
				SampleLimit:               25,
			}}
			mux := newServiceChangedSinceMux(reader)
			w := doFreshnessRequest(t, mux,
				"/api/v0/freshness/services/changed-since?service_id="+tc.requestID+"&since_generation_id=gen-prior")
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
			}
			if reader.lastFilter.ServiceID != tc.want {
				t.Fatalf("filter ServiceID = %q, want %q", reader.lastFilter.ServiceID, tc.want)
			}
		})
	}
}

// TestServiceChangedSinceNotFoundNamesCatalogPrerequisite pins that the
// route's single not-found answer (kept byte-identical for unknown and
// ungranted services) names the Backstage service_catalog lineage
// prerequisite, so an operator can tell why a real service has no
// changed-since lineage.
func TestServiceChangedSinceNotFoundNamesCatalogPrerequisite(t *testing.T) {
	t.Parallel()

	reader := &recordingServiceChangedSinceReader{summary: changedsince.ServiceSummary{}}
	mux := newServiceChangedSinceMux(reader)

	w := doFreshnessRequest(t, mux, "/api/v0/freshness/services/changed-since?service_id=missing&since_generation_id=gen-prior")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body = %s", w.Code, w.Body.String())
	}
	envelope := decodeFreshnessEnvelope(t, w)
	if envelope.Error == nil {
		t.Fatalf("expected an error envelope, got %+v", envelope)
	}
	if !strings.Contains(envelope.Error.Message, "service_catalog") {
		t.Fatalf("error message = %q, want it to name the service_catalog prerequisite", envelope.Error.Message)
	}
	if got := envelope.Error.Details["reason"]; got != "service_materialization_lineage_missing" {
		t.Fatalf("error.details.reason = %#v, want service_materialization_lineage_missing", got)
	}
	omissions, ok := envelope.Error.Details["omissions"].([]any)
	if !ok || len(omissions) != 1 {
		t.Fatalf("error.details.omissions = %#v, want one entry", envelope.Error.Details["omissions"])
	}
	first, _ := omissions[0].(map[string]any)
	if first["code"] != "service_materialization_lineage_missing" {
		t.Fatalf("omissions[0].code = %#v, want service_materialization_lineage_missing", first["code"])
	}

	// Non-envelope callers also receive reason and omissions on 404.
	req := httptest.NewRequest(http.MethodGet, "/api/v0/freshness/services/changed-since?service_id=missing&since_generation_id=gen-prior", nil)
	plain := httptest.NewRecorder()
	mux.ServeHTTP(plain, req)
	if plain.Code != http.StatusNotFound {
		t.Fatalf("plain status = %d, want 404", plain.Code)
	}
	var plainBody map[string]any
	if err := json.Unmarshal(plain.Body.Bytes(), &plainBody); err != nil {
		t.Fatalf("decode plain 404: %v", err)
	}
	if got := plainBody["reason"]; got != "service_materialization_lineage_missing" {
		t.Fatalf("plain reason = %#v, want service_materialization_lineage_missing", got)
	}
}

// TestServiceChangedSinceNormalizesRepositoryScopeID pins #13600: callers
// passing a repository-shaped scope_id (repository:r_... or r_...) resolve
// to the canonical git-repository-scope: id stored in
// service_materialization_generations.scope_id.
func TestServiceChangedSinceNormalizesRepositoryScopeID(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		scopeID string
		want    string
	}{
		{"canonical repository id", "repository%3Ar_abc123", "git-repository-scope:repository:r_abc123"},
		{"bare hash repository id", "r_abc123", "git-repository-scope:repository:r_abc123"},
		{"already prefixed scope id", "git-repository-scope%3Arepository%3Ar_abc123", "git-repository-scope:repository:r_abc123"},
		{"legacy scope name unchanged", "scope-a", "scope-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := &recordingServiceChangedSinceReader{summary: changedsince.ServiceSummary{
				ServiceID:                 "svc-checkout",
				ScopeID:                   tc.want,
				SinceGenerationID:         "gen-prior",
				CurrentActiveGenerationID: "gen-current",
				SampleLimit:               25,
			}}
			mux := newServiceChangedSinceMux(reader)
			w := doFreshnessRequest(t, mux,
				"/api/v0/freshness/services/changed-since?service_id=svc-checkout&scope_id="+tc.scopeID+"&since_generation_id=gen-prior")
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
			}
			if reader.lastFilter.ScopeID != tc.want {
				t.Fatalf("filter ScopeID = %q, want %q", reader.lastFilter.ScopeID, tc.want)
			}
		})
	}
}

// TestServiceChangedSinceUnavailableSurfacesReasonAndOmissions pins #13600:
// an unavailable diff (no active materialization generation) surfaces explicit
// machine-readable reason and omissions.
func TestServiceChangedSinceUnavailableSurfacesReasonAndOmissions(t *testing.T) {
	t.Parallel()

	reader := &recordingServiceChangedSinceReader{summary: changedsince.ServiceSummary{
		ServiceID:   "svc-checkout",
		SampleLimit: 25,
		Unavailable: true,
		Categories: []changedsince.CategoryDelta{
			{Category: changedsince.CategoryOwnership, Unavailable: true},
		},
	}}
	mux := newServiceChangedSinceMux(reader)
	w := doFreshnessRequest(t, mux, "/api/v0/freshness/services/changed-since?service_id=svc-checkout&since_generation_id=gen-prior")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	data := decodeFreshnessEnvelope(t, w).Data.(map[string]any)
	if got := data["reason"]; got != "service_active_generation_missing" {
		t.Fatalf("reason = %#v, want service_active_generation_missing", got)
	}
	omissions, ok := data["omissions"].([]any)
	if !ok || len(omissions) != 1 {
		t.Fatalf("omissions = %#v, want one entry", data["omissions"])
	}
	if got := normalizeServiceChangedSinceServiceID("workload:repository:r_abc"); got != "workload:repository:r_abc" {
		t.Fatalf("malformed workload:repository:r_abc normalized to %q, want unchanged", got)
	}
	if got := normalizeServiceChangedSinceServiceID("workload:repository:repository:r_abc"); got != "workload:repository:repository:r_abc" {
		t.Fatalf("malformed workload:repository:repository:r_abc normalized to %q, want unchanged", got)
	}
	if got := normalizeServiceChangedSinceServiceID("workload:repository:r_abc:checkout"); got != "checkout" {
		t.Fatalf("workload:repository:r_abc:checkout normalized to %q, want checkout", got)
	}
}
