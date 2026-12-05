// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// AWS runtime-drift zero-core and seam proofs (eshu-hq/eshu-api#369):
// selector isolation (only POST /api/v0/aws/runtime-drift/findings,
// leaving all 5 /api/v0/iac/* routes and all 15 sibling W8a routes
// untouched), flag-OFF byte-identical core forward, 4-layer runtime
// P-READ proof over the real library and production "findings read"
// span connector (2 PG read spans, 0 Neo4j spans, 0 core calls),
// positive controls, foreign-credential explicit relay (viaRelay) and
// unauth/junk-cookie/empty-key 401, fail-closed 503s (including graph
// independence: !findingsGraphReady must NOT 503 #369), and the
// DefaultTransport tripwire. The static RouteClaim entry lives in
// api/zerocore_census_test.go (TestZeroCore_AWSRuntimeDriftClaim).

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const awsRuntimeDriftDefaultBody = `{"account_id":"123456789012","limit":10}`

// TestAWSRuntimeDriftSelectorAndFlagIndependence pins selector
// isolation and flag independence:
//   - awsRuntimeDriftTerminal claims ONLY /api/v0/aws/runtime-drift/findings.
//   - iacTerminal and terraformDriftTerminal never claim /api/v0/aws/runtime-drift/findings.
//   - With AWSRuntimeDrift=true alone, #369 routes locally while all 5
//     /api/v0/iac/* routes, /api/v0/iac/dead, and all 15 sibling W8a
//     routes (including POST /api/v0/terraform/config-state-drift/findings)
//     keep forwarding to core with 0 library calls.
//   - With AWSRuntimeDrift=false (even with all 5 sibling flags ON,
//     including TerraformDrift=true), #369 forwards byte-identically
//     to core with 0 library calls.
func TestAWSRuntimeDriftSelectorAndFlagIndependence(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	if srv.awsRuntimeDriftTerminal(awsRuntimeDriftFindingsPath) == nil {
		t.Fatalf("awsRuntimeDriftTerminal(%s) = nil, want routed terminal", awsRuntimeDriftFindingsPath)
	}
	if srv.iacTerminal(awsRuntimeDriftFindingsPath) != nil {
		t.Fatalf("iacTerminal(%s) != nil, want nil (iacTerminal must stay untouched)", awsRuntimeDriftFindingsPath)
	}
	if srv.terraformDriftTerminal(awsRuntimeDriftFindingsPath) != nil {
		t.Fatalf("terraformDriftTerminal(%s) != nil, want nil (terraformDriftTerminal must stay independent of #369)", awsRuntimeDriftFindingsPath)
	}
	for _, p := range append(append([]string(nil), iacFlippedPaths...), "/api/v0/iac/dead", awsRuntimeDriftFindingsPath+"/") {
		if srv.awsRuntimeDriftTerminal(p) != nil {
			t.Errorf("awsRuntimeDriftTerminal(%s) != nil, want nil", p)
		}
	}
	for _, entry := range w8aWave {
		want := entry.Path == awsRuntimeDriftFindingsPath
		if got := srv.awsRuntimeDriftTerminal(entry.Path) != nil; got != want {
			t.Errorf("awsRuntimeDriftTerminal(%s) = %v, want %v", entry.Path, got, want)
		}
	}

	// AWSRuntimeDrift=true alone: only #369 hits the library; every
	// /api/v0/iac/* route and all 15 sibling W8a routes still hit core.
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := awsRuntimeDriftServer(t, library, true, false)

	rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` || library.callCount() != 1 || core.hits != 0 {
		t.Fatalf("ON #369 = %d %q (library %d, core %d), want local 200", rec.Code, rec.Body.String(), library.callCount(), core.hits)
	}

	for _, route := range append(append([]string(nil), iacNativeRoutes...), iacResourcesRoutes...) {
		method, path, _ := strings.Cut(route, " ")
		beforeCore, beforeLib := core.hits, library.callCount()
		req := authedRequest(method, path)
		if method == http.MethodPost {
			req.Body = io.NopCloser(strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
		}
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, req)
		if core.hits != beforeCore+1 || library.callCount() != beforeLib {
			t.Errorf("IaC route %s with AWSRuntimeDrift=true: core %d->%d, lib %d->%d; want 1 forward, 0 library",
				route, beforeCore, core.hits, beforeLib, library.callCount())
		}
	}

	siblingW8a := 0
	for _, entry := range w8aWave {
		if entry.Path == awsRuntimeDriftFindingsPath {
			continue
		}
		siblingW8a++
		beforeCore, beforeLib := core.hits, library.callCount()
		req := authedRequest(entry.Method, entry.Path)
		if entry.Method == http.MethodPost {
			req.Body = io.NopCloser(strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
		}
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, req)
		if core.hits != beforeCore+1 || library.callCount() != beforeLib {
			t.Errorf("sibling W8a %s %s with AWSRuntimeDrift=true: core %d->%d, lib %d->%d; want 1 forward, 0 library",
				entry.Method, entry.Path, beforeCore, core.hits, beforeLib, library.callCount())
		}
	}
	if siblingW8a != 15 {
		t.Fatalf("checked %d sibling W8a routes, want 15", siblingW8a)
	}

	// Flag OFF (even with all 5 sibling flags ON): byte-identical core forward.
	offLib := &countingLibrary{body: `{"local":true}`}
	offCore := &stubCore{status: http.StatusOK, body: `{"relayed":"byte-exact"}`}
	upstream := newLingerServer(t, offCore.handler())
	t.Cleanup(upstream.Close)
	offSrv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{Documentation: true, SecretsIAM: true, IaC: true, IaCDead: true, TerraformDrift: true, AWSRuntimeDrift: false}).
		WithFindingsLibrary(offLib).WithFindingsDBReady(true).WithFindingsGraphReady(true)
	offCounter := InstallCoreCallCounter(offSrv)
	offRec := serveAWSRuntimeDrift(offSrv.Handler(DefaultV0Sunset), awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if offRec.Code != http.StatusOK || offRec.Body.String() != `{"relayed":"byte-exact"}` {
		t.Fatalf("OFF #369 = %d %q, want byte-exact core forward", offRec.Code, offRec.Body.String())
	}
	if offCore.hits != 1 || offCounter.Calls() != 1 || offLib.callCount() != 0 {
		t.Fatalf("OFF #369 core=%d counter=%d lib=%d, want 1, 1, 0", offCore.hits, offCounter.Calls(), offLib.callCount())
	}
	if offCore.lastPath != awsRuntimeDriftFindingsPath || offCore.lastBody != awsRuntimeDriftDefaultBody {
		t.Errorf("OFF #369 forwarded %s %q, want %s %q", offCore.lastPath, offCore.lastBody, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody)
	}
}

// TestAWSRuntimeDriftProofRead is the 4-layer runtime P-READ proof:
// shared-key ON success emits exactly 2 "findings read" PostgreSQL read
// spans (COUNT(*) and list) and 0 Neo4j spans with 0 core calls;
// credential-less denial is span-silent with 0 core calls.
func TestAWSRuntimeDriftProofRead(t *testing.T) {
	t.Parallel()

	library := awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed())
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{AWSRuntimeDrift: true}).
		WithFindingsLibrary(library).
		WithFindingsDBReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "aws runtime-drift local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: awsRuntimeDriftFindingsPath, Credential: "valid", Body: awsRuntimeDriftDefaultBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 2, Max: 2},
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name: "aws runtime-drift credential-less silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: awsRuntimeDriftFindingsPath, Credential: "missing", Body: awsRuntimeDriftDefaultBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
	for _, span := range rec.Snapshot() {
		if span.System != StoreSystemPostgreSQL || span.Name != "findings read" {
			t.Errorf("span %+v, want only postgresql findings read", span)
		}
	}
}

// TestAWSRuntimeDriftProofPositiveControl pins that the counter the
// proof believes is live: both foreign-Bearer relay (flag ON) and
// shared-key forward (flag OFF) count exactly one core call.
func TestAWSRuntimeDriftProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := awsRuntimeDriftServer(t, library, true, false)

	// Flag ON + foreign Bearer -> explicit relay (1 core call, 0 library).
	rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "",
		map[string]string{"Authorization": "Bearer [REDACTED]"})
	if rec.Code != http.StatusOK || counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("ON foreign relay = %d (counter %d, core %d, lib %d), want 200, 1, 1, 0",
			rec.Code, counter.Calls(), core.hits, library.callCount())
	}

	// Flag OFF + shared key -> forward (second core call, still 0 library).
	srv.WithFindingsFlags(FindingsFlags{})
	rec = serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusOK || counter.Calls() != 2 || core.hits != 2 || library.callCount() != 0 {
		t.Fatalf("OFF shared-key forward = %d (counter %d, core %d, lib %d), want 200, 2, 2, 0",
			rec.Code, counter.Calls(), core.hits, library.callCount())
	}
}

// TestAWSRuntimeDriftFlagOnRelayPreservation pins that flag ON keeps
// w8aReadGate intact: foreign credentials (non-key Bearers, session
// cookies) relay explicitly on viaRelay; credential-less callers, junk
// cookies, and empty-configured-key servers answer local 401 with zero
// core contact and zero library calls.
func TestAWSRuntimeDriftFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	srv, _, core, counter := awsRuntimeDriftServer(t, library, true, false)
	srv.WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
		"wrong key":       {"Authorization": "Bearer wrong-key"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
		"host-prefixed":   {"Cookie": "__Host-eshu_session=secure"},
	} {
		before := core.hits
		rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", headers)
		if rec.Code != http.StatusOK || core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: %d %q core %d->%d, want explicit relay", name, rec.Code, rec.Body.String(), before, core.hits)
		}
	}
	if got := tel.snapshot().dispatches["iac"][viaRelay][outcomeCoreOK]; got != 4 {
		t.Errorf("viaRelay core_ok count = %d, want 4", got)
	}
	if got := counter.Calls(); got != 4 {
		t.Errorf("core calls after 4 foreign relays = %d, want 4", got)
	}

	for name, headers := range map[string]map[string]string{
		"junk cookie":     {"Cookie": "tracking=abc"},
		"credential-less": {},
	} {
		before := core.hits
		rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", headers)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("%s: %d core %d->%d, want local 401 with zero core contact", name, rec.Code, before, core.hits)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 (gate judges before any terminal)", library.callCount())
	}

	// Empty configured API key fails closed with local 401.
	emptyKeyLib := &countingLibrary{body: `{"local":true}`}
	emptyKeySrv := NewServer("http://core.invalid", "").
		WithFindingsFlags(FindingsFlags{AWSRuntimeDrift: true}).
		WithFindingsLibrary(emptyKeyLib).WithFindingsDBReady(true)
	emptyKeyCounter := InstallCoreCallCounter(emptyKeySrv)
	rec := serveAWSRuntimeDrift(emptyKeySrv.Handler(DefaultV0Sunset), awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusUnauthorized || emptyKeyLib.callCount() != 0 {
		t.Errorf("empty configured key = %d (lib %d), want local 401 and 0 library calls", rec.Code, emptyKeyLib.callCount())
	}
	emptyKeyCounter.AssertZero(t, "aws runtime drift empty configured key")
}

// TestAWSRuntimeDriftFailClosedAndGraphIndependence pins fail-closed
// local 503s and graph independence:
//   - s.core == nil -> local 503 "core origin is not configured" (no Retry-After)
//   - library == nil -> local 503 "findings compute is not configured"
//   - !findingsDBReady (canonical + trailing-slash twin) -> local 503, 0 core/library calls
//   - !findingsGraphReady with findingsDBReady==true -> serves 200 locally!
func TestAWSRuntimeDriftFailClosedAndGraphIndependence(t *testing.T) {
	t.Parallel()

	// Unconfigured core origin -> local 503 before touching library.
	noCoreLib := &countingLibrary{body: `{"local":true}`}
	noCoreSrv := NewServer("", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{AWSRuntimeDrift: true}).
		WithFindingsLibrary(noCoreLib).WithFindingsDBReady(true).WithFindingsGraphReady(true)
	rec := serveAWSRuntimeDrift(noCoreSrv.Handler(DefaultV0Sunset), awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no core = %d %q Retry-After=%q, want local unconfigured-origin 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if noCoreLib.callCount() != 0 {
		t.Errorf("no core: library calls = %d, want 0", noCoreLib.callCount())
	}

	// Nil library -> local 503, 0 core calls.
	_, nilLibHandler, nilLibCore, nilLibCounter := awsRuntimeDriftServer(t, nil, true, true)
	rec = serveAWSRuntimeDrift(nilLibHandler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil library = %d %q, want local not-configured 503", rec.Code, rec.Body.String())
	}
	if nilLibCore.hits != 0 {
		t.Errorf("nil library core hits = %d, want 0", nilLibCore.hits)
	}
	nilLibCounter.AssertZero(t, "aws runtime drift nil library")

	// !findingsDBReady on both canonical path and trailing-slash twin -> local 503.
	for _, target := range []string{awsRuntimeDriftFindingsPath, awsRuntimeDriftFindingsPath + "/"} {
		lib := &countingLibrary{body: `{"local":true}`}
		_, h, core, counter := awsRuntimeDriftServer(t, lib, false, true)
		r := serveAWSRuntimeDrift(h, target, awsRuntimeDriftDefaultBody, "", nil)
		if r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "findings compute is not configured") || r.Header().Get("Retry-After") != "" {
			t.Errorf("db not ready %s = %d %q, want local not-configured 503", target, r.Code, r.Body.String())
		}
		if core.hits != 0 || lib.callCount() != 0 {
			t.Errorf("db not ready %s: core=%d lib=%d, want 0, 0", target, core.hits, lib.callCount())
		}
		counter.AssertZero(t, "aws runtime drift db not ready "+target)
	}

	// !findingsGraphReady MUST NOT 503 #369 (PG-only route).
	realMux := awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed())
	_, graphOffHandler, graphOffCore, graphOffCounter := awsRuntimeDriftServer(t, realMux, true, false)
	rec = serveAWSRuntimeDrift(graphOffHandler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "drift-bucket-a") {
		t.Fatalf("!findingsGraphReady = %d %q, want local 200 (PG-only route must never depend on graph)", rec.Code, rec.Body.String())
	}
	if graphOffCore.hits != 0 {
		t.Errorf("!findingsGraphReady core hits = %d, want 0", graphOffCore.hits)
	}
	graphOffCounter.AssertZero(t, "aws runtime drift graph unready")
}

// TestAWSRuntimeDriftOnUsesNoDefaultClient pins the runtime zero-core
// claim on the real library serve with the DefaultTransport tripwire.
// Not parallel: it swaps http.DefaultTransport.
func TestAWSRuntimeDriftOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed())
	_, handler, core, counter := awsRuntimeDriftServer(t, library, true, false)
	rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("real library serve = %d %q, want local 200", rec.Code, rec.Body.String())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "aws runtime drift real-library serve")
}
