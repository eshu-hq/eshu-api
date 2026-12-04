// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Documentation zero-core proof (eshu-hq/eshu-api#213–#218): the
// static claim per flipped route under AssertNoCorePath, the runtime
// P-READ proof through the real library over the production span
// connector (at least one "findings read" span per local success, none
// on a denial), a positive control on the same counter, the
// relay-preservation gate pins, and the DefaultTransport tripwire.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestZeroCore_DocumentationClaims is the static zero-core half: each
// flipped route's local terminal reaches no core sink.
func TestZeroCore_DocumentationClaims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + documentationFlippedPatterns[0], Handler: "Server.serveDocumentationPacketFreshnessLocal", Credential: "shared-key"},
		{Pattern: "GET " + documentationFlippedPatterns[1], Handler: "Server.serveDocumentationFactsLocal", Credential: "shared-key"},
		{Pattern: "GET " + documentationFlippedPatterns[2], Handler: "Server.serveDocumentationFindingsLocal", Credential: "shared-key"},
		{Pattern: "GET " + documentationFlippedPatterns[3], Handler: "Server.serveDocumentationFindingsCountLocal", Credential: "shared-key"},
		{Pattern: "GET " + documentationFlippedPatterns[4], Handler: "Server.serveDocumentationFindingsInventoryLocal", Credential: "shared-key"},
		{Pattern: "GET " + documentationFlippedPatterns[5], Handler: "Server.serveDocumentationFindingPacketLocal", Credential: "shared-key"},
	})
}

// TestDocumentationProofRead is the runtime P-READ proof per flipped
// route: a shared-key ON answer from the real library emits at least
// one findings postgresql read span with zero core calls; the
// credential-less denial is span-silent with zero core calls. The
// exact per-statement span counts are pinned live
// (cmd/eshu-api TestDocumentationReaderLive), where every statement
// returns rows.
func TestDocumentationProofRead(t *testing.T) {
	t.Parallel()

	fake := &documentationFakeDB{}
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{Documentation: true}).
		WithFindingsLibrary(documentationMux(t, fake)).WithFindingsDBReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	statuses := []int{http.StatusNotFound, http.StatusOK, http.StatusOK, http.StatusOK, http.StatusOK, http.StatusNotFound}
	var cases []ProofCase
	for i, target := range documentationRouteTargets {
		cases = append(cases,
			ProofCase{
				Name: target + " local answer", Kind: ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: target, Credential: "valid"}},
				WantStatuses: []int{statuses[i]},
				WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 4}},
			},
			ProofCase{
				Name: target + " credential-less silence", Kind: ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: target, Credential: "missing"}},
				WantStatuses: []int{http.StatusUnauthorized},
			},
		)
	}
	RunProof(t, handler, counter, rec, cases)
	for _, span := range rec.Snapshot() {
		if span.Name != "findings read" {
			t.Errorf("span %+v, want only the findings read label", span)
		}
	}
	if fake.queries.Load() == 0 {
		t.Fatal("no statement reached the fake: the proof is vacuous")
	}
}

// TestDocumentationProofPositiveControl pins that the counter the proof
// believes is live: on the same ON server, a foreign Bearer relays and
// counts exactly one core call.
func TestDocumentationProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := documentationServer(t, library, true)
	req := authedRequest(http.MethodGet, documentationRouteTargets[2])
	req.Header.Set("Authorization", "Bearer scoped-token-abc")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("relay counted %d core calls (%d hits, %d library), want exactly 1 and no library", counter.Calls(), core.hits, library.callCount())
	}
}

// TestDocumentationFlagOnRelayPreservation pins, per flipped route,
// that flag ON does not move the gate: non-key Bearers and session
// cookies relay, junk cookies and credential-less calls keep the
// standing 401 with zero core contact, and the library is never asked.
func TestDocumentationFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, target := range documentationRouteTargets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, _ := documentationServer(t, library, true)
			serve := func(headers map[string]string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, target, nil)
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}
			for name, headers := range map[string]map[string]string{
				"scoped bearer":   {"Authorization": "Bearer scoped-token-abc"},
				"wrong key":       {"Authorization": "Bearer wrong-key"},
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

// TestDocumentationEmptyAPIKeyFailsClosed pins the gate's empty-key
// row: a server with no configured key answers 401 on every route,
// flag ON, with zero core contact and an untouched library.
func TestDocumentationEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("http://core.invalid", "").
		WithFindingsFlags(FindingsFlags{Documentation: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(true)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)
	for _, target := range documentationRouteTargets {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer anything")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", target, rec.Code)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	counter.AssertZero(t, "documentation empty api key")
}

// TestDocumentationOnUsesNoDefaultClient pins the runtime zero-core
// claim on the real library serve with the DefaultTransport tripwire.
// Not parallel: it swaps http.DefaultTransport.
func TestDocumentationOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, target := range documentationRouteTargets {
		_, handler, core, counter := documentationServer(t, documentationMux(t, &documentationFakeDB{}), true)
		rec := serveSecretsIAMIdentical(handler, target, "", nil)
		if rec.Code >= http.StatusInternalServerError {
			t.Errorf("%s = %d %q, want a local non-5xx answer", target, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", target, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", target, core.hits)
		}
		counter.AssertZero(t, "documentation "+target+" real-library serve")
	}
}
