// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// IaC findings boot (eshu-hq/eshu-api#230): iac compute lane flips a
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

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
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
		"configured": {graphEnv(map[string]string{pgpools.ReadDSNEnv: findingsReaderDSN}), `"graph_ready":true`, true},
		"absent":     {map[string]string{pgpools.ReadDSNEnv: findingsReaderDSN}, `"graph_ready":false`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			get := bootEnv(tc.env)
			graph := newGraphReadRuntime(&boot{}, get)
			src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
			var logs bytes.Buffer
			srv := api.NewServer("key")
			if err := applyFindingsCompute(srv, get, "key", graph, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(logs.String(), tc.wantReady) || !strings.Contains(logs.String(), `"db_ready":true`) {
				t.Errorf("logs = %s, want %s and db_ready=true", logs.String(), tc.wantReady)
			}
			if (graph.source != nil) != tc.wantOpen {
				t.Fatalf("graph source %v, want open=%v", graph.source != nil, tc.wantOpen)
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

// TestApplyFindingsLanesIaCDeadBootPolicy pins the #410 boot rules
// under the cohesive pg pools (#889):
//  1. DSN unset -> boots degraded (db_ready=false, local 503), zero refusal.
//  2. DSN set + MAX_CONNS 2 / 3 -> pgpools config load refuses (the
//     min-4 floor lives in pgpools.MinReadMaxConns) before any pool opens.
//  3. DSN set + MAX_CONNS unset -> the cohesive default (12) satisfies
//     the floor; MAX_CONNS=4 -> succeeds over a read pool capped at 4.
func TestApplyFindingsLanesIaCDeadBootPolicy(t *testing.T) {
	t.Parallel()

	t.Run("unset DSN boots degraded local 503", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(nil)
		b := &boot{}
		srv := api.NewServer("key")
		b.api = srv
		graph := newGraphReadRuntime(b, get)
		if err := applyFindingsLanes(b, srv, get, "key", graph, &supplyChainChainSource{}, discardLog()); err != nil {
			t.Fatalf("unset DSN err = %v, want degraded boot without refusal", err)
		}
		if len(b.pools) != 0 || graph.loadBuilt || graph.openBuilt || graph.source != nil {
			t.Fatalf("pools=%v graph load=%v open=%v: want zero pools and zero graph calls", closerNames(b), graph.loadBuilt, graph.openBuilt)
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

	t.Run("default max conns (unset) satisfies the floor via the cohesive default", func(t *testing.T) {
		t.Parallel()
		cfg, err := pgpools.LoadConfig(bootEnv(map[string]string{pgpools.ReadDSNEnv: findingsReaderDSN}))
		if err != nil {
			t.Fatalf("LoadConfig(unset MAX_CONNS) = %v, want the cohesive default", err)
		}
		if got := cfg.MaxConns(pgpools.Read); got != pgpools.DefaultReadMaxConns || got < findingsIaCDeadMinConns {
			t.Fatalf("read ceiling = %d, want the default %d (>= floor %d)", got, pgpools.DefaultReadMaxConns, findingsIaCDeadMinConns)
		}
	})

	for _, tc := range []struct {
		name string
		maxC string
	}{
		{"max conns 2", "2"},
		{"max conns 3", "3"},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			t.Parallel()
			vars := map[string]string{
				pgpools.ReadDSNEnv:      findingsReaderDSN,
				pgpools.ReadMaxConnsEnv: tc.maxC,
			}
			get := bootEnv(vars)
			b := &boot{}
			srv := api.NewServer("key")
			b.api = srv
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			if _, err := openPGPools(b, srv, get, discardLog()); err == nil ||
				!strings.Contains(err.Error(), pgpools.ReadMaxConnsEnv) || !strings.Contains(err.Error(), "from 4 to") {
				t.Fatalf("err = %v, want refusal naming %s and 4", err, pgpools.ReadMaxConnsEnv)
			}
			for _, closer := range closerNames(b) {
				if closer == pgPoolsCloser {
					t.Fatalf("findings reader pool opened = %v, want no PG reader pool opened before refusal", closerNames(b))
				}
			}
		})
	}

	t.Run("max conns 4 succeeds PG-only without Neo4j", func(t *testing.T) {
		t.Parallel()
		vars := map[string]string{
			pgpools.ReadDSNEnv:      findingsReaderDSN,
			pgpools.ReadMaxConnsEnv: "4",
		}
		get := bootEnv(vars)
		b := &boot{}
		srv := api.NewServer("key")
		b.api = srv
		stagedBootPG(b, stagedPGRead(stagedDB(t, 4)))
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		graph := newGraphReadRuntime(b, get)
		if err := applyFindingsLanes(b, srv, get, "key", graph, &supplyChainChainSource{}, discardLog()); err != nil {
			t.Fatalf("applyFindingsLanes(MAX_CONNS=4) err = %v", err)
		}
		if b.findingsReader == nil || b.findingsReader.db == nil || b.findingsReader.db.Stats().MaxOpenConnections != 4 {
			t.Fatalf("findingsReader pool = %v, want MaxOpenConnections=4", b.findingsReader)
		}
		if graph.loadBuilt || graph.openBuilt || graph.source != nil {
			t.Fatalf("graph load=%v open=%v source=%v: PG-only env must never touch graph", graph.loadBuilt, graph.openBuilt, graph.source)
		}

		b2 := &boot{}
		srv2 := api.NewServer("key")
		b2.api = srv2
		src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 4)}}
		var logs bytes.Buffer
		graph2 := newGraphReadRuntime(b2, get)
		if err := applyFindingsCompute(srv2, get, "key", graph2, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("applyFindingsCompute(MAX_CONNS=4) err = %v", err)
		}
		if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"graph_ready":false`) {
			t.Fatalf("logs = %s, want db_ready=true and graph_ready=false", logs.String())
		}
		if graph2.loadBuilt || graph2.openBuilt || graph2.source != nil {
			t.Fatalf("graph2 touched (load=%v open=%v), want zero Neo4j contact", graph2.loadBuilt, graph2.openBuilt)
		}
	})
}
