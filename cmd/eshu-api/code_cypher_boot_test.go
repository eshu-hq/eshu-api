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

// Code-cypher compute boot pins (satellite eshu-hq/eshu-api#376):
// the flag-gated wiring of the cypher dark lane over the shared
// code-stores runtime, mirroring the code-flow taint-path boot
// shape (cmd/eshu-api/code_flow_taint_path_boot_test.go). OFF never
// calls the stores source; ON wires the boot-built handler; a source
// error refuses the boot; missing or unopened pieces degrade to the
// dest local 503 with the boot continuing.
//
// A nil graph degrades rather than refuses: applyCodeCypherCompute
// treats stores == nil, stores.graph == nil, and missing pieces as
// the same unconfigured lane (the errCodeCypherGraphUnopened refusal
// needs a nil Reader from a non-nil handle, which *CodeGraph never
// yields since Reader always returns a reader for a non-nil handle).
// The reachable refusal is the source error, pinned below.

// codeCypherCountingSource is a counting codeStoresSource.
type codeCypherCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *codeCypherCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeCypher runs one shared-key cypher POST through srv.
func bootServeCypher(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/cypher", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// codeCypherBootQueryBody is a read-only cypher body the wired lane
// answers locally; the mutation body is rejected before any graph
// read, so it proves the mount is wired without touching a graph.
const codeCypherBootMutationBody = `{"cypher_query":"CREATE (n:Node) RETURN n"}`

// TestApplyCodeCypherComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core. A sibling
// lane flag being on must not enable this lane.
func TestApplyCodeCypherComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeCypherComputeEnvVar:        "",
		api.CodeFlowTaintPathComputeEnvVar: "true",
	}}
	src := &codeCypherCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeCypherCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeCypherComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeCypher(srv, `{"cypher_query":"MATCH (n:Function) RETURN n LIMIT 10"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeCypherComputeOnWiresHandler pins the ON wiring: the
// boot-built handler (core's cypher mount over the shared graph)
// answers the mutation body with the read-only 400 — an
// unconfigured lane would answer the dest local 503 instead — with
// zero core contact. The driverless zero graph never answers a
// read here because the mutation is rejected before any graph read.
func TestApplyCodeCypherComputeOnWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	src := &codeCypherCountingSource{
		handler: http.NewServeMux(),
		stores:  &codeStores{graph: &coreserve.CodeGraph{}},
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeCypherCompute(srv, bootEnv(map[string]string{api.CodeCypherComputeEnvVar: "true"}), src.source, nil); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() == 0 {
		t.Fatal("ON never called the stores source, want the shared stores read")
	}
	rec := bootServeCypher(srv, codeCypherBootMutationBody)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ON wired = %d %q, want the read-only 400 (a 503 would mean the lane stayed unconfigured)", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeCypherComputeWithMissingPiecesDegradesToLocal503
// pins the half-configured lane: ON with a missing piece, no
// stores, or a source that returned nothing still boots, logs one
// error naming the pieces, and answers the dest local 503 naming
// the cypher lane — never a forward.
func TestApplyCodeCypherComputeWithMissingPiecesDegradesToLocal503(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"nil graph":            {(&codeCypherCountingSource{handler: mux, stores: &codeStores{}}).source, "code stores graph (unopened)"},
		"no stores":            {(&codeCypherCountingSource{handler: mux}).source, "code stores graph (unopened)"},
		"source returned none": {(&codeCypherCountingSource{stores: &codeStores{graph: &coreserve.CodeGraph{}}}).source, "code stores (source returned none)"},
		"missing pieces":       {(&codeCypherCountingSource{handler: mux, stores: &codeStores{}, missing: []string{"code stores graph (unopened)"}}).source, "code stores graph (unopened)"},
		"no source in build":   {nil, "code stores (no source in this build)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeCypherCompute(srv, bootEnv(map[string]string{api.CodeCypherComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeCypher(srv, `{"cypher_query":"MATCH (n:Function) RETURN n LIMIT 10"}`)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%d %s, want the dest local 503, never a forward", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "code-cypher compute is not configured") {
				t.Errorf("degrade body = %q, want the cypher unconfigured message", rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("degrade carries Retry-After %q, want the permanent 503", rec.Header().Get("Retry-After"))
			}
		})
	}
}

// TestApplyCodeCypherComputeRefusesOnSourceError pins the boot
// refusal of invalid shared-stores configuration.
func TestApplyCodeCypherComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid shared stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeCypherCompute(srv, bootEnv(map[string]string{api.CodeCypherComputeEnvVar: "1"}), (&codeCypherCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeCypherComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}
