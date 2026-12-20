// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L6 trace-exposure-path runtime zero-core + relay
// preservation (census Proof): flag ON answers the shared-key
// class locally with the transport counter and the
// DefaultTransport tripwire at zero. The route is PG-anchor
// first, so the graph store span evidence runs over the
// hermetic fake content DB: the anchor resolves and classifies
// there, and only then does the traversal reach the graph.
// Foreign credential classes still relay explicitly,
// credential-less callers still get the standing 401 with zero
// core contact, and an unready impact reader answers the local
// 503 before the library is touched (dbReady gate).

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const l6ExposureBody = `{"source_entity_id":"corpus-exposure-handler"}`

// TestImpactL6FlagOnAuthMatrixFailClosed401 pins that flag ON does
// not move the gate for trace-exposure-path.
func TestImpactL6FlagOnAuthMatrixFailClosed401(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core := impactQuartetServer(t, library)
	serve := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, impactTraceExposurePathPath, strings.NewReader(l6ExposureBody))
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
		"junk cookie":     {"Cookie": "tracking=abc"},
		"credential-less": {},
	} {
		rec := serve(headers)
		if rec.Code != http.StatusUnauthorized || core.hits != 0 {
			t.Errorf("%s: %d with core hits=%d, want standing 401 and no core contact", name, rec.Code, core.hits)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
	}
}

// TestImpactL6OnUsesNoDefaultClient pins the full runtime
// zero-core claim on the real library serve. Not parallel: it
// swaps http.DefaultTransport.
func TestImpactL6OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, body := range []string{
		l6ExposureBody,
		`{"source":"payments","repo_id":"repo_1"}`,
	} {
		library := impactBlastMux(t, fakeContentDB(t), testQueryRunner(t, &fakeGraphSessions{}))
		_, handler, core := impactQuartetServer(t, library)

		recorder := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodPost, impactTraceExposurePathPath)
		req.Body = io.NopCloser(strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: serve = %d %q, want the classified local 200", body, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", body, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", body, core.hits)
		}
		found := false
		for _, span := range recorder.Snapshot() {
			if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no %s neo4j span in %v, want the local traversal", body, graphread.ImpactSpanName, recorder.Snapshot())
		}
	}
}

// TestImpactL6DBReadyGate pins the PG-anchor leg's seam split:
// while dbReady is false the route stops on the not-configured
// 503 (library untouched, zero core).
func TestImpactL6DBReadyGate(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core := impactBlastServer(t, library)
	// dbReady deliberately false.
	rec := serveImpactPost(handler, impactTraceExposurePathPath, l6ExposureBody)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "impact compute is not configured") {
		t.Errorf("got %d %q, want the not-configured 503", rec.Code, rec.Body.String())
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0 while the reader is unready", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
