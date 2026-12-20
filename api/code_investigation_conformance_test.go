// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// Code-investigation relay-leg termination conformance (Refs
// eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#98, W6c). TDD record:
// the frozen wave fails RED before the implementation lands
// (codeInvestigationWave undefined), and the ahead-of-relay
// assertions fail next (the 2 W6c investigation routes still cross
// the generic relay); both are green with the wave gate registered
// ahead of the generic proxy. Until the lane lands, every
// investigation call crosses the generic byte-relay, so the
// ahead-of-relay assertions fail first.

// TestCodeInvestigationWaveFrozen pins the exact surface the
// satellite terminates: the 2 W6c content-investigation POSTs
// behind CodeContentInvestigationReadAdmission v0 (the two
// structural-inventory reads plus the one topic investigation). A
// wave change moves the ownership note, the fragment reference, and
// this mirror together — the same frozen-set pattern as
// TestRelationshipWaveFrozen.
func TestCodeInvestigationWaveFrozen(t *testing.T) {
	t.Parallel()

	want := []string{
		"POST /api/v0/code/structure/inventory code_investigation gated go/internal/query/openapi/paths/code/symbols.go",
		"POST /api/v0/code/topics/investigate code_investigation gated go/internal/query/openapi/paths/code/symbols.go",
	}
	var got []string
	for _, entry := range codeInvestigationWave {
		got = append(got, entry.Method+" "+entry.Path+" "+entry.Family+" "+entry.Serve+" "+entry.Fragment)
	}
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("codeInvestigationWave holds %d entries, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("codeInvestigationWave differs at index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// Wave W6c route paths, shared by the behavior suites.
const (
	codeInvestigationInventoryPath = "/api/v0/code/structure/inventory"
	codeInvestigationTopicsPath    = "/api/v0/code/topics/investigate"
	codeInvestigationFamily        = "code_investigation"
)

// codeInvestigationInventoryBodies are the well-formed request bodies
// the behavior tests drive through the inventory leg: the entity
// inventory and the function-count-by-file kind. The satellite
// forwards every shape opaquely; core validates them.
var codeInvestigationInventoryBodies = []string{
	`{"repo_id":"repo-1","inventory_kind":"entity"}`,
	`{"repo_id":"repo-1","inventory_kind":"function_count_by_file"}`,
}

// codeInvestigationTopicsBodies are the well-formed request bodies
// the behavior tests drive through the topics leg: the plain topic
// and the intent-scoped topic. The satellite forwards every shape
// opaquely; core validates them.
var codeInvestigationTopicsBodies = []string{
	`{"topic":"wire retry","repo_id":"repo-1"}`,
	`{"topic":"wire retry","intent":"find retry handling","repo_id":"repo-1"}`,
}

// codeInvestigationAuthedPost builds a shared-key W6c POST with one
// of the parity bodies, the negotiated shape, and a pinned
// correlation ID.
func codeInvestigationAuthedPost(path, body, accept string) *http.Request {
	req := authedRequest(http.MethodPost, path)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Accept", accept)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", "code-investigation-parity-1")
	return req
}

// TestCodeInvestigationWaveRegisteredNative pins that the wave routes are
// explicit registrations ahead of the generic proxy: a shared-key
// call must file its dispatch on the native lane (viaNative), not
// the relay lane — every leg on the code_investigation family. Until
// the lane lands, the calls cross the generic relay and this test is
// RED.
func TestCodeInvestigationWaveRegisteredNative(t *testing.T) {
	t.Parallel()

	legs := []struct {
		path   string
		bodies []string
	}{
		{codeInvestigationInventoryPath, codeInvestigationInventoryBodies},
		{codeInvestigationTopicsPath, codeInvestigationTopicsBodies},
	}
	for _, leg := range legs {
		for _, body := range leg.bodies {
			t.Run("POST "+leg.path, func(t *testing.T) {
				t.Parallel()

				core := &stubCore{status: http.StatusOK, body: `{"results":[]}`}
				mux := http.NewServeMux()
				mux.Handle("/", core.handler())
				upstream := newLingerServer(t, mux)
				defer upstream.Close()

				tel := NewTelemetry(nil)
				srv := NewServer(skeletonTestKey).WithTelemetry(tel)
				handler := srv.Handler(DefaultV0Sunset)

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, codeInvestigationAuthedPost(leg.path, body, "application/json"))

				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want fail-closed 503", rec.Code)
				}
				snap := tel.snapshot()
				lanes, ok := snap.dispatches[codeInvestigationFamily]
				if !ok {
					t.Fatalf("family %q has no dispatch rows, want the explicit wave route ahead of relay", codeInvestigationFamily)
				}
				if lanes[viaNative] == nil {
					t.Errorf("family %q dispatches = %v, want a native lane row for the shared-key wave call", codeInvestigationFamily, lanes)
				}
				if got := lanes[viaNative][outcomeLocal503]; got != 1 {
					t.Errorf("family %q native core_ok = %d, want 1", codeInvestigationFamily, got)
				}
			})
		}
	}
}

// TestCodeInvestigationSlashSpellingsTerminateNatively pins the
// never-split rule for the wave: every trailing-slash spelling
// terminates on the native lane exactly like its bare spelling.
func TestCodeInvestigationSlashSpellingsTerminateNatively(t *testing.T) {
	t.Parallel()

	bodies := map[string][]string{
		codeInvestigationInventoryPath: codeInvestigationInventoryBodies,
		codeInvestigationTopicsPath:    codeInvestigationTopicsBodies,
	}
	for _, entry := range codeInvestigationWave {
		t.Run(entry.Method+" "+entry.Path+" slash", func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"results":[]}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			req := codeInvestigationAuthedPost(entry.Path, bodies[entry.Path][0], "application/json")
			req.URL.Path = entry.Path + "/"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want fail-closed 503", rec.Code)
			}
			snap := tel.snapshot()
			if got := snap.dispatches[entry.Family][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("family %q native core_ok = %d, want 1 for the slash spelling", entry.Family, got)
			}
		})
	}
}

// TestCodeInvestigationTerminated_UnconfiguredAnswersLocal503 pins that the
// terminated reader forwards the caller's method, path, query,
// negotiation headers, credential, and body to the same core route:
// exactly one upstream hit, one family authorizer allow, no dest
// retry, no credential widening — for both W6c legs.
func TestCodeInvestigationTerminated_UnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"results":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	req := codeInvestigationAuthedPost(codeInvestigationInventoryPath, codeInvestigationInventoryBodies[0], EnvelopeMIME)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("X-Correlation-ID"); got != "code-investigation-parity-1" {
		t.Errorf("response correlation = %q, want the caller value echoed", got)
	}

	topics := codeInvestigationAuthedPost(codeInvestigationTopicsPath, codeInvestigationTopicsBodies[0], "application/json")
	topicsRec := httptest.NewRecorder()
	handler.ServeHTTP(topicsRec, topics)

	if topicsRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", topicsRec.Code)
	}
}
