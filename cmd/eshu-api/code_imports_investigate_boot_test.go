// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// bootServeImportsInvestigate runs one shared-key
// imports-investigate POST through srv.
func bootServeImportsInvestigate(srv *api.Server, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// importsInvestigateCountingSource is a counting codeStoresSource.
type importsInvestigateCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *importsInvestigateCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// importsInvestigateCanonicalBody is the valid imports-investigate
// request the api lane tests pin.
const importsInvestigateCanonicalBody = `{"repo_id":"repo-1"}`

// TestApplyCodeImportsInvestigateComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core.
func TestApplyCodeImportsInvestigateComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeScanImportsInvestigateComputeEnvVar: ""}}
	src := &importsInvestigateCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeImportsInvestigateCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeScanImportsInvestigateComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeImportsInvestigate(srv, "/api/v0/code/imports/investigate", importsInvestigateCanonicalBody)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeImportsInvestigateComputeWithMissingStoresServesLocal503
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers the dest local 503
// without forwarding.
func TestApplyCodeImportsInvestigateComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"missing content": {(&importsInvestigateCountingSource{missing: []string{"content pool (ESHU_CODE_CONTENT_DSN)"}}).source, "content pool"},
		"no source":       {nil, "no source in this build"},
		"no handler":      {(&importsInvestigateCountingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeImportsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeScanImportsInvestigateComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeImportsInvestigate(srv, "/api/v0/code/imports/investigate", importsInvestigateCanonicalBody)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code imports-investigate compute is not configured") {
				t.Errorf("%d %s, want the dest local 503, never a forward", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestApplyCodeImportsInvestigateComputeRefusesNilReader pins the
// satellite rule: ON with stores but no graph reader leaves the lane
// unconfigured (the dest local 503, never a forward) and never
// dispatches the nil reader into a mount.
func TestApplyCodeImportsInvestigateComputeRefusesNilReader(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	src := &importsInvestigateCountingSource{handler: http.NewServeMux(), stores: &codeStores{}}
	if err := applyCodeImportsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeScanImportsInvestigateComputeEnvVar: "1"}), src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls.Load())
	}
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "no reader") {
		t.Errorf("logs = %s, want one error naming the missing reader", logs.String())
	}
	rec := bootServeImportsInvestigate(srv, "/api/v0/code/imports/investigate", importsInvestigateCanonicalBody)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code imports-investigate compute is not configured") {
		t.Errorf("%d %s, want the dest local 503, never a forward", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeImportsInvestigateComputeRefusesOnSourceError pins the
// boot refusal of invalid stores configuration.
func TestApplyCodeImportsInvestigateComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeImportsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeScanImportsInvestigateComputeEnvVar: "1"}), (&importsInvestigateCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeScanImportsInvestigateComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeImportsInvestigateComputeWiresHandler pins the wired
// lane: ON with the stores attaches the mount, and the slash twin
// answers the library mux's 404 without touching the graph or the
// core.
func TestApplyCodeImportsInvestigateComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	graph, err := coreserve.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
		"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME": "reader",
		"ESHU_NEO4J_PASSWORD": "pw",
	}), slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatalf("OpenCodeGraph: %v", err)
	}
	t.Cleanup(func() { _ = graph.Close(context.Background()) })
	if graph.Reader() == nil {
		t.Fatal("Reader() = nil, want the shared executor")
	}
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	src := &importsInvestigateCountingSource{handler: http.NewServeMux(), stores: &codeStores{graph: graph}}
	if err := applyCodeImportsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeScanImportsInvestigateComputeEnvVar: "1"}), src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("logs = %s, want no error on the wired lane", logs.String())
	}
	rec := bootServeImportsInvestigate(srv, "/api/v0/code/imports/investigate/", importsInvestigateCanonicalBody)
	if rec.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", rec.Code, rec.Body.String())
	}
}
