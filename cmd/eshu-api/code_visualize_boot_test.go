// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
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

// Code-visualize compute boot pins (satellite eshu-hq/eshu-api#398):
// the flag-gated wiring of the visualize dark lane over the shared
// code-stores runtime, mirroring the code-cypher boot shape
// (cmd/eshu-api/code_cypher_boot_test.go). OFF never calls the
// stores source; ON wires the boot-built handler; a source error
// refuses the boot; missing or unopened pieces degrade to the dest
// local 503 with the boot continuing.
//
// A nil graph degrades rather than refuses:
// applyCodeVisualizeCompute treats stores == nil, stores.graph ==
// nil, and missing pieces as the same unconfigured lane (the
// errCodeVisualizeGraphUnopened refusal needs a nil Reader from a
// non-nil handle, which *CodeGraph never yields since Reader always
// returns a reader for a non-nil handle). The reachable refusal is
// the source error, pinned below.

// codeVisualizeCountingSource is a counting codeStoresSource.
type codeVisualizeCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *codeVisualizeCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeVisualize runs one shared-key visualize POST through srv.
func bootServeVisualize(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/visualize", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// codeVisualizeBootMutationBody is a mutation body the wired lane
// rejects with the read-only 400 before any graph read, so it
// proves the mount is wired without touching a graph.
const codeVisualizeBootMutationBody = `{"cypher_query":"CREATE (n:Node) RETURN n"}`

// TestApplyCodeVisualizeComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core. A sibling
// lane flag being on must not enable this lane.
func TestApplyCodeVisualizeComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeVisualizeComputeEnvVar:     "",
		api.CodeCypherComputeEnvVar:        "true",
		api.CodeFlowTaintPathComputeEnvVar: "true",
	}}
	src := &codeVisualizeCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeVisualizeCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeVisualizeComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeVisualize(srv, `{"cypher_query":"MATCH (n:Function) RETURN n LIMIT 10"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeVisualizeComputeOnWiresHandler pins the ON wiring:
// the boot-built handler (core's visualize mount over the shared
// graph) answers the mutation body with the read-only 400 — an
// unconfigured lane would answer the dest local 503 instead — with
// zero core contact. The driverless zero graph never answers a
// read here because the mutation is rejected before any graph read.
func TestApplyCodeVisualizeComputeOnWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	src := &codeVisualizeCountingSource{
		handler: http.NewServeMux(),
		stores:  &codeStores{graph: &coreserve.CodeGraph{}},
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeVisualizeCompute(srv, bootEnv(map[string]string{api.CodeVisualizeComputeEnvVar: "true"}), src.source, nil); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() == 0 {
		t.Fatal("ON never called the stores source, want the shared stores read")
	}
	rec := bootServeVisualize(srv, codeVisualizeBootMutationBody)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ON wired = %d %q, want the read-only 400 (a 503 would mean the lane stayed unconfigured)", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeVisualizeComputeWithMissingPiecesDegradesToLocal503
// pins the half-configured lane: ON with a missing piece, no
// stores, or a source that returned nothing still boots, logs one
// error naming the pieces, and answers the dest local 503 naming
// the visualize lane — never a forward.
func TestApplyCodeVisualizeComputeWithMissingPiecesDegradesToLocal503(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"nil graph":            {(&codeVisualizeCountingSource{handler: mux, stores: &codeStores{}}).source, "code stores graph (unopened)"},
		"no stores":            {(&codeVisualizeCountingSource{handler: mux}).source, "code stores graph (unopened)"},
		"source returned none": {(&codeVisualizeCountingSource{stores: &codeStores{graph: &coreserve.CodeGraph{}}}).source, "code stores (source returned none)"},
		"missing pieces":       {(&codeVisualizeCountingSource{handler: mux, stores: &codeStores{}, missing: []string{"code stores graph (unopened)"}}).source, "code stores graph (unopened)"},
		"no source in build":   {nil, "code stores (no source in this build)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeVisualizeCompute(srv, bootEnv(map[string]string{api.CodeVisualizeComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeVisualize(srv, `{"cypher_query":"MATCH (n:Function) RETURN n LIMIT 10"}`)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%d %s, want the dest local 503, never a forward", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "code-visualize compute is not configured") {
				t.Errorf("degrade body = %q, want the visualize unconfigured message", rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("degrade carries Retry-After %q, want the permanent 503", rec.Header().Get("Retry-After"))
			}
		})
	}
}

// TestApplyCodeVisualizeComputeRefusesOnSourceError pins the boot
// refusal of invalid shared-stores configuration.
func TestApplyCodeVisualizeComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid shared stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeVisualizeCompute(srv, bootEnv(map[string]string{api.CodeVisualizeComputeEnvVar: "1"}), (&codeVisualizeCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeVisualizeComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}
