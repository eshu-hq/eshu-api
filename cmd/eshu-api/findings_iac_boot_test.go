// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// IaC findings boot (eshu-hq/eshu-api#230): ESHU_API_IAC_COMPUTE flips a
// graph-legged route (GET /api/v0/iac/resources), so like the secrets/IAM
// flag it asks the shared graph runtime: a configured graph opens the
// shared source and wires graph_ready; an absent graph leaves resources on
// the local 503.

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestApplyFindingsComputeIaCOpensTheGraph pins the IaC ON boot: with
// the graph configured the shared source opens once and the lane wires
// graph_ready=true; with the graph absent the boot names the missing
// URI, wires graph_ready=false, and does not refuse.
func TestApplyFindingsComputeIaCOpensTheGraph(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env       map[string]string
		wantReady string
		wantOpen  bool
	}{
		"configured": {graphEnv(map[string]string{api.IaCComputeEnvVar: "1"}), `"graph_ready":true`, true},
		"absent":     {map[string]string{api.IaCComputeEnvVar: "1"}, `"graph_ready":false`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			get := bootEnv(tc.env)
			graph := newGraphReadRuntime(&boot{}, get)
			src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
			var logs bytes.Buffer
			srv := api.NewServer("http://core.invalid", "key")
			flags := api.FindingsFlagsFromEnv(get)
			if err := applyFindingsCompute(srv, get, "key", flags, graph, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(logs.String(), tc.wantReady) || !strings.Contains(logs.String(), `"db_ready":true`) {
				t.Errorf("logs = %s, want %s and db_ready=true", logs.String(), tc.wantReady)
			}
			if !graph.loadBuilt || (graph.source != nil) != tc.wantOpen {
				t.Fatalf("graph load %v source %v, want asked and open=%v", graph.loadBuilt, graph.source != nil, tc.wantOpen)
			}
			if !tc.wantOpen && !strings.Contains(logs.String(), graphread.EnvURI) {
				t.Errorf("logs = %s, want the missing graph URI named", logs.String())
			}
			if graph.source != nil {
				t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
			}
		})
	}
}

// TestApplyFindingsLanesIaCDeadBootPolicy pins the #410 boot rules:
//  1. IaCDead=true + DSN unset -> boots degraded (db_ready=false, local 503), zero refusal, zero Neo4j access.
//  2. IaCDead=true + DSN set + MAX_CONNS unset / 2 / 3 -> refuses boot with zero PG reader pool opens.
//  3. IaCDead=true + DSN set + MAX_CONNS=4 -> succeeds, opens pool at 4, graph_ready=false (graph env untouched).
//  4. IaCDead=false + IaC=true + DSN set + default MAX_CONNS=2 -> succeeds at 2.
func TestApplyFindingsLanesIaCDeadBootPolicy(t *testing.T) {
	t.Parallel()

	t.Run("IaCDead on with unset DSN boots degraded local 503 without graph", func(t *testing.T) {
		t.Parallel()
		vars := graphEnv(map[string]string{api.IaCDeadComputeEnvVar: "1"})
		delete(vars, api.DeltaUnionComputeEnvVar)
		get := bootEnv(vars)
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		b.api = srv
		graph := newGraphReadRuntime(b, get)
		var logs bytes.Buffer
		if err := applyFindingsLanes(b, srv, get, "key", graph, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("IaCDead unset DSN err = %v, want degraded boot without refusal", err)
		}
		if len(b.pools) != 0 || graph.loadBuilt || graph.openBuilt || graph.source != nil {
			t.Fatalf("pools=%v graph load=%v open=%v: want zero pools and zero graph calls", closerNames(b), graph.loadBuilt, graph.openBuilt)
		}
		if !strings.Contains(logs.String(), `"db_ready":false`) || !strings.Contains(logs.String(), `"graph_ready":false`) {
			t.Fatalf("logs = %s, want db_ready=false and graph_ready=false", logs.String())
		}
		for _, target := range []string{"/api/v0/iac/dead", "/api/v1/iac/dead"} {
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"repo_ids":["repository:r1"]}`))
			req.Header.Set("Authorization", "Bearer key")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
				t.Fatalf("%s = %d %q, want local 503", target, rec.Code, rec.Body.String())
			}
		}
	})

	for _, tc := range []struct {
		name  string
		flags map[string]string
		maxC  string
	}{
		{"IaCDead on with default max conns (unset)", map[string]string{api.IaCDeadComputeEnvVar: "1"}, ""},
		{"IaCDead on with max conns 2", map[string]string{api.IaCDeadComputeEnvVar: "1"}, "2"},
		{"IaCDead on with max conns 3", map[string]string{api.IaCDeadComputeEnvVar: "1"}, "3"},
		{"IaCDead and IaC on with max conns 3", map[string]string{api.IaCDeadComputeEnvVar: "1", api.IaCComputeEnvVar: "1"}, "3"},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			t.Parallel()
			vars := graphEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN})
			delete(vars, api.DeltaUnionComputeEnvVar)
			for k, v := range tc.flags {
				vars[k] = v
			}
			if tc.maxC != "" {
				vars[findingsread.MaxConnsEnv] = tc.maxC
			}
			get := bootEnv(vars)
			b := &boot{}
			srv := api.NewServer("http://core.invalid", "key")
			b.api = srv
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			err := applyFindingsLanes(b, srv, get, "key", newGraphReadRuntime(b, get), &supplyChainChainSource{}, discardLog())
			if err == nil || !strings.Contains(err.Error(), findingsread.MaxConnsEnv) || !strings.Contains(err.Error(), "4") {
				t.Fatalf("err = %v, want refusal naming %s and 4", err, findingsread.MaxConnsEnv)
			}
			for _, closer := range closerNames(b) {
				if closer == findingsReadPoolCloser {
					t.Fatalf("findings reader pool opened = %v, want no PG reader pool opened before refusal", closerNames(b))
				}
			}
			if tc.flags[api.IaCComputeEnvVar] == "" && len(b.pools) != 0 {
				t.Fatalf("pools opened = %v, want 0 before refusal when only IaCDead is on", closerNames(b))
			}
		})
	}

	t.Run("IaCDead on with max conns 4 succeeds PG-only without Neo4j", func(t *testing.T) {
		t.Parallel()
		vars := graphEnv(map[string]string{
			api.IaCDeadComputeEnvVar: "true",
			findingsread.DSNEnv:      findingsReaderDSN,
			findingsread.MaxConnsEnv: "4",
		})
		delete(vars, api.DeltaUnionComputeEnvVar)
		get := bootEnv(vars)
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		b.api = srv
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		graph := newGraphReadRuntime(b, get)
		if err := applyFindingsLanes(b, srv, get, "key", graph, &supplyChainChainSource{}, discardLog()); err != nil {
			t.Fatalf("applyFindingsLanes(MAX_CONNS=4) err = %v", err)
		}
		if b.findingsReader == nil || b.findingsReader.db == nil || b.findingsReader.db.Stats().MaxOpenConnections != 4 {
			t.Fatalf("findingsReader pool = %v, want MaxOpenConnections=4", b.findingsReader)
		}
		if graph.loadBuilt || graph.openBuilt || graph.source != nil {
			t.Fatalf("graph load=%v open=%v source=%v: IaCDead alone must never touch graph", graph.loadBuilt, graph.openBuilt, graph.source)
		}

		b2 := &boot{}
		srv2 := api.NewServer("http://core.invalid", "key")
		b2.api = srv2
		src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 4)}}
		var logs bytes.Buffer
		graph2 := newGraphReadRuntime(b2, get)
		flags := api.FindingsFlagsFromEnv(get)
		if err := applyFindingsCompute(srv2, get, "key", flags, graph2, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("applyFindingsCompute(MAX_CONNS=4) err = %v", err)
		}
		if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"graph_ready":false`) {
			t.Fatalf("logs = %s, want db_ready=true and graph_ready=false", logs.String())
		}
		if graph2.loadBuilt || graph2.openBuilt || graph2.source != nil {
			t.Fatalf("graph2 touched (load=%v open=%v), want zero Neo4j contact", graph2.loadBuilt, graph2.openBuilt)
		}
	})

	t.Run("IaCDead off with IaC on succeeds at default max conns 2", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(map[string]string{
			api.IaCComputeEnvVar: "1",
			findingsread.DSNEnv:  findingsReaderDSN,
		})
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		b.api = srv
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		if err := applyFindingsLanes(b, srv, get, "key", newGraphReadRuntime(b, get), &supplyChainChainSource{}, discardLog()); err != nil {
			t.Fatalf("IaC=true default MAX_CONNS err = %v", err)
		}
		if b.findingsReader == nil || b.findingsReader.db == nil || b.findingsReader.db.Stats().MaxOpenConnections != 2 {
			t.Fatalf("findingsReader pool = %v, want MaxOpenConnections=2", b.findingsReader)
		}
	})
}
