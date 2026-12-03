// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L5 quartet runtime zero-core + relay preservation
// (census Proof): for every flipped quartet route, flag ON
// answers the shared-key class locally with the transport
// counter and the DefaultTransport tripwire at zero and a
// graph store span as the local evidence (graph-target bodies
// reach the graph on every quartet route), while foreign
// credential classes still relay explicitly and
// credential-less callers still get the standing 401 with zero
// core contact. PG-legged routes additionally prove the
// dbReady gate: unready answers the local 503 before the
// library is touched.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// l5QuartetRoutes is the runtime-proof table: path plus one
// census-valid graph-target body per flipped quartet route.
// PG canonical bodies ride the parity suite (dead-DB 503
// shapes); the zero-core span evidence needs a body that
// reaches the graph hermetically.
var l5QuartetRoutes = []struct {
	route   string
	path    string
	body    string
	needsDB bool
}{
	{"change-surface", impactChangeSurfacePath, `{"target":"payments","kind":"repository"}`, false},
	{"change-surface/investigate", impactChangeSurfaceInvestigatePath, `{"target":"payments","kind":"repository"}`, true},
	{"pre-change", impactPreChangePath, `{"target":"payments","kind":"repository"}`, true},
	{"developer-change-plan", impactDeveloperChangePlanPath, `{"target":"payments","kind":"repository","developer_intent":"refactor auth"}`, true},
}

// TestImpactL5FlagOnRelayPreservation pins, per flipped
// quartet route, that flag ON does not move the gate.
func TestImpactL5FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range l5QuartetRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			srv, handler, core, _ := impactBlastServer(t, library)
			if tc.needsDB {
				srv.WithImpactDBReady(true)
			}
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

// TestImpactL5OnUsesNoDefaultClient pins the full runtime
// zero-core claim per flipped quartet route on the real
// library serve. Not parallel: it swaps http.DefaultTransport.
func TestImpactL5OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range l5QuartetRoutes {
		library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
		srv, handler, core, counter := impactBlastServer(t, library)
		if tc.needsDB {
			srv.WithImpactDBReady(true)
		}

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
		counter.AssertZero(t, "impact l5 "+tc.route+" real-library serve")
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

// TestImpactL5DBReadyGate pins the seam split per flipped
// route: a PG-legged route stops on the not-configured 503
// while dbReady is false (library untouched, zero core), and
// a graph-only route serves in that same state.
func TestImpactL5DBReadyGate(t *testing.T) {
	t.Parallel()

	for _, tc := range l5QuartetRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, counter := impactBlastServer(t, library)
			// dbReady deliberately false.
			rec := serveImpactPost(handler, tc.path, tc.body)
			if tc.needsDB {
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "impact compute is not configured") {
					t.Errorf("got %d %q, want the not-configured 503", rec.Code, rec.Body.String())
				}
				if got := library.callCount(); got != 0 {
					t.Errorf("library calls = %d, want 0 while the reader is unready", got)
				}
			} else {
				if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
					t.Errorf("got %d %q, want the local answer without the reader", rec.Code, rec.Body.String())
				}
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "impact l5 "+tc.route+" db-ready gate")
		})
	}
}
