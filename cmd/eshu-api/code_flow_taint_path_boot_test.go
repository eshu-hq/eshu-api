// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// bootServeTaintPath runs one shared-key taint-path POST through srv.
func bootServeTaintPath(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/taint-path", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeFlowTaintPathComputeOffReadsOnlyTheFlag pins the
// dark default for #386: with the flag off only the flag is read,
// the reader source is never called, and the call forwards to
// core. The cfg-summary and pdg-summary flags being on must not
// enable this lane.
func TestApplyCodeFlowTaintPathComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeFlowTaintPathComputeEnvVar:  "",
		api.CodeFlowCfgSummaryComputeEnvVar: "true",
		api.CodeFlowPdgSummaryComputeEnvVar: "true",
		codeflowread.DSNEnv:                 readerDSN,
	}}
	src := &cfgCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowTaintPathCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeFlowTaintPathComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeTaintPath(srv, `{"repo_id":"r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeFlowTaintPathComputeOnServesLocally pins the ON
// wiring: the boot-built handler (all four flow mounts over the
// scripted reader) answers taint-path locally with the empty
// paths page — the scripted row carries no taint evidence — and
// zero core hits.
func TestApplyCodeFlowTaintPathComputeOnServesLocally(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	handler, _ := cfgScriptedHandler(t)
	src := &cfgCountingSource{handler: handler}
	env := &recordingEnv{vars: map[string]string{api.CodeFlowTaintPathComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowTaintPathCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON = %v", err)
	}
	rec := bootServeTaintPath(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || hits != 0 {
		t.Fatalf("ON = %d %q with core hits %d, want a local 200", rec.Code, rec.Body.String(), hits)
	}
	if !strings.Contains(rec.Body.String(), `"paths":[]`) {
		t.Errorf("ON body = %q, want the empty paths page", rec.Body.String())
	}
}

// TestApplyCodeFlowTaintPathComputeWithMissingReaderServesCore503
// pins the half-configured lane: ON with a missing piece boots
// and answers core's own store-unavailable 503 over the nil-reader
// mount, without forwarding.
func TestApplyCodeFlowTaintPathComputeWithMissingReaderServesCore503(t *testing.T) {
	t.Parallel()

	nilHandler, err := buildCodeFlowHandler(nil)
	if err != nil {
		t.Fatal(err)
	}
	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	src := &cfgCountingSource{handler: nilHandler, missing: []string{"reader pool (" + codeflowread.DSNEnv + ")"}}
	env := &recordingEnv{vars: map[string]string{api.CodeFlowTaintPathComputeEnvVar: "1"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowTaintPathCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	rec := bootServeTaintPath(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code-flow store is unavailable"`) || hits != 0 {
		t.Errorf("missing = %d %q core hits %d, want core's permanent 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}
