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

// bootServePdgSummary runs one shared-key pdg-summary POST through srv.
func bootServePdgSummary(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/pdg-summary", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeFlowPdgSummaryComputeOffReadsOnlyTheFlag pins the
// dark default for #384: with the flag off only the flag is read,
// the reader source is never called, and the call forwards to
// core. The cfg-summary flag being on must not enable this lane.
func TestApplyCodeFlowPdgSummaryComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeFlowPdgSummaryComputeEnvVar: "",
		api.CodeFlowCfgSummaryComputeEnvVar: "true",
		codeflowread.DSNEnv:                 readerDSN,
	}}
	src := &cfgCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowPdgSummaryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeFlowPdgSummaryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServePdgSummary(srv, `{"repo_id":"r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeFlowPdgSummaryComputeOnServesLocally pins the ON
// wiring: the boot-built handler (all four flow mounts over the
// scripted reader) answers pdg-summary locally with a summaries
// page and zero core hits.
func TestApplyCodeFlowPdgSummaryComputeOnServesLocally(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	handler, _ := cfgScriptedHandler(t)
	src := &cfgCountingSource{handler: handler}
	env := &recordingEnv{vars: map[string]string{api.CodeFlowPdgSummaryComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowPdgSummaryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON = %v", err)
	}
	rec := bootServePdgSummary(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || hits != 0 {
		t.Fatalf("ON = %d %q with core hits %d, want a local 200", rec.Code, rec.Body.String(), hits)
	}
	if !strings.Contains(rec.Body.String(), `"summaries"`) {
		t.Errorf("ON body = %q, want a summaries page", rec.Body.String())
	}
}

// TestApplyCodeFlowPdgSummaryComputeWithMissingReaderServesCore503
// pins the half-configured lane: ON with a missing piece boots
// and answers core's own store-unavailable 503 over the nil-reader
// mount, without forwarding.
func TestApplyCodeFlowPdgSummaryComputeWithMissingReaderServesCore503(t *testing.T) {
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
	env := &recordingEnv{vars: map[string]string{api.CodeFlowPdgSummaryComputeEnvVar: "1"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowPdgSummaryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	rec := bootServePdgSummary(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code-flow store is unavailable"`) || hits != 0 {
		t.Errorf("missing = %d %q core hits %d, want core's permanent 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}
