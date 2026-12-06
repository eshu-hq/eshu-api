// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-SUPPRESS lane matrix (eshu-hq/eshu-api#443, epic
// #69 P6): the dedicated suppression flag, the OFF write-through
// rollback, the ON local lane over the writer library with the
// auth judgment left whole to the library, the write-ready gate,
// the only-this-route guard, and the zero-core census claim.
// Differential byte parity lives in
// api/supplychain_suppression_parity_test.go; live writer-role
// proof in cmd/eshu-api/supplychain_suppressions_live_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// suppressionTargets are the two route spellings the seam carries.
var suppressionTargets = []string{
	"/api/v0/supply-chain/impact/suppressions",
	"/api/v0/supply-chain/impact/suppressions/",
}

const suppressionBody = `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-2026-0001"}}`

// recordingSuppressionLibrary is the fake writer library mux: it
// counts calls, records the last request's method, path,
// Authorization header, and body, and answers a fixed status and
// body verbatim.
type recordingSuppressionLibrary struct {
	calls  atomic.Int64
	status int
	body   string

	lastMethod string
	lastPath   string
	lastAuth   string
	lastBody   string
}

func (l *recordingSuppressionLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.calls.Add(1)
	l.lastMethod = r.Method
	l.lastPath = r.URL.Path
	l.lastAuth = r.Header.Get("Authorization")
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		l.lastBody = string(raw)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if l.status != 0 {
		w.WriteHeader(l.status)
	}
	_, _ = io.WriteString(w, l.body)
}

func (l *recordingSuppressionLibrary) callCount() int64 { return l.calls.Load() }

// suppressionServer builds a server with the suppression lane ON
// over library and the write gate set to writeReady, a live stub
// core, and a counting transport, returning the production
// handler. The read flag stays OFF: the two flags are independent.
// A nil library leaves the lane unconfigured.
func suppressionServer(t *testing.T, library http.Handler, writeReady bool, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusCreated, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithSupplyChainSuppressionCompute(true).WithSupplyChainSuppressionWriteReady(writeReady)
	if library != nil {
		srv.WithSupplyChainSuppressionLibrary(library)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// serveSuppression sends one shared-key suppression POST with body.
func serveSuppression(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(suppressionBody))
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestSupplyChainSuppressionFlagParses pins the dedicated flag: its
// name, the sibling "1"/"true" forms, and its independence from the
// read flag's variable (setting the read flag alone never arms the
// mutation, and vice versa).
func TestSupplyChainSuppressionFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if SupplyChainSuppressionComputeEnvVar != "ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE" {
		t.Fatalf("flag name = %q", SupplyChainSuppressionComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := SupplyChainSuppressionComputeEnabled(func(key string) string {
			if key == SupplyChainSuppressionComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	readOnly := func(key string) string {
		if key == SupplyChainComputeEnvVar {
			return "true"
		}
		return ""
	}
	if SupplyChainSuppressionComputeEnabled(readOnly) {
		t.Error("the read flag alone must never arm the suppression mutation")
	}
	writeOnly := func(key string) string {
		if key == SupplyChainSuppressionComputeEnvVar {
			return "true"
		}
		return ""
	}
	if SupplyChainComputeEnabled(writeOnly) {
		t.Error("the suppression flag alone must never arm the read lane")
	}
	t.Setenv(SupplyChainSuppressionComputeEnvVar, "")
	if SupplyChainSuppressionComputeEnabled(nil) {
		t.Error("nil getenv with the variable blanked must read off")
	}
}

// TestSupplyChainSuppressionOffRollbackWriteThrough pins OFF: the
// suppressionWriteThrough path relays core bytes byte-for-byte on
// both spellings even with a write-ready library wired, and
// flipping off after ON restores the same bytes.
func TestSupplyChainSuppressionOffRollbackWriteThrough(t *testing.T) {
	t.Parallel()

	library := &recordingSuppressionLibrary{status: http.StatusCreated, body: `{"local":true}`}
	srv, handler, core, counter := suppressionServer(t, library, true, nil)
	srv.WithSupplyChainSuppressionCompute(false)
	for _, target := range suppressionTargets {
		before := core.hits
		rec := serveSuppression(handler, target, "")
		if rec.Code != http.StatusCreated || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 201", target, rec.Code, rec.Body.String(), core.hits-before)
		}
		if core.lastBody != suppressionBody {
			t.Errorf("OFF %s: upstream body = %q, want the caller bytes", target, core.lastBody)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(suppressionTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(suppressionTargets))
	}
	srv.WithSupplyChainSuppressionCompute(true)
	for _, target := range suppressionTargets {
		before := core.hits
		if rec := serveSuppression(handler, target, ""); rec.Code != http.StatusCreated || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 201 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithSupplyChainSuppressionCompute(false)
	for _, target := range suppressionTargets {
		before := core.hits
		if rec := serveSuppression(handler, target, ""); rec.Code != http.StatusCreated || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestSupplyChainSuppressionOnRoutingCredentialIntactNoPreforge pins
// the ON lane: both spellings plus the v1 alias reach the writer
// library with method, path, body, and the original Authorization
// header intact; zero core contact; the dispatch outcome files
// from the written status; and dest files NO authorizer judgment
// of its own — the AllScopes/browser-session judgment is the
// library's whole (a dest pre-forge would file an allow here).
func TestSupplyChainSuppressionOnRoutingCredentialIntactNoPreforge(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &recordingSuppressionLibrary{status: http.StatusCreated, body: `{"local":true}`}
	_, handler, core, counter := suppressionServer(t, library, true, tel)
	targets := []string{
		"/api/v0/supply-chain/impact/suppressions",
		"/api/v0/supply-chain/impact/suppressions/",
		"/api/v1/supply-chain/impact/suppressions",
		"/api/v0/supply-chain/impact/suppressions?dry_run=1",
	}
	for _, target := range targets {
		rec := serveSuppression(handler, target, "")
		if rec.Code != http.StatusCreated || rec.Body.String() != library.body {
			t.Errorf("%s: %d %q, want the local 201 %q", target, rec.Code, rec.Body.String(), library.body)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain suppression ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	if library.lastMethod != http.MethodPost || library.lastPath != "/api/v0/supply-chain/impact/suppressions" {
		t.Errorf("library saw %s %s, want the canonical POST route", library.lastMethod, library.lastPath)
	}
	if library.lastAuth != "Bearer "+skeletonTestKey {
		t.Errorf("library Authorization = %q, want the caller's credential intact", library.lastAuth)
	}
	if library.lastBody != suppressionBody {
		t.Errorf("library body = %q, want the caller bytes", library.lastBody)
	}
	snap := tel.snapshot()
	if snap.dispatches["suppression"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["suppression"], len(targets))
	}
	if got := snap.authorizer["suppression"]["allow"] + snap.authorizer["suppression"]["deny"]; got != 0 {
		t.Errorf("authorizer[suppression] judgments = %d, want 0 (no dest pre-forge on the local lane)", got)
	}
}

// TestSupplyChainSuppressionOnLibraryAnswersFiledVerbatim pins that
// library answers cross unmodified and file from the written
// status: a library 403 (the core handler's own AllScopes denial)
// and the fixed-body 500 both relay byte-for-byte and file
// local_ok, exactly as the read lane files library answers.
func TestSupplyChainSuppressionOnLibraryAnswersFiledVerbatim(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		status      int
		body        string
		wantOutcome string
	}{
		{"unchanged 200", http.StatusOK, `{"suppression_id":"s1","status":"unchanged"}`, outcomeLocalOK},
		{"library 403", http.StatusForbidden, `{"error":"Forbidden","detail":"all-scopes operator authorization is required"}`, outcomeLocalOK},
		{"library 400", http.StatusBadRequest, `{"error":"Bad Request","detail":"unknown field"}`, outcomeLocalOK},
		{"library fixed 500", http.StatusInternalServerError, `{"error":"Internal Server Error","detail":"persist vulnerability suppression"}`, outcomeLocalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tel := NewTelemetry(nil)
			library := &recordingSuppressionLibrary{status: tc.status, body: tc.body}
			_, handler, core, counter := suppressionServer(t, library, true, tel)
			rec := serveSuppression(handler, suppressionTargets[0], "")
			if rec.Code != tc.status || rec.Body.String() != tc.body {
				t.Errorf("status = %d body %q, want the library's %d %q verbatim", rec.Code, rec.Body.String(), tc.status, tc.body)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "suppression library answer "+tc.name)
			if got := tel.snapshot().dispatches["suppression"][viaNative][tc.wantOutcome]; got != 1 {
				t.Errorf("%s = %d, want 1 (filed from the written status)", tc.wantOutcome, got)
			}
		})
	}
}

// TestSupplyChainSuppressionOnNotWriteReadyAnswersLocal503 pins the
// write-ready gate: ON without a probed writer pool (library
// attached but not write-ready, or no library at all) answers the
// local permanent 503 before the library is touched — never the
// library's nil-store 500 and never a forward.
func TestSupplyChainSuppressionOnNotWriteReadyAnswersLocal503(t *testing.T) {
	t.Parallel()

	library := &recordingSuppressionLibrary{status: http.StatusCreated, body: `{"local":true}`}
	_, handler, core, counter := suppressionServer(t, library, false, nil)
	for _, target := range suppressionTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveSuppression(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
			if !strings.Contains(rec.Body.String(), "supply-chain compute is not configured") {
				t.Errorf("%s Accept %q: body = %q, want the unconfigured message", target, accept, rec.Body.String())
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 (never handed a request before write-ready)", library.callCount())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "suppression ON not write-ready")

	_, handlerNil, coreNil, _ := suppressionServer(t, nil, true, nil)
	if rec := serveSuppression(handlerNil, suppressionTargets[0], ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no library: status = %d %q, want the local 503", rec.Code, rec.Body.String())
	}
	if coreNil.hits != 0 {
		t.Errorf("no library: core hits = %d, want 0", coreNil.hits)
	}
}

// TestSupplyChainSuppressionOnGateMatrix pins the untouched dest
// gate: credential-less and wrong-key callers keep the dest 401
// before any terminal runs, on both spellings.
func TestSupplyChainSuppressionOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &recordingSuppressionLibrary{status: http.StatusCreated, body: `{"local":true}`}
	_, handler, core, _ := suppressionServer(t, library, true, nil)
	for _, target := range suppressionTargets {
		for name, header := range map[string]map[string]string{
			"credential-less": {},
			"wrong key":       {"Authorization": "Bearer [REDACTED]"},
		} {
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(suppressionBody))
			for k, v := range header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			before := core.hits
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || core.hits != before {
				t.Errorf("%s %s: %d with core hits +%d, want the dest 401", target, name, rec.Code, core.hits-before)
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestSupplyChainSuppressionOnlyThisRouteGuard pins the seam half
// of the arbiter ruling: the writer mux is handed ONLY the
// suppression route and its trailing-slash twin. With the read
// flag OFF (its default in this server), every other probed route
// — read-lane routes, other POSTs, a GET on the suppression path,
// subtree and near-miss spellings — keeps its pre-lane terminal
// and never invokes the writer library.
func TestSupplyChainSuppressionOnlyThisRouteGuard(t *testing.T) {
	t.Parallel()

	library := &recordingSuppressionLibrary{status: http.StatusCreated, body: `{"local":true}`}
	_, handler, _, _ := suppressionServer(t, library, true, nil)
	probes := []struct {
		method string
		target string
	}{
		{http.MethodGet, "/api/v0/supply-chain/impact/suppressions"},
		{http.MethodPost, "/api/v0/supply-chain/impact/suppression"},
		{http.MethodGet, "/api/v0/supply-chain/advisories?limit=10"},
		{http.MethodGet, "/api/v0/supply-chain/impact/findings?limit=10"},
		{http.MethodGet, "/api/v0/supply-chain/vulnerability-scanner/contract"},
		{http.MethodGet, "/api/v0/supply-chain/security-alerts/reconciliations/count"},
		{http.MethodPost, "/api/v0/admin/retirement"},
		{http.MethodGet, "/api/v0/repositories?limit=1"},
	}
	for _, probe := range probes {
		req := authedRequest(probe.method, probe.target)
		if probe.method == http.MethodPost {
			req.Body = io.NopCloser(strings.NewReader(suppressionBody))
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Body.String() == library.body {
			t.Errorf("%s %s was served by the writer library, want its pre-lane terminal", probe.method, probe.target)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("writer library calls = %d, want 0 across every non-suppression probe", library.callCount())
	}
	// The trailing-slash twin registers a subtree pattern (the
	// route-table golden pins it), so a subtree spelling resolves
	// through the twin exactly as it did to the write-through: the
	// library decides (core 404s it; the parity suite pins the
	// bytes). That is the twin's own pattern space, not another
	// route resolving to the writer mux.
	rec := serveSuppression(handler, "/api/v0/supply-chain/impact/suppressions/extra", "")
	if library.callCount() != 1 || library.lastPath != "/api/v0/supply-chain/impact/suppressions/extra" {
		t.Errorf("subtree spelling: library calls = %d lastPath %q, want the twin to hand it to the library as spelled", library.callCount(), library.lastPath)
	}
	_ = rec
}

// TestSupplyChainSuppressionBudgetExpiryAnswersRetryable pins the
// read lane's expiry convention on the write lane: a library that
// returns without writing after the request budget expires gets
// the retryable 503 with Retry-After, filed local_retryable_503.
func TestSupplyChainSuppressionBudgetExpiryAnswersRetryable(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv, handler, core, counter := suppressionServer(t, silentSupplyChainLibrary{}, true, tel)
	srv.supplyChainBudget = supplyChainTestBudget
	rec := serveSuppression(handler, suppressionTargets[0], "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d %q, want the retryable expiry 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != supplyChainBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, supplyChainBudgetRetryAfter)
	}
	if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
		t.Errorf("body = %q, want the fixed expiry message", rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "suppression budget expiry")
	if got := tel.snapshot().dispatches["suppression"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("local_retryable_503 = %d, want 1", got)
	}
}

// TestSupplyChainSuppressionOnUnconfiguredOriginFailsClosed pins
// the read lane's first leg on the write lane: with no core
// origin configured the local branch answers the permanent 503
// backend_unavailable before the library, exactly as the OFF
// write-through does.
func TestSupplyChainSuppressionOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	library := &recordingSuppressionLibrary{status: http.StatusCreated, body: `{"local":true}`}
	srv := NewServer("", skeletonTestKey).WithSupplyChainSuppressionCompute(true).WithSupplyChainSuppressionLibrary(library).WithSupplyChainSuppressionWriteReady(true)
	rec := serveSuppression(srv.Handler(DefaultV0Sunset), suppressionTargets[0], "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "backend_unavailable") {
		t.Errorf("status = %d %q, want the permanent 503 backend_unavailable", rec.Code, rec.Body.String())
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestSupplyChainSuppressionOnUsesNoDefaultClient pins the full
// zero-core claim on the real library serve: with the stub
// DefaultTransport installed, the flag-ON upsert answers from the
// writer library (its fixed store-error body over the dead writer
// DB) with zero default-client calls, zero core hits, and a clean
// CoreCallCounter.
//
// Not parallel on purpose: it swaps the process-wide
// http.DefaultTransport, and Go runs every sequential test to
// completion before any parallel test resumes.
func TestSupplyChainSuppressionOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := suppressionStoreMux(t)
	_, handler, core, counter := suppressionServer(t, library, true, nil)

	rec := serveSuppression(handler, suppressionTargets[0], "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "persist vulnerability suppression") {
		t.Fatalf("serve = %d %q, want the library fixed-body 500 over the dead writer", rec.Code, rec.Body.String())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0 (library-side dial would pass CoreCallCounter)", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain suppression real-library serve")
}

// TestZeroCore_SupplyChainSuppressionClaim is the static half of
// the L-SUPPRESS zero-core claim (#443). Census scope, stated
// like the sibling lanes: the claim covers the flag-ON
// configuration only (the shared-key class on the local lane);
// flag OFF keeps the documented core write-through, which is the
// rollback, not part of this claim.
func TestZeroCore_SupplyChainSuppressionClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/supply-chain/impact/suppressions", Handler: "Server.serveSupplyChainSuppressionLocal", Credential: "shared-key"},
	})
}
