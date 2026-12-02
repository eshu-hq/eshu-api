// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L4 runtime zero-core + relay preservation (census
// Proof): for every flipped L4 route, flag ON answers the
// shared-key class locally with the transport counter and the
// DefaultTransport tripwire at zero and a graph store span as
// the local evidence, while foreign credential classes still
// relay explicitly and credential-less callers still get the
// standing 401 with zero core contact. #421's scoped leg is
// relay preservation only: scoped support is NOT claimed for
// entity-map (census).

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// l4FlippedRoutes is the runtime-proof table: path plus one
// census-valid body per flipped L4 route.
var l4FlippedRoutes = []struct {
	route string
	path  string
	body  string
}{
	{"entity-map", impactEntityMapPath, `{"from":"payments","from_type":"repository"}`},
	{"contracts", impactContractsPath, `{"provider_repo_id":"repo_1"}`},
	{"explain-dependency-path", impactExplainDependencyPath, `{"source":"repo_a","target":"repo_b"}`},
	{"trace-resource-to-code", impactTraceResourceToCodePath, `{"start":"res_1"}`},
	{"resource-investigation", impactResourceInvestigationPath, `{"resource_id":"res_1"}`},
}

// TestImpactL4FlagOnRelayPreservation pins, per flipped route,
// that flag ON does not move the gate.
func TestImpactL4FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range l4FlippedRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, _ := impactBlastServer(t, library)
			serve := func(headers map[string]string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}
			for name, headers := range map[string]map[string]string{
				"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
				"oidc bearer":     {"Authorization": "Bearer [REDACTED]"},
				"browser session": {"Cookie": "eshu_session=sess_123"},
				"host-prefixed":   {"Cookie": "__Host-eshu_session=secure"},
			} {
				before := core.hits
				rec := serve(headers)
				if core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s: %d %q with core hits %d->%d, want the explicit relay", name, rec.Code, rec.Body.String(), before, core.hits)
				}
			}
			for name, headers := range map[string]map[string]string{
				"junk cookie":     {"Cookie": "tracking=abc"},
				"credential-less": {},
			} {
				before := core.hits
				rec := serve(headers)
				if rec.Code != http.StatusUnauthorized || core.hits != before {
					t.Errorf("%s: %d with core hits %d->%d, want the standing 401 and no core contact", name, rec.Code, before, core.hits)
				}
			}
			if got := library.callCount(); got != 0 {
				t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
			}
		})
	}
}

// TestImpactL4OnUsesNoDefaultClient pins the full runtime
// zero-core claim per flipped route on the real library serve.
// Not parallel: it swaps http.DefaultTransport. The contracts
// route's http leg and the path-probe routes all read the
// graph, so each must leave an impact store span; a route
// whose valid body resolves before any graph read would fail
// here loudly instead of passing vacuously.
func TestImpactL4OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range l4FlippedRoutes {
		library := impactBlastMux(t, nil, testQueryRunner(t, &fakeGraphSessions{}))
		_, handler, core, counter := impactBlastServer(t, library)

		recorder := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodPost, tc.path)
		req.Body = io.NopCloser(strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Errorf("%s: mux 404, route not served locally", tc.route)
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", tc.route, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
		}
		counter.AssertZero(t, "impact l4 "+tc.route+" real-library serve")
		found := false
		for _, span := range recorder.Snapshot() {
			if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no %s neo4j span in %v, want the local graph read", tc.route, graphread.ImpactSpanName, recorder.Snapshot())
		}
	}
}
