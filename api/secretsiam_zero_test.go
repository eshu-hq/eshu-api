// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Secrets/IAM zero-core proof for the four PG-only list routes
// (findings drive PR1; posture-summary's proofs are in
// secretsiam_summary_zero_test.go): the static claim
// per flipped list route under AssertNoCorePath, the runtime P-READ proof
// through the real library over the production span connector (one
// "findings read" span per list, none on a denial), a positive control
// on the same counter, the relay-preservation gate pins, and the
// DefaultTransport tripwire.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestZeroCore_SecretsIAMClaims is the static zero-core half: each
// flipped list route's local terminal reaches no core sink.
func TestZeroCore_SecretsIAMClaims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/secrets-iam/identity-trust-chains", Handler: "Server.serveSecretsIAMIdentityTrustChainsLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/secrets-iam/posture-gaps", Handler: "Server.serveSecretsIAMPostureGapsLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/secrets-iam/privilege-posture-observations", Handler: "Server.serveSecretsIAMPrivilegePostureObservationsLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/secrets-iam/secret-access-paths", Handler: "Server.serveSecretsIAMSecretAccessPathsLocal", Credential: "shared-key"},
	})
}

// TestSecretsIAMProofRead is the runtime P-READ proof per flipped list
// route: shared-key ON success emits exactly one findings postgresql
// read span with zero core calls; the credential-less and wrong-key
// denials are span-silent with zero core calls.
func TestSecretsIAMProofRead(t *testing.T) {
	t.Parallel()

	library := secretsIAMSeededMux(t, secretsIAMSeed())
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true}).WithFindingsLibrary(library).WithFindingsDBReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	var cases []ProofCase
	for _, p := range secretsIAMFlippedPaths {
		target := p + "?scope_id=S&limit=10"
		cases = append(cases,
			ProofCase{
				Name: p + " local success", Kind: ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: target, Credential: "valid"}},
				WantStatuses: []int{http.StatusOK},
				WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
			},
			ProofCase{
				Name: p + " credential-less silence", Kind: ProofRead,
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
}

// TestSecretsIAMProofPositiveControl pins that the counter the proof
// believes is live: on the same ON server, a foreign Bearer relays and
// counts exactly one core call.
func TestSecretsIAMProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := secretsIAMServer(t, library, true)
	req := authedRequest(http.MethodGet, secretsIAMFlippedPaths[0]+"?scope_id=S&limit=10")
	req.Header.Set("Authorization", "Bearer [REDACTED]")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("relay counted %d core calls (%d hits, %d library), want exactly 1 and no library", counter.Calls(), core.hits, library.callCount())
	}
}

// TestSecretsIAMFlagOnRelayPreservation pins, per flipped list route, that
// flag ON does not move the gate: non-key Bearers and session cookies
// relay, junk cookies and credential-less calls keep the standing 401
// with zero core contact, and the library is never asked.
func TestSecretsIAMFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, p := range secretsIAMFlippedPaths {
		t.Run(p, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, _ := secretsIAMServer(t, library, true)
			serve := func(headers map[string]string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, p+"?scope_id=S&limit=10", nil)
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}
			for name, headers := range map[string]map[string]string{
				"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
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

// TestSecretsIAMNotReadyNeverRelays pins flag ON with the lane not
// ready: every flipped list route and its slash twin answers the local 503
// with zero core contact and an untouched library.
func TestSecretsIAMNotReadyNeverRelays(t *testing.T) {
	t.Parallel()

	for _, p := range secretsIAMFlippedPaths {
		for _, target := range []string{p + "?scope_id=S&limit=10", p + "/"} {
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, counter := secretsIAMServer(t, library, false)
			rec := serveSecretsIAMIdentical(handler, target, "", nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
				t.Errorf("%s = %d %q, want the not-configured 503", target, rec.Code, rec.Body.String())
			}
			if core.hits != 0 || library.callCount() != 0 {
				t.Errorf("%s: core %d library %d, want 0 and 0", target, core.hits, library.callCount())
			}
			counter.AssertZero(t, "secrets-iam not ready "+target)
		}
	}
}

// TestSecretsIAMOnUsesNoDefaultClient pins the runtime zero-core
// claim on the real library serve with the DefaultTransport
// tripwire. Not parallel: it swaps http.DefaultTransport.
func TestSecretsIAMOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, p := range secretsIAMFlippedPaths {
		library := secretsIAMSeededMux(t, secretsIAMSeed())
		_, handler, core, counter := secretsIAMServer(t, library, true)
		rec := serveSecretsIAMIdentical(handler, p+"?scope_id=S&limit=10", "", nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d %q, want the local 200", p, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", p, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", p, core.hits)
		}
		counter.AssertZero(t, "secrets-iam "+p+" real-library serve")
	}
}
