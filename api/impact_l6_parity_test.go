// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L6 trace-exposure-path differential parity (epic #69,
// census docs/decisions/impact-census.md #426): the flipped
// route's flag-ON answer must be byte-identical to the pinned
// coreserve library mux standalone and to the flag-OFF answer
// relayed from a core origin running that same mux, over both
// census valid bodies ({source_entity_id} and
// {source,repo_id}), handler-invalid bodies, both Accept
// shapes, the trailing-slash spelling, and the v1 alias. The
// route is PG-anchor-first: over the dead DB both valid bodies
// exercise the handler's source-read failure shape, and over
// the hermetic fake content DB (impact_corpus_fake_db_test.go)
// the anchor resolves, classifies, and the traversal renders
// over the empty fake graph — the classified 200 leg. Scoped
// verdicts (including a source outside the grant rendering as
// missing) are proven by ON-relay vs OFF-relay equality: scoped
// callers relay core-side in both states and are never served
// locally.

import (
	"net/http"
	"strings"
	"testing"
)

var l6ExposureByIDCase = l4RouteCase{
	route:  "trace-exposure-path",
	path:   impactTraceExposurePathPath,
	v1Path: "/api/v1/impact/trace-exposure-path",
	valid:  `{"source_entity_id":"ent_1"}`,
	inputs: l4Inputs(impactTraceExposurePathPath, "/api/v1/impact/trace-exposure-path",
		`{"source_entity_id":"ent_1"}`, []l4ParityInput{
			{"by name in repo", impactTraceExposurePathPath, `{"source":"payments","repo_id":"repo_1"}`, ""},
			{"by name in repo envelope", impactTraceExposurePathPath, `{"source":"payments","repo_id":"repo_1"}`, EnvelopeMIME},
			{"depth bounded", impactTraceExposurePathPath, `{"source_entity_id":"ent_1","max_depth":2}`, ""},
			{"depth over max (clamped)", impactTraceExposurePathPath, `{"source_entity_id":"ent_1","max_depth":99}`, ""},
			{"missing source", impactTraceExposurePathPath, `{"repo_id":"repo_1"}`, ""},
			{"source without repo", impactTraceExposurePathPath, `{"source":"payments"}`, ""},
			{"repo without source name form", impactTraceExposurePathPath, `{"source":"","repo_id":"repo_1"}`, ""},
		}),
}

func TestImpactL6ExposureParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l6ExposureByIDCase, true)
}

// TestImpactL6ExposureClassifiedParity is the anchor-resolved
// leg: over the fake content DB both census valid bodies
// resolve the seeded handler, classify it as a taint source,
// and run the bounded CALLS traversal over the empty fake
// graph. Dest flag-ON must stay byte-identical to the
// standalone mux and the OFF forward on the classified 200,
// with zero core contact on the local leg.
func TestImpactL6ExposureClassifiedParity(t *testing.T) {
	t.Parallel()

	library := impactBlastMux(t, fakeContentDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	_, handler, core := impactQuartetServer(t, library)
	standaloneSrv, _, _ := impactBlastServer(t, library)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(standaloneSrv.instrumented(viaNative, library)), DefaultV0Sunset)

	bodies := []string{
		`{"source_entity_id":"` + corpusExposureEntityID + `"}`,
		`{"source":"payments","repo_id":"repo_1"}`,
		`{"source_entity_id":"` + corpusExposureEntityID + `","max_depth":2}`,
		`{"source_entity_id":"ent_missing"}`,
		`{"source":"unknown","repo_id":"repo_1"}`,
	}
	for _, body := range bodies {
		for _, accept := range []string{"", EnvelopeMIME} {
			want := serveBlastIdentical(standalone, impactTraceExposurePathPath, body, accept)
			got := serveBlastIdentical(handler, impactTraceExposurePathPath, body, accept)
			assertScannerParity(t, "classified/"+body+"/"+accept, got, want)
		}
	}
	// The classified source really is the handler's 200 finding.
	rec := serveBlastIdentical(handler, impactTraceExposurePathPath,
		`{"source_entity_id":"`+corpusExposureEntityID+`"}`, "")
	if rec.Code != http.StatusOK {
		t.Errorf("classified exposure = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	// OFF-forward leg over the same shaped mux as core origin.
	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true).WithImpactDBReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, body := range bodies {
		want := serveBlastIdentical(standalone, impactTraceExposurePathPath, body, "")
		fwd.WithImpactCompute(false)
		off := serveBlastIdentical(fwdHandler, impactTraceExposurePathPath, body, "")
		if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("classified/off/%s: status = %d %q, want local 503 unconfigured", body, off.Code, off.Body.String())
		}
		fwd.WithImpactCompute(true)
		got := serveBlastIdentical(fwdHandler, impactTraceExposurePathPath, body, "")
		assertScannerParity(t, "classified/re-enabled/"+body, got, want)
	}
}

// TestImpactL6ExposureForeignCredentialEquality pins the scoped
// denial leg for both valid body forms: a scoped-class caller
// relays in both flag states, so the core-judged source-grant
// verdict (a source outside the grant renders exactly like a
// missing one) is byte-identical ON vs OFF.
func TestImpactL6ExposureForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l6ExposureByIDCase)
	runL4ScopedRelayEquality(t, l4RouteCase{
		route: "trace-exposure-path/name",
		path:  impactTraceExposurePathPath,
		valid: `{"source":"payments","repo_id":"repo_1"}`,
	})
}

// TestZeroCore_ImpactL6ExposureClaim is the static zero-core
// half for #426.
func TestZeroCore_ImpactL6ExposureClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/trace-exposure-path", Handler: "Server.serveImpactTraceExposurePathLocal", Credential: "shared-key"},
	})
}
