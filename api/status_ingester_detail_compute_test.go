// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #290 ingester-detail lane matrix (eshu-hq/eshu-api#290,
// epic #69): the flag matrix on both spellings, the needsStore=true
// split (ON with no reader pool answers the dest local 503, never
// the library's ingester 500 and never a relay, while the static
// ingesters list keeps serving locally), the untouched D6 gate
// matrix, and the zero-core census claims. Differential byte
// parity against the pinned coreserve library mux lives in
// api/status_ingester_detail_parity_test.go; live reader-role
// parity in cmd/eshu-api/status_ingester_detail_live_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ingesterDetailTargets are the #290 route spellings (known
// ingester) the matrix drives.
var ingesterDetailTargets = []string{
	"/api/v0/status/ingesters/repository",
	"/api/v0/ingesters/repository",
}

// TestStatusIngesterDetailOffRollbackRelaysByteForByte pins the
// OFF lane per spelling and the OFF rollback after ON.
func TestStatusIngesterDetailOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := statusServer(t, library, true, nil)
	srv.WithStatusCompute(false)
	for _, target := range ingesterDetailTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(ingesterDetailTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(ingesterDetailTargets))
	}
	srv.WithStatusCompute(true)
	for _, target := range ingesterDetailTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithStatusCompute(false)
	for _, target := range ingesterDetailTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestStatusIngesterDetailOnRoutingAndZeroCore pins ON routing on
// every spelling the wave gate carries (including an unknown
// ingester, which the library judges locally), with zero core
// contact and the native-lane telemetry rows.
func TestStatusIngesterDetailOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusServer(t, library, true, tel)
	targets := []string{
		"/api/v0/status/ingesters/repository",
		"/api/v1/status/ingesters/repository",
		"/api/v0/status/ingesters/repository/",
		"/api/v0/status/ingesters/repository?ignored=1",
		"/api/v0/status/ingesters/nope",
		"/api/v0/ingesters/repository",
		"/api/v1/ingesters/repository",
		"/api/v0/ingesters/repository/",
		"/api/v0/ingesters/nope",
	}
	for _, target := range targets {
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != library.body {
			t.Errorf("%s: %d %q, want the local 200 %q", target, rec.Code, rec.Body.String(), library.body)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "status ingester detail ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["status"], len(targets))
	}
}

// TestStatusIngesterDetailOnNoStoreAnswersLocal503 pins the store
// gate: ON with no reader pool answers the dest local 503 on every
// spelling in both Accept shapes — never 500, never a relay, zero
// library contact — while the static list keeps serving locally.
func TestStatusIngesterDetailOnNoStoreAnswersLocal503(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusServer(t, library, false, nil)
	for _, target := range ingesterDetailTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503, never 500", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
			if !strings.Contains(rec.Body.String(), "status compute is not configured") {
				t.Errorf("%s Accept %q: body = %q, want the unconfigured message", target, accept, rec.Body.String())
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 (the seam answers before the library)", library.callCount())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "status ingester detail ON no store")
	rec := serveScanner(handler, "/api/v0/status/ingesters", "")
	if rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != 0 {
		t.Errorf("ingesters list with no store = %d %q (core hits %d), want the local 200", rec.Code, rec.Body.String(), core.hits)
	}
}

// TestStatusIngesterDetailOnUnconfiguredLibrary503 pins the ON
// lane with no library mux attached: the permanent local 503.
func TestStatusIngesterDetailOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := statusServer(t, nil, true, nil)
	for _, target := range ingesterDetailTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
			if !strings.Contains(rec.Body.String(), "status compute is not configured") {
				t.Errorf("%s Accept %q: body = %q, want the unconfigured message", target, accept, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "status ingester detail ON unconfigured")
}

// TestStatusIngesterDetailOnGateMatrix pins the untouched D6 gate:
// foreign classes relay explicitly (one core hit each),
// credential-less and junk-cookie callers get the dest 401 with
// zero core hits, and neither reaches the library.
func TestStatusIngesterDetailOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := statusServer(t, library, true, nil)
	for _, target := range ingesterDetailTargets {
		for _, header := range []map[string]string{
			{"Authorization": "Bearer [REDACTED]"},
			{"Cookie": "eshu_session=sess_123"},
		} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			for k, v := range header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			before := core.hits
			handler.ServeHTTP(rec, req)
			if core.hits != before+1 || rec.Body.String() != core.body {
				t.Errorf("%s %v: core hits +%d body %q, want an explicit relay (hits==1)", target, header, core.hits-before, rec.Body.String())
			}
		}
		for _, cookie := range []string{"", "theme=dark"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			before := core.hits
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || core.hits != before {
				t.Errorf("%s cookie %q: %d with core hits +%d, want the dest 401 (hits==0)", target, cookie, rec.Code, core.hits-before)
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestStatusIngesterDetailOnDenyBranchShapePinned pins the
// unreachable deny branch: the D6 family 403 with zero library
// contact.
func TestStatusIngesterDetailOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true).WithStatusStoreReady(true).WithStatusLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/status/ingesters/repository")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveStatusIngesterDetailLocalAs(rec, req, false)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != http.StatusForbidden || !strings.Contains(string(body), d6FamilyDenyMessage) {
			t.Errorf("Accept %q: %d %q, want the family 403", accept, rec.Code, body)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	snap := tel.snapshot()
	if snap.authorizer["status"][decisionDeny] != 2 || snap.dispatches["status"][viaNative][outcomeDenied] != 2 {
		t.Errorf("deny telemetry = %v / %v", snap.authorizer, snap.dispatches)
	}
}

// TestStatusIngesterDetailOnUnconfiguredOriginFailsClosed pins
// the local 503 when no core origin is configured, with zero
// library contact.
func TestStatusIngesterDetailOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("", skeletonTestKey).WithStatusCompute(true).WithStatusStoreReady(true).WithStatusLibrary(library)
	for _, target := range ingesterDetailTargets {
		rec := serveScanner(srv.Handler(DefaultV0Sunset), target, "")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: status = %d Retry-After %q, want the permanent 503", target, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestStatusIngesterDetailOnRealLibraryNoStoreNever500s proves
// the store gate against the real pinned library: a DB-nil mux
// answers this route with its own ingester 500, so with the store
// not ready the seam must answer its local 503 first.
func TestStatusIngesterDetailOnRealLibraryNoStoreNever500s(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	_, handler, core, counter := statusServer(t, library, false, nil)
	for _, target := range ingesterDetailTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s Accept %q: status = %d %q, want the dest local 503, never the library 500", target, accept, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "read failed") {
				t.Errorf("%s Accept %q: body %q is the library's read-failed shape", target, accept, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "status ingester detail real library no store")
}

// TestZeroCore_StatusIngesterDetailClaim is the static half of
// the #290 zero-core claim: both spellings, shared-key class.
func TestZeroCore_StatusIngesterDetailClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/status/ingesters/{ingester}", Handler: "Server.serveStatusIngesterDetailLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/ingesters/{ingester}", Handler: "Server.serveStatusIngesterDetailLocal", Credential: "shared-key"},
	})
}
