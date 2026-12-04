// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// divReportStubRuntime is a pre-built shared-stores runtime: source
// is memoized, so no pool, graph, or telemetry is ever opened.
func divReportStubRuntime(handler http.Handler, stores *codeStores, missing []string, err error) *codeStoresRuntime {
	return &codeStoresRuntime{
		built:   true,
		handler: handler,
		stores:  stores,
		missing: missing,
		err:     err,
	}
}

// bootServeDivergenceReport runs one shared-key report POST through srv.
func bootServeDivergenceReport(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/divergence/report", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeDivergenceReportComputeOffReadsOnlyTheFlag pins the
// dark default for #382: with the flag off only the flag is read,
// the stores runtime is never called, and the call forwards to
// core. The findings flag being on must not enable this lane.
func TestApplyCodeDivergenceReportComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeDivergenceReportComputeEnvVar:   "",
		api.CodeDivergenceFindingsComputeEnvVar: "true",
	}}
	rt := divReportStubRuntime(http.NewServeMux(), &codeStores{}, nil, nil)
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDivergenceReportCompute(srv, env.get, rt, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeDivergenceReportComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeDivergenceReport(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 {
		t.Errorf("OFF = %d %q (core hits %d), want the core forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeDivergenceReportComputeOnDegradedServesCore503 pins
// the store-free lane: ON over empty stores boots and answers
// core's own staying content-unavailable 503 locally, without
// forwarding.
func TestApplyCodeDivergenceReportComputeOnDegradedServesCore503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	rt := divReportStubRuntime(http.NewServeMux(), &codeStores{}, nil, nil)
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceReportComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	log, buf := bootLog()
	if err := applyCodeDivergenceReportCompute(srv, env.get, rt, log); err != nil {
		t.Fatalf("ON = %v", err)
	}
	rec := bootServeDivergenceReport(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusServiceUnavailable || hits != 0 {
		t.Fatalf("degraded = %d %q core hits %d, want core's staying 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
	if !strings.Contains(rec.Body.String(), "unavailable") {
		t.Errorf("degraded = %q, want core's staying content-unavailable 503", rec.Body.String())
	}
	if !strings.Contains(buf.String(), "code divergence-report compute lane wired") {
		t.Errorf("ON logs lack the wired line:\n%s", buf.String())
	}
}

// TestApplyCodeDivergenceReportComputeNilRuntimeNamesMissing pins
// the no-source build: a nil runtime degrades with a named missing
// piece and the lane answers the dest local 503.
func TestApplyCodeDivergenceReportComputeNilRuntimeNamesMissing(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceReportComputeEnvVar: "1"}}
	srv := api.NewServer("http://core.invalid", "key")
	log, buf := bootLog()
	if err := applyCodeDivergenceReportCompute(srv, env.get, nil, log); err != nil {
		t.Fatalf("ON nil runtime = %v", err)
	}
	if !strings.Contains(buf.String(), "code stores (no source in this build)") {
		t.Errorf("ON nil runtime logs lack the missing piece:\n%s", buf.String())
	}
}

// TestApplyCodeDivergenceReportComputeSourceErrorRefusesBoot pins
// the refusal: a stores build error names the flag and refuses the
// boot.
func TestApplyCodeDivergenceReportComputeSourceErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	rt := divReportStubRuntime(nil, nil, nil, errors.New("stores seam refused"))
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceReportComputeEnvVar: "true"}}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeDivergenceReportCompute(srv, env.get, rt, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.CodeDivergenceReportComputeEnvVar) {
		t.Fatalf("ON error = %v, want a refusal naming the flag", err)
	}
}

// TestBuildCodeDivergenceReportHandlerMatchesApiBuilder pins the
// single mount site: the boot builder serves byte-identical bytes
// to the api builder the parity tests prove, over identical
// stores, so a second mount site cannot drift the lane.
func TestBuildCodeDivergenceReportHandlerMatchesApiBuilder(t *testing.T) {
	t.Parallel()

	stores := &codeStores{}
	bootHandler := buildCodeDivergenceReportHandler(stores, nil)
	if bootHandler == nil {
		t.Fatal("boot build = nil, want the mounted lane")
	}
	var backend coreserve.GraphBackend
	apiHandler := api.NewCodeDivergenceReportHandler(nil, backend, nil, nil)
	if apiHandler == nil {
		t.Fatal("api build = nil, want the mounted lane")
	}
	body := `{"repo_id":"repository:r1","kind":"exact"}`
	bootRec := httptest.NewRecorder()
	bootHandler.ServeHTTP(bootRec, httptest.NewRequest(http.MethodPost, "/api/v0/code/divergence/report", strings.NewReader(body)))
	apiRec := httptest.NewRecorder()
	apiHandler.ServeHTTP(apiRec, httptest.NewRequest(http.MethodPost, "/api/v0/code/divergence/report", strings.NewReader(body)))
	if bootRec.Code != apiRec.Code || bootRec.Body.String() != apiRec.Body.String() {
		t.Errorf("boot = %d %q\napi  = %d %q, want identical bytes", bootRec.Code, bootRec.Body.String(), apiRec.Code, apiRec.Body.String())
	}
}

// TestApplyCodeDivergenceReportComputeNilLogDefaults pins the
// default logger: flag ON with a nil log boots over the discard
// logger and the lane answers the dest local 503, never a forward.
func TestApplyCodeDivergenceReportComputeNilLogDefaults(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceReportComputeEnvVar: "true"}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyCodeDivergenceReportCompute(srv, env.get, nil, nil); err != nil {
		t.Fatalf("ON nil log = %v", err)
	}
	rec := bootServeDivergenceReport(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "code-divergence report compute is not configured") {
		t.Errorf("nil log = %d %q, want the report unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestCodeDivergenceReportLaneHandlerSourceReturnedNone pins the
// source-returned-none degrade: a handler without stores names the
// missing piece and never forwards.
func TestCodeDivergenceReportLaneHandlerSourceReturnedNone(t *testing.T) {
	t.Parallel()

	rt := divReportStubRuntime(http.NewServeMux(), nil, nil, nil)
	handler, missing, err := codeDivergenceReportLaneHandler(rt)
	if err != nil {
		t.Fatalf("stores-none = %v", err)
	}
	if handler != nil {
		t.Errorf("stores-none handler = %v, want nil", handler)
	}
	if len(missing) != 1 || missing[0] != "code stores (source returned none)" {
		t.Errorf("stores-none missing = %q, want the source-returned-none piece", missing)
	}
}

// TestApplyCodeDivergenceReportComputeCarriesLaneTelemetry pins the
// telemetry threading: a runtime carrying the shared telemetry
// chain wires the lane the same degraded way, with zero core
// contact.
func TestApplyCodeDivergenceReportComputeCarriesLaneTelemetry(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	rt := divReportStubRuntime(http.NewServeMux(), &codeStores{}, nil, nil)
	rt.tel = &telemetry{}
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceReportComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	log, buf := bootLog()
	if err := applyCodeDivergenceReportCompute(srv, env.get, rt, log); err != nil {
		t.Fatalf("ON with telemetry = %v", err)
	}
	rec := bootServeDivergenceReport(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusServiceUnavailable || hits != 0 {
		t.Fatalf("telemetry = %d %q core hits %d, want core's staying 503 with no forward",
			rec.Code, rec.Body.String(), hits)
	}
	if !strings.Contains(buf.String(), "code divergence-report compute lane wired") {
		t.Errorf("ON with telemetry logs lack the wired line:\n%s", buf.String())
	}
}

// TestBuildCodeDivergenceReportHandlerLazyGraphMounts pins the
// graph-tolerant mount: a stores handle with a lazy, never-dialed
// graph still mounts over the nil content pool, answering core's
// staying 503, never a forward and never a panic. The graph comes
// from OpenCodeGraph, not a zero coreserve.CodeGraph: since the
// v0.8.1 parent a zero value panics in Reader.
func TestBuildCodeDivergenceReportHandlerLazyGraphMounts(t *testing.T) {
	t.Parallel()

	handler := buildCodeDivergenceReportHandler(&codeStores{graph: openLazyCodeGraphForBoot(t)}, nil)
	if handler == nil {
		t.Fatal("lazy-graph build = nil, want the mounted lane")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost,
		"/api/v0/code/divergence/report", strings.NewReader(`{"repo_id":"repository:r1","kind":"exact"}`)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unavailable") {
		t.Errorf("lazy-graph = %d %q, want core's staying content-unavailable 503",
			rec.Code, rec.Body.String())
	}
}

// TestMountCodeDivergenceReportNilMuxContract pins the pinned-coreserve
// (v0.8.0) mount error contract both divergence-report builds rely on
// when discarding the mount error: MountCodeDivergenceReport fails only
// on a nil mux (core internal/query/codequery/code_divergence_mount.go)
// and mounts over the exact nil-tolerated deps shape the builds pass.
// A future library dep-validation error fails here at bump time
// instead of silently serving an empty mux in production.
func TestMountCodeDivergenceReportNilMuxContract(t *testing.T) {
	t.Parallel()

	deps := coreserve.CodeDivergenceDeps{
		Content: coreserve.NewCodeContentReader(nil, nil),
	}
	if err := coreserve.MountCodeDivergenceReport(nil, deps); err == nil {
		t.Fatal("MountCodeDivergenceReport(nil, deps) = nil, want the nil-mux error")
	}
	if err := coreserve.MountCodeDivergenceReport(http.NewServeMux(), deps); err != nil {
		t.Fatalf("MountCodeDivergenceReport(fresh mux, build deps) = %v, want nil", err)
	}
}
