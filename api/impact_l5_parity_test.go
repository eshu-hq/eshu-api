// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L5 change-surface quartet differential parity (epic
// #69, census docs/decisions/impact-census.md L5 + Grouping):
// each flipped route's flag-ON answer must be byte-identical
// to the pinned coreserve library mux standalone and to the
// flag-OFF answer relayed from a core origin running that same
// mux, over the census valid bodies — including the
// spec-canonical PG bodies ({repo_id,topic},
// {repo_id,changed_paths}, {repo_id,changes}) the census
// REQUIRED re-probe names — handler-invalid bodies, both
// Accept shapes, the trailing-slash spelling, and the v1
// alias. The muxes run over an empty fake graph and a dead DB,
// so PG-legged bodies exercise the handlers' content failure
// shapes (the library's 503 mapping) byte for byte, and
// graph-target bodies exercise the resolver/traversal legs.
// Shaped content-row parity is not available hermetically
// beyond the dead DB and stays L8 live proof. Scoped-class
// denial shapes are proven by ON-relay vs OFF-relay equality.

import (
	"net/http"
	"strings"
	"testing"
)

// impactQuartetServer builds a dest server with the impact lane
// ON, graph-ready and db-ready over library.
func impactQuartetServer(t *testing.T, library http.Handler) (*Server, http.Handler, *stubCore) {
	t.Helper()
	srv, handler, core := impactBlastServer(t, library)
	srv.WithImpactDBReady(true)
	return srv, handler, core
}

// runQuartetDualDifferential runs both byte-parity legs for one
// quartet route case and asserts zero core contact on the local
// leg. needsDB routes wire dbReady on the dest server.
func runQuartetDualDifferential(t *testing.T, tc l4RouteCase, needsDB bool) {
	t.Helper()

	library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	srv, handler, core := impactBlastServer(t, library)
	if needsDB {
		srv.WithImpactDBReady(true)
	}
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

	// The OFF leg must prove it forwarded, not just match bytes:
	// the core origin is a second library instance behind a
	// counting wrapper, so a stuck-ON switch (both legs served
	// locally by the same mux shape) cannot pass — the OFF leg
	// increments the core count, the ON leg must not.
	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true)
	if needsDB {
		fwd.WithImpactDBReady(true)
	}
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, in := range tc.inputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		fwd.WithImpactCompute(false)
		off := serveBlastIdentical(fwdHandler, in.target, in.body, in.accept)
		if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s/%s: OFF status = %d %q, want local 503 unconfigured", tc.route, in.name, off.Code, off.Body.String())
		}
		fwd.WithImpactCompute(true)
		got := serveBlastIdentical(fwdHandler, in.target, in.body, in.accept)
		if hits := coreHits.callCount(); hits != 0 {
			t.Errorf("%s/%s: core-origin hits = %d, want 0", tc.route, in.name, hits)
		}
		assertScannerParity(t, tc.route+"/re-enabled/"+in.name, got, want)
	}
}

var l5ChangeSurfaceCase = l4RouteCase{
	route:  "change-surface",
	path:   impactChangeSurfacePath,
	v1Path: "/api/v1/impact/change-surface",
	valid:  `{"target":"payments","kind":"repository"}`,
	inputs: l4Inputs(impactChangeSurfacePath, "/api/v1/impact/change-surface",
		`{"target":"payments","kind":"repository"}`, []l4ParityInput{
			{"service kind", impactChangeSurfacePath, `{"target":"payments","kind":"service"}`, ""},
			{"depth limited", impactChangeSurfacePath, `{"target":"payments","kind":"repository","max_depth":2}`, ""},
			{"missing target", impactChangeSurfacePath, `{"kind":"repository"}`, ""},
			{"missing kind", impactChangeSurfacePath, `{"target":"payments"}`, ""},
			{"unsupported kind", impactChangeSurfacePath, `{"target":"payments","kind":"banana"}`, ""},
		}),
}

func TestImpactL5ChangeSurfaceParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l5ChangeSurfaceCase, false)
	rec := serveL4Valid(t, l5ChangeSurfaceCase)
	if rec.Code != http.StatusOK {
		t.Errorf("valid change-surface = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
}

func TestImpactL5ChangeSurfaceForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l5ChangeSurfaceCase)
}

const (
	l5InvestigateGraphTargetBody         = `{"target":"payments","target_type":"repository"}`
	l5PreChangeGraphTargetBody           = `{"target":"payments","target_type":"repository"}`
	l5DeveloperChangePlanGraphTargetBody = `{"target":"payments","target_type":"repository","developer_intent":"refactor auth"}`
)

var l5InvestigateCase = l4RouteCase{
	route:  "change-surface/investigate",
	path:   impactChangeSurfaceInvestigatePath,
	v1Path: "/api/v1/impact/change-surface/investigate",
	// The census spec-canonical PG body: the content leg runs
	// first, so over the dead DB this exercises the handler's
	// content failure shape differentially (REQUIRED re-probe).
	valid: `{"repo_id":"repo_1","topic":"auth refresh"}`,
	inputs: l4Inputs(impactChangeSurfaceInvestigatePath, "/api/v1/impact/change-surface/investigate",
		`{"repo_id":"repo_1","topic":"auth refresh"}`, []l4ParityInput{
			{"changed paths (PG)", impactChangeSurfaceInvestigatePath, `{"repo_id":"repo_1","changed_paths":["src/a.go"]}`, ""},
			{"topic corpus-wide (PG)", impactChangeSurfaceInvestigatePath, `{"topic":"auth refresh"}`, ""},
			{"graph target", impactChangeSurfaceInvestigatePath, l5InvestigateGraphTargetBody, ""},
			{"repo only (nothing to investigate)", impactChangeSurfaceInvestigatePath, `{"repo_id":"repo_1"}`, ""},
			{"changed paths without repo", impactChangeSurfaceInvestigatePath, `{"changed_paths":["src/a.go"]}`, ""},
		}),
}

func TestImpactL5InvestigateParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l5InvestigateCase, true)
	// The REQUIRED re-probe (census P1): the spec-canonical PG
	// bodies were never exercised by the pilot probe. Over the
	// dead DB the content leg fails first and the handler maps
	// it to its fixed 503 — locally, with zero core contact.
	_, handler, core := impactQuartetServer(t,
		impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{})))
	for _, body := range []string{
		`{"repo_id":"repo_1","topic":"auth refresh"}`,
		`{"repo_id":"repo_1","changed_paths":["src/a.go"]}`,
	} {
		rec := serveBlastIdentical(handler, impactChangeSurfaceInvestigatePath, body, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("PG body %s = %d %q, want the content-leg 503", body, rec.Code, rec.Body.String())
		}
	}
	if rec := serveBlastIdentical(handler, impactChangeSurfaceInvestigatePath, l5InvestigateGraphTargetBody, ""); rec.Code != http.StatusOK {
		t.Errorf("graph target = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

func TestImpactL5InvestigateForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l5InvestigateCase)
}

// TestZeroCore_ImpactL5InvestigateClaim is the static
// zero-core half for #417.
func TestZeroCore_ImpactL5InvestigateClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/change-surface/investigate", Handler: "Server.serveImpactChangeSurfaceInvestigateLocal", Credential: "shared-key"},
	})
}

var l5PreChangeCase = l4RouteCase{
	route:  "pre-change",
	path:   impactPreChangePath,
	v1Path: "/api/v1/impact/pre-change",
	// The census spec-canonical PG body (REQUIRED re-probe):
	// the pilot probe never exercised this route's PG legs.
	valid: `{"repo_id":"repo_1","changed_paths":["src/a.go"]}`,
	inputs: l4Inputs(impactPreChangePath, "/api/v1/impact/pre-change",
		`{"repo_id":"repo_1","changed_paths":["src/a.go"]}`, []l4ParityInput{
			{"changes form (PG)", impactPreChangePath, `{"repo_id":"repo_1","changes":[{"path":"src/a.go","status":"modified"}]}`, ""},
			{"refs with changed paths (PG)", impactPreChangePath, `{"repo_id":"repo_1","base_ref":"main","head_ref":"feature","changed_paths":["src/a.go"]}`, ""},
			{"topic form (PG)", impactPreChangePath, `{"repo_id":"repo_1","topic":"auth refresh"}`, ""},
			{"graph target", impactPreChangePath, l5PreChangeGraphTargetBody, ""},
			{"repo only (nothing to assess)", impactPreChangePath, `{"repo_id":"repo_1"}`, ""},
			{"changed paths without repo", impactPreChangePath, `{"changed_paths":["src/a.go"]}`, ""},
			{"unsafe changed path", impactPreChangePath, `{"repo_id":"repo_1","changed_paths":["../auth.go"]}`, ""},
		}),
}

func TestImpactL5PreChangeParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l5PreChangeCase, true)
	// The REQUIRED re-probe: over the dead DB the content leg
	// fails and the handler maps it to its fixed 503 locally.
	_, handler, core := impactQuartetServer(t,
		impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{})))
	for _, body := range []string{
		`{"repo_id":"repo_1","changed_paths":["src/a.go"]}`,
		`{"repo_id":"repo_1","changes":[{"path":"src/a.go","status":"modified"}]}`,
		`{"repo_id":"repo_1","topic":"auth refresh"}`,
	} {
		rec := serveBlastIdentical(handler, impactPreChangePath, body, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("PG body %s = %d %q, want the content-leg 503", body, rec.Code, rec.Body.String())
		}
	}
	if rec := serveBlastIdentical(handler, impactPreChangePath, l5PreChangeGraphTargetBody, ""); rec.Code != http.StatusOK {
		t.Errorf("graph target = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

func TestImpactL5PreChangeForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l5PreChangeCase)
}

// TestZeroCore_ImpactL5PreChangeClaim is the static zero-core
// half for #423.
func TestZeroCore_ImpactL5PreChangeClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/pre-change", Handler: "Server.serveImpactPreChangeLocal", Credential: "shared-key"},
	})
}

var l5DeveloperChangePlanCase = l4RouteCase{
	route:  "developer-change-plan",
	path:   impactDeveloperChangePlanPath,
	v1Path: "/api/v1/impact/developer-change-plan",
	// #420 is pure shaping over the #423 payload
	// (developer_intent never reaches a store), so its
	// spec-canonical PG bodies are the #423 bodies plus
	// developer_intent (census REQUIRED re-probe).
	valid: `{"repo_id":"repo_1","changed_paths":["src/a.go"],"developer_intent":"refactor auth"}`,
	inputs: l4Inputs(impactDeveloperChangePlanPath, "/api/v1/impact/developer-change-plan",
		`{"repo_id":"repo_1","changed_paths":["src/a.go"],"developer_intent":"refactor auth"}`, []l4ParityInput{
			{"changes form (PG)", impactDeveloperChangePlanPath, `{"repo_id":"repo_1","changes":[{"path":"src/a.go","status":"modified"}],"developer_intent":"refactor auth"}`, ""},
			{"topic form (PG)", impactDeveloperChangePlanPath, `{"repo_id":"repo_1","topic":"auth refresh","developer_intent":"refactor auth"}`, ""},
			{"no intent (PG)", impactDeveloperChangePlanPath, `{"repo_id":"repo_1","changed_paths":["src/a.go"]}`, ""},
			{"graph target", impactDeveloperChangePlanPath, l5DeveloperChangePlanGraphTargetBody, ""},
			{"intent only (nothing to assess)", impactDeveloperChangePlanPath, `{"developer_intent":"refactor auth"}`, ""},
		}),
}

func TestImpactL5DeveloperChangePlanParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l5DeveloperChangePlanCase, true)
	// The REQUIRED re-probe: over the dead DB the content leg
	// fails and the handler maps it to its fixed 503 locally.
	_, handler, core := impactQuartetServer(t,
		impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{})))
	for _, body := range []string{
		`{"repo_id":"repo_1","changed_paths":["src/a.go"],"developer_intent":"refactor auth"}`,
		`{"repo_id":"repo_1","changes":[{"path":"src/a.go","status":"modified"}],"developer_intent":"refactor auth"}`,
		`{"repo_id":"repo_1","topic":"auth refresh","developer_intent":"refactor auth"}`,
	} {
		rec := serveBlastIdentical(handler, impactDeveloperChangePlanPath, body, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("PG body %s = %d %q, want the content-leg 503", body, rec.Code, rec.Body.String())
		}
	}
	if rec := serveBlastIdentical(handler, impactDeveloperChangePlanPath, l5DeveloperChangePlanGraphTargetBody, ""); rec.Code != http.StatusOK {
		t.Errorf("graph target = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

func TestImpactL5DeveloperChangePlanForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l5DeveloperChangePlanCase)
}

// TestZeroCore_ImpactL5DeveloperChangePlanClaim is the
// static zero-core half for #420.
func TestZeroCore_ImpactL5DeveloperChangePlanClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/developer-change-plan", Handler: "Server.serveImpactDeveloperChangePlanLocal", Credential: "shared-key"},
	})
}

// TestZeroCore_ImpactL5ChangeSurfaceClaim is the static
// zero-core half for #416 (graph only).
func TestZeroCore_ImpactL5ChangeSurfaceClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/change-surface", Handler: "Server.serveImpactChangeSurfaceLocal", Credential: "shared-key"},
	})
}
