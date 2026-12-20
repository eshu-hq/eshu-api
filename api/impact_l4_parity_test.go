// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L4 graph-only differential parity (epic #69, census
// docs/decisions/impact-census.md L4): each flipped route's
// flag-ON answer must be byte-identical to the pinned coreserve
// library mux standalone and to the flag-OFF answer relayed
// from a core origin running that same mux, over the census
// valid bodies, handler-invalid bodies, both Accept shapes,
// the trailing-slash spelling, and the v1 alias. Scoped-class
// denial shapes are proven by ON-relay vs OFF-relay equality:
// the gate relays foreign classes core-side in both states, so
// the scoped verdict (empty-grant 200, ungranted 404, or #421's
// unsupported-scoped answer) is core's byte for byte. No scoped
// support is claimed for #421 (census: scoped NOT supported
// core-side); its scoped leg asserts relay equality only.
// Data parity over real graph rows is L8 live proof.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// l4ParityInput is one differential row.
type l4ParityInput struct {
	name   string
	target string
	body   string
	accept string
}

// l4RouteCase is one flipped route's differential matrix.
type l4RouteCase struct {
	route  string
	path   string
	v1Path string
	valid  string
	inputs []l4ParityInput
}

func l4Inputs(path, v1Path, valid string, rows []l4ParityInput) []l4ParityInput {
	out := []l4ParityInput{
		{"valid", path, valid, ""},
		{"valid envelope", path, valid, EnvelopeMIME},
	}
	out = append(out, rows...)
	out = append(out,
		l4ParityInput{"malformed json", path, `{"x":`, ""},
		l4ParityInput{"trailing json value", path, valid + ` {}`, ""},
		l4ParityInput{"empty body", path, ``, ""},
		l4ParityInput{"empty object", path, `{}`, ""},
		l4ParityInput{"trailing slash", path + "/", valid, ""},
		l4ParityInput{"v1 alias", v1Path, valid, ""},
		l4ParityInput{"v1 trailing slash", v1Path + "/", valid, ""},
	)
	return out
}

var l4EntityMapCase = l4RouteCase{
	route:  "entity-map",
	path:   impactEntityMapPath,
	v1Path: "/api/v1/impact/entity-map",
	valid:  `{"from":"payments","from_type":"repository"}`,
	inputs: l4Inputs(impactEntityMapPath, "/api/v1/impact/entity-map",
		`{"from":"payments","from_type":"repository"}`, []l4ParityInput{
			{"service anchor", impactEntityMapPath, `{"from":"payments","from_type":"service"}`, ""},
			{"depth two", impactEntityMapPath, `{"from":"payments","from_type":"repository","depth":2}`, ""},
			{"missing from", impactEntityMapPath, `{"from_type":"repository"}`, ""},
			{"unsupported from_type", impactEntityMapPath, `{"from":"payments","from_type":"banana"}`, ""},
		}),
}

var l4ContractsCase = l4RouteCase{
	route:  "contracts",
	path:   impactContractsPath,
	v1Path: "/api/v1/impact/contracts",
	valid:  `{"provider_repo_id":"repo_1"}`,
	inputs: l4Inputs(impactContractsPath, "/api/v1/impact/contracts",
		`{"provider_repo_id":"repo_1"}`, []l4ParityInput{
			{"repo_id alias", impactContractsPath, `{"repo_id":"repo_1"}`, ""},
			{"consumer side", impactContractsPath, `{"consumer_repo_id":"repo_2"}`, ""},
			// Non-http families: deferred empty 200, no graph call.
			{"topic deferred", impactContractsPath, `{"family":"topic","topic":"orders"}`, ""},
			{"grpc deferred", impactContractsPath, `{"family":"grpc","service_name":"payments"}`, ""},
			{"service_name alone (http invalid)", impactContractsPath, `{"service_name":"payments"}`, ""},
			{"unsupported family", impactContractsPath, `{"family":"banana","provider_repo_id":"repo_1"}`, ""},
		}),
}

// runL4DualDifferential runs both byte-parity legs for one
// route case and asserts zero core contact on the local leg.
func runL4DualDifferential(t *testing.T, tc l4RouteCase) {
	t.Helper()

	library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	srv, handler, core := impactBlastServer(t, library)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range tc.inputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		got := serveBlastIdentical(handler, in.target, in.body, in.accept)
		assertScannerParity(t, tc.route+"/"+in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
	}

	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, in := range tc.inputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		fwd.WithImpactCompute(false)
		off := serveBlastIdentical(fwdHandler, in.target, in.body, in.accept)
		if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s/off/%s: status = %d %q, want local 503 unconfigured", tc.route, in.name, off.Code, off.Body.String())
		}
		fwd.WithImpactCompute(true)
		got := serveBlastIdentical(fwdHandler, in.target, in.body, in.accept)
		assertScannerParity(t, tc.route+"/re-enabled/"+in.name, got, want)
	}
}

// runL4ScopedRelayEquality pins the denial leg: a scoped-class
// caller relays in both flag states, so ON and OFF answers are
// core's bytes identically (empty-grant / 404 / unsupported
// shapes included, judged core-side).
func runL4ScopedRelayEquality(t *testing.T, tc l4RouteCase) {
	t.Helper()

	library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)
	srv := NewServer(skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	serveScoped := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.valid))
		req.Header.Set("Authorization", "Bearer [REDACTED]")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(correlationHeader, "parity-correlation")
		req.Body = io.NopCloser(strings.NewReader(tc.valid))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	srv.WithImpactCompute(false)
	want := serveScoped()
	srv.WithImpactCompute(true)
	got := serveScoped()
	assertScannerParity(t, tc.route+"/scoped-relay", got, want)
}

func TestImpactL4EntityMapParity(t *testing.T) {
	t.Parallel()
	runL4DualDifferential(t, l4EntityMapCase)
	rec := serveL4Valid(t, l4EntityMapCase)
	if rec.Code != http.StatusOK {
		t.Errorf("valid entity-map = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
}

func TestImpactL4ContractsParity(t *testing.T) {
	t.Parallel()
	runL4DualDifferential(t, l4ContractsCase)
	rec := serveL4Valid(t, l4ContractsCase)
	if rec.Code != http.StatusOK {
		t.Errorf("valid contracts = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	// The deferred non-http family answers its empty 200 locally.
	_, handler, core := impactBlastServer(t,
		impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{})))
	rec = serveBlastIdentical(handler, impactContractsPath, `{"family":"topic","topic":"orders"}`, "")
	if rec.Code != http.StatusOK {
		t.Errorf("topic deferred = %d %q, want the deferred empty 200", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("topic deferred core hits = %d, want 0", core.hits)
	}
}

func TestImpactL4ForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	// #421: relay equality only — scoped support is NOT claimed.
	runL4ScopedRelayEquality(t, l4EntityMapCase)
	runL4ScopedRelayEquality(t, l4ContractsCase)
}

// serveL4Valid serves one valid shared-key POST on a fresh
// flag-ON graph-ready dest server over the empty fake graph.
func serveL4Valid(t *testing.T, tc l4RouteCase) *httptest.ResponseRecorder {
	t.Helper()
	_, handler, _ := impactBlastServer(t,
		impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{})))
	return serveBlastIdentical(handler, tc.path, tc.valid, "")
}

// TestZeroCore_ImpactL4EntityMapContractsClaim is the static
// zero-core half for the first L4 pair.
func TestZeroCore_ImpactL4EntityMapContractsClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/entity-map", Handler: "Server.serveImpactEntityMapLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/impact/contracts", Handler: "Server.serveImpactContractsLocal", Credential: "shared-key"},
	})
}
