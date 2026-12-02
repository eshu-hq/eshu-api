// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-flow reaching-def flag-gated lane matrix (satellite
// eshu-hq/eshu-api#385, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve reader+handler on the scripted database the cfg lane
// uses (the kind-parameterized read serves reaching-def from the
// same code_dataflow_function fact), and the unconfigured
// fail-closed shapes. Gate matrix and core answer order ride the
// shared code-flow local core the cfg matrix pins; the P-READ span
// proof is TestCodeFlowReachingDefProofRead below.

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// codeFlowReachingDefHandler mounts the real coreserve reaching-def
// handler over db through core's reader constructor: the handler
// family the boot attaches.
func codeFlowReachingDefHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowReachingDef(mux, coreserve.CodeFlowDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowReachingDef: %v", err)
	}
	return mux
}

// codeFlowReachingDefScriptedHandler is codeFlowReachingDefHandler
// over the cfg lane's scripted database (one
// code_dataflow_function row), with the database for statement
// counts.
func codeFlowReachingDefScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeFlowCfgDB) {
	t.Helper()
	d := &codeFlowCfgDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeFlowReachingDefHandler(t, db), d
}

// codeFlowReachingDefServer builds a server with the reaching-def
// lane ON over handler, a live stub core, and a counting transport.
// A nil handler leaves the lane unconfigured.
func codeFlowReachingDefServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeFlowReachingDefCompute(true)
	if handler != nil {
		srv.WithCodeFlowReachingDefHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeFlowReachingDefReferenceAnswer is what the pinned coreserve
// reaching-def handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it.
func codeFlowReachingDefReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeFlowReachingDefScriptedHandler(t, queryErr)
	req := codeFlowCfgRequest(codeFlowReachingDefPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeFlowReachingDefComputeFlagParses pins the flag forms and
// that no sibling flag (including cfg-summary's and pdg-summary's)
// enables this lane.
func TestCodeFlowReachingDefComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeFlowReachingDefComputeEnvVar != "ESHU_API_CODE_FLOW_REACHING_DEF_COMPUTE" {
		t.Fatalf("flag name = %q", CodeFlowReachingDefComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeFlowReachingDefComputeEnabled(func(key string) string {
			if key == CodeFlowReachingDefComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeFlowReachingDefComputeEnabled(only) {
			t.Errorf("%s must not enable the reaching-def lane", sibling)
		}
	}
	t.Setenv(CodeFlowReachingDefComputeEnvVar, "")
	if CodeFlowReachingDefComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeFlowReachingDefCensus is the static half of the zero-core
// claim for the reaching-def ON lane.
func TestCodeFlowReachingDefCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/flow/reaching-def", Handler: "Server.serveCodeFlowReachingDefLocal", Credential: "shared-key"},
	})
}

// TestCodeFlowReachingDefOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve reaching-def
// handler in both negotiated shapes, the v1 alias, one statement
// per call, and no core contact.
func TestCodeFlowReachingDefOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowReachingDefScriptedHandler(t, nil)
	_, production, core, counter := codeFlowReachingDefServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeFlowReachingDefPath, ""},
		{codeFlowReachingDefPath, EnvelopeMIME},
		{"/api/v1/code/flow/reaching-def", ""},
	} {
		want := codeFlowReachingDefReferenceAnswer(t, codeFlowCfgCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"definitions"`) {
			t.Fatalf("reference answer = %d %q, want a 200 with definitions", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeFlowCfg(production, tc.target, codeFlowCfgCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "reaching-def ON success")
}

// TestCodeFlowReachingDefOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeFlowReachingDefOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowReachingDefScriptedHandler(t, nil)
	srv, production, core, counter := codeFlowReachingDefServer(t, handler, nil)
	srv.WithCodeFlowReachingDefCompute(false)

	off := serveCodeFlowCfg(production, codeFlowReachingDefPath, codeFlowParityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeFlowReachingDefCompute(true)
	if on := serveCodeFlowCfg(production, codeFlowReachingDefPath, codeFlowCfgCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeFlowReachingDefCompute(false)
	back := serveCodeFlowCfg(production, codeFlowReachingDefPath, codeFlowParityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeFlowReachingDefOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and the
// literal-nil reader (core's own store-unavailable 503), zero core
// contact either way.
func TestCodeFlowReachingDefOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeFlowReachingDefServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeFlowReachingDefPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	nilHandler := codeFlowReachingDefHandler(t, nil)
	_, production, core, _ = codeFlowReachingDefServer(t, nilHandler, nil)
	rec = serveCodeFlowCfg(production, codeFlowReachingDefPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code-flow store is unavailable"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowReachingDefProofRead is the P-READ proof for the
// reaching-def lane: the shared-key ON success emits one
// postgresql/read span from the production connector path and every
// leg has zero core-origin calls.
func TestCodeFlowReachingDefProofRead(t *testing.T) {
	t.Parallel()

	d := &codeFlowCfgDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowReachingDef(mux, coreserve.CodeFlowDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowReachingDef: %v", err)
	}

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeFlowReachingDefCompute(true).
		WithCodeFlowReachingDefHandler(mux)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "reaching-def local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowReachingDefPath, Credential: "valid", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "reaching-def denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowReachingDefPath, Credential: "missing", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
