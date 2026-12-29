// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	ecoPerfDepRepos   = 15
	ecoPerfPlatforms  = 6
	ecoPerfWorkloads  = 12
	ecoPerfInstances  = 24
	ecoPerfFiles      = 40
	ecoPerfFnsPerFile = 6
	ecoPerfFunctions  = ecoPerfFiles * ecoPerfFnsPerFile // 240
	ecoPerfImports    = ecoPerfFiles * 3                 // 120
	ecoPerfBaseCalls  = ecoPerfFunctions * 10            // 2,400
	ecoPerfHubCalls   = 10 * 20                          // 200 (2,600 total)
	ecoPerfInherits   = 48
	ecoPerfOverrides  = 48
	ecoPerfReferences = ecoPerfFunctions
	ecoPerfWarmRounds = 5
)

type ecoPerfLatencies struct {
	cold   time.Duration
	rounds []time.Duration
}

func (l ecoPerfLatencies) summary() (coldMs, minMs, p50Ms, maxMs, meanMs float64) {
	coldMs = float64(l.cold.Microseconds()) / 1000.0
	sorted := slices.Clone(l.rounds)
	slices.Sort(sorted)
	var sum time.Duration
	for _, d := range sorted {
		sum += d
	}
	minMs = float64(sorted[0].Microseconds()) / 1000.0
	p50Ms = float64(sorted[len(sorted)/2].Microseconds()) / 1000.0
	maxMs = float64(sorted[len(sorted)-1].Microseconds()) / 1000.0
	meanMs = float64(sum.Microseconds()) / float64(len(sorted)) / 1000.0
	return coldMs, minMs, p50Ms, maxMs, meanMs
}

func runEcosystemHighCardinalityLive(
	t *testing.T,
	raw neo4j.DriverWithContext,
	neoURI, user, pass string,
	buildWithCore func(t *testing.T, coreURL, flag string) (*boot, *bytes.Buffer),
	call func(b *boot, method, target, body, accept string, spanRec *storespans.RecordingStoreSpans) *httptest.ResponseRecorder,
) {
	t.Helper()

	seedCtx, seedCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(seedCancel)

	runID := "eco-perf-" + liveHex(t, 4)
	hotRepoID := runID + "-hot-repo"
	seedStart := time.Now()
	seedEcosystemHighCardinalityGraph(seedCtx, t, raw, runID, hotRepoID)
	seedDur := time.Since(seedStart)

	t.Logf("seeded live Neo4j high-cardinality graph in %s: repos=%d workloads=%d platforms=%d instances=%d files=%d functions=%d calls=%d imports=%d inherits=%d overrides=%d references=%d",
		seedDur.Round(time.Millisecond),
		1+ecoPerfDepRepos, ecoPerfWorkloads, ecoPerfPlatforms, ecoPerfInstances,
		ecoPerfFiles, ecoPerfFunctions, ecoPerfBaseCalls+ecoPerfHubCalls,
		ecoPerfImports, ecoPerfInherits, ecoPerfOverrides, ecoPerfReferences,
	)

	relayCore, relayHits := newLiveEcosystemRelayCore(t, neoURI, user, pass)
	bOff, _ := buildWithCore(t, relayCore.URL, "")
	bOn, logsOn := buildWithCore(t, relayCore.URL, "1")
	refBoot := &boot{handler: relayCore.Config.Handler}
	if !strings.Contains(logsOn.String(), `"graph_ready":true`) {
		t.Fatalf("flag-ON boot not graph_ready; logs:\n%s", logsOn.String())
	}

	routes := []struct {
		name   string
		method string
		target string
		body   string
	}{
		{"overview_200", http.MethodGet, "/api/v0/ecosystem/overview", ""},
		{"graph_summary_ecosystem_200", http.MethodPost, "/api/v0/ecosystem/graph-summary", `{}`},
		{"graph_summary_repo_hot_limit100_200", http.MethodPost, "/api/v0/ecosystem/graph-summary", fmt.Sprintf(`{"repo_id":%q,"limit":100}`, hotRepoID)},
	}

	beforeCold := make([]time.Duration, len(routes))
	afterCold := make([]time.Duration, len(routes))
	beforeWarm := make([][]time.Duration, len(routes))
	afterWarm := make([][]time.Duration, len(routes))
	for i := range routes {
		beforeWarm[i] = make([]time.Duration, 0, ecoPerfWarmRounds)
		afterWarm[i] = make([]time.Duration, 0, ecoPerfWarmRounds)
	}

	measureOne := func(mode string, b *boot, wantDelta int64, routeIdx int) (time.Duration, []byte) {
		rt := routes[routeIdx]
		hitsBefore := relayHits.Load()
		start := time.Now()
		rec := call(b, rt.method, rt.target, rt.body, "", nil)
		dur := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d %q, want 200", mode, rt.name, rec.Code, rec.Body.String())
		}
		if dur >= api.EcosystemRequestBudget {
			t.Fatalf("%s %s: took %s >= EcosystemRequestBudget %s", mode, rt.name, dur, api.EcosystemRequestBudget)
		}
		if got := relayHits.Load() - hitsBefore; got != wantDelta {
			t.Fatalf("%s %s: core hits delta = %d, want %d", mode, rt.name, got, wantDelta)
		}
		return dur, rec.Body.Bytes()
	}

	for _, rt := range routes {
		offRec := call(bOff, rt.method, rt.target, rt.body, "", nil)
		if offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), "unconfigured") {
			t.Fatalf("flag-OFF %s: status = %d %q, want fail-closed 503 unconfigured", rt.name, offRec.Code, offRec.Body.String())
		}
	}
	if got := relayHits.Load(); got != 0 {
		t.Fatalf("flag-OFF core hits = %d, want 0", got)
	}

	// Cold pass (exercises initial driver/Cypher plan warmup separately from warm steady-state).
	for i, rt := range routes {
		durOff, bodyOff := measureOne("before_cold", refBoot, 1, i)
		durOn, bodyOn := measureOne("after_cold", bOn, 0, i)
		beforeCold[i] = durOff
		afterCold[i] = durOn
		assertEcosystemPerfPayload(t, rt.name, hotRepoID, bodyOff, bodyOn)
	}

	// Warm alternating A/B rounds across live Neo4j.
	for round := 0; round < ecoPerfWarmRounds; round++ {
		for i, rt := range routes {
			var durOff, durOn time.Duration
			var bodyOff, bodyOn []byte
			if round%2 == 0 {
				durOff, bodyOff = measureOne("before_warm", refBoot, 1, i)
				durOn, bodyOn = measureOne("after_warm", bOn, 0, i)
			} else {
				durOn, bodyOn = measureOne("after_warm", bOn, 0, i)
				durOff, bodyOff = measureOne("before_warm", refBoot, 1, i)
			}
			beforeWarm[i] = append(beforeWarm[i], durOff)
			afterWarm[i] = append(afterWarm[i], durOn)
			assertEcosystemPerfPayload(t, rt.name, hotRepoID, bodyOff, bodyOn)
		}
	}

	for i, rt := range routes {
		bCold, bMin, bP50, bMax, bMean := (ecoPerfLatencies{cold: beforeCold[i], rounds: beforeWarm[i]}).summary()
		aCold, aMin, aP50, aMax, aMean := (ecoPerfLatencies{cold: afterCold[i], rounds: afterWarm[i]}).summary()
		t.Logf("perf_live route=%s before_cold_ms=%.2f after_cold_ms=%.2f before_p50_ms=%.2f before_min_ms=%.2f before_max_ms=%.2f before_mean_ms=%.2f after_p50_ms=%.2f after_min_ms=%.2f after_max_ms=%.2f after_mean_ms=%.2f delta_p50_ms=%.2f",
			rt.name, bCold, aCold, bP50, bMin, bMax, bMean, aP50, aMin, aMax, aMean, bP50-aP50)
	}
}

func newLiveEcosystemRelayCore(t *testing.T, neoURI, user, pass string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	coreEnv := statusGraphGates(neoURI, user, pass)
	cfg, enabled, err := graphread.LoadConfig(func(k string) string { return coreEnv[k] }, coreEnv[graphBackendEnvVar])
	if err != nil || !enabled {
		t.Fatalf("core graph LoadConfig: enabled=%v err=%v", enabled, err)
	}
	src, err := graphread.OpenSource(cfg)
	if err != nil {
		t.Fatalf("core graph OpenSource: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), poolCloseTimeout)
		defer cancel()
		_ = src.Close(ctx)
	})
	mux, err := buildEcosystemMuxForFlag(os.Getenv, "live-key", src.QueryRunner().ForEcosystemLane(), slog.New(slog.DiscardHandler), "ecosystem")
	if err != nil {
		t.Fatalf("core buildEcosystemMuxForFlag: %v", err)
	}
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func seedEcosystemHighCardinalityGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, runID, hotRepoID string) {
	t.Helper()
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		statusGraphExec(cleanCtx, t, raw, `MATCH (n {perf_run: $runID}) DETACH DELETE n`, map[string]any{"runID": runID})
	})

	baseParams := map[string]any{
		"runID":     runID,
		"repoID":    hotRepoID,
		"depCount":  ecoPerfDepRepos,
		"platCount": ecoPerfPlatforms,
		"wlCount":   ecoPerfWorkloads,
		"instCount": ecoPerfInstances,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (r:Repository {id: $repoID, name: $repoID, evidence_source: 'projector/canonical', perf_run: $runID})
WITH r
UNWIND range(0, $depCount - 1) AS dIdx
CREATE (dep:Repository {id: $runID + '-dep-' + toString(dIdx), name: $runID + '-dep-' + toString(dIdx), evidence_source: 'projector/canonical', perf_run: $runID})
CREATE (r)-[:DEPENDS_ON]->(dep)`, baseParams)

	statusGraphExec(ctx, t, raw, `
MATCH (r:Repository {id: $repoID})
UNWIND range(0, $platCount - 1) AS pIdx
CREATE (p:Platform {id: $runID + '-plat-' + toString(pIdx), name: $runID + '-plat-' + toString(pIdx), perf_run: $runID})
WITH r, collect(p) AS plats
UNWIND range(0, $wlCount - 1) AS wIdx
CREATE (w:Workload {id: $runID + '-wl-' + toString(wIdx), name: $runID + '-wl-' + toString(wIdx), repo_id: $repoID, perf_run: $runID})
CREATE (r)-[:DEFINES]->(w)
WITH plats, collect(w) AS wls
UNWIND range(0, $instCount - 1) AS iIdx
WITH plats[iIdx % size(plats)] AS p, wls[iIdx % size(wls)] AS w, iIdx
CREATE (i:WorkloadInstance {id: $runID + '-inst-' + toString(iIdx), name: $runID + '-inst-' + toString(iIdx), repo_id: $repoID, perf_run: $runID})
CREATE (i)-[:INSTANCE_OF]->(w)
CREATE (i)-[:RUNS_ON]->(p)`, baseParams)

	fileSpecs := make([]map[string]any, 0, ecoPerfFiles)
	fnSeq := 0
	for fIdx := 0; fIdx < ecoPerfFiles; fIdx++ {
		lang := "sql"
		switch {
		case fIdx < 16:
			lang = "go"
		case fIdx < 28:
			lang = "typescript"
		case fIdx < 36:
			lang = "python"
		}
		path := fmt.Sprintf("pkg/mod%02d/file_%02d.%s", fIdx/5, fIdx, lang)
		fns := make([]map[string]any, 0, ecoPerfFnsPerFile)
		for k := 0; k < ecoPerfFnsPerFile; k++ {
			id := fmt.Sprintf("%s-fn-%03d", runID, fnSeq)
			fns = append(fns, map[string]any{
				"id":   id,
				"uid":  "uid:" + id,
				"name": fmt.Sprintf("Func_%03d", fnSeq),
				"line": k*20 + 1,
				"seq":  fnSeq,
			})
			fnSeq++
		}
		fileSpecs = append(fileSpecs, map[string]any{
			"id":   fmt.Sprintf("%s-file-%02d", runID, fIdx),
			"path": path,
			"lang": lang,
			"seq":  fIdx,
			"fns":  fns,
		})
	}
	statusGraphExec(ctx, t, raw, `
MATCH (r:Repository {id: $repoID})
UNWIND $files AS spec
CREATE (f:File {id: spec.id, repo_id: $repoID, relative_path: spec.path, language: spec.lang, seq: spec.seq, perf_run: $runID})
CREATE (r)-[:REPO_CONTAINS]->(f)
WITH f, spec
UNWIND spec.fns AS fnSpec
CREATE (fn:Function {
  id: fnSpec.id, uid: fnSpec.uid, name: fnSpec.name,
  relative_path: spec.path, repo_id: $repoID,
  start_line: fnSpec.line, seq: fnSpec.seq, perf_run: $runID
})
CREATE (f)-[:CONTAINS]->(fn)`, map[string]any{"runID": runID, "repoID": hotRepoID, "files": fileSpecs})

	statusGraphExec(ctx, t, raw, `
MATCH (f:File {perf_run: $runID})
WITH f ORDER BY f.seq
WITH collect(f) AS files
UNWIND range(0, size(files) - 1) AS s
UNWIND range(1, 3) AS off
WITH files[s] AS src, files[(s + off) % size(files)] AS dst
CREATE (src)-[:IMPORTS]->(dst)`, baseParams)

	statusGraphExec(ctx, t, raw, `
MATCH (fn:Function {perf_run: $runID})
WITH fn ORDER BY fn.seq
WITH collect(fn) AS fns
UNWIND range(0, size(fns) - 1) AS s
UNWIND range(1, 10) AS off
WITH fns[s] AS src, fns[(s + off) % size(fns)] AS dst
CREATE (src)-[:CALLS]->(dst)`, baseParams)

	statusGraphExec(ctx, t, raw, `
MATCH (fn:Function {perf_run: $runID})
WITH fn ORDER BY fn.seq
WITH collect(fn) AS fns
UNWIND range(0, 9) AS hub
UNWIND range(11, 30) AS k
WITH fns[(hub + k) % size(fns)] AS src, fns[hub] AS dst
CREATE (src)-[:CALLS]->(dst)`, baseParams)

	for _, relQuery := range []string{
		`MATCH (fn:Function {perf_run: $runID}) WITH fn ORDER BY fn.seq WITH collect(fn) AS fns UNWIND range(0, 47) AS i WITH fns[i] AS a, fns[(i + 1) % size(fns)] AS b CREATE (a)-[:INHERITS]->(b)`,
		`MATCH (fn:Function {perf_run: $runID}) WITH fn ORDER BY fn.seq WITH collect(fn) AS fns UNWIND range(0, 47) AS i WITH fns[i] AS a, fns[(i + 2) % size(fns)] AS b CREATE (a)-[:OVERRIDES]->(b)`,
		`MATCH (fn:Function {perf_run: $runID}) WITH fn ORDER BY fn.seq WITH collect(fn) AS fns UNWIND range(0, size(fns) - 1) AS i WITH fns[i] AS a, fns[(i + 15) % size(fns)] AS b CREATE (a)-[:REFERENCES]->(b)`,
	} {
		statusGraphExec(ctx, t, raw, relQuery, baseParams)
	}
}

func assertEcosystemPerfPayload(t *testing.T, routeName, hotRepoID string, beforeBody, afterBody []byte) {
	t.Helper()
	if string(beforeBody) != string(afterBody) {
		t.Fatalf("%s: before vs after body mismatch:\nbefore=%s\nafter=%s", routeName, beforeBody, afterBody)
	}
	if routeName != "graph_summary_repo_hot_limit100_200" {
		return
	}
	var parsed struct {
		Scope                string           `json:"scope"`
		RepoID               string           `json:"repo_id"`
		HotEntities          []map[string]any `json:"hot_entities"`
		HotEntitiesTruncated bool             `json:"hot_entities_truncated"`
		KeyRelationships     map[string]int   `json:"key_relationships"`
		EcosystemMap         struct {
			FileCount       int      `json:"file_count"`
			WorkloadCount   int      `json:"workload_count"`
			PlatformCount   int      `json:"platform_count"`
			DependencyCount int      `json:"dependency_count"`
			Languages       []string `json:"languages"`
		} `json:"ecosystem_map"`
	}
	if err := json.Unmarshal(afterBody, &parsed); err != nil {
		t.Fatalf("decode repo graph-summary: %v", err)
	}
	if parsed.Scope != "repository" || parsed.RepoID != hotRepoID {
		t.Fatalf("scope/repo_id = %q/%q, want repository/%q", parsed.Scope, parsed.RepoID, hotRepoID)
	}
	if len(parsed.HotEntities) != 100 || !parsed.HotEntitiesTruncated {
		t.Fatalf("hot_entities len=%d truncated=%v, want 100/true", len(parsed.HotEntities), parsed.HotEntitiesTruncated)
	}
	wantRels := map[string]int{
		"CALLS":      ecoPerfBaseCalls + ecoPerfHubCalls,
		"IMPORTS":    ecoPerfImports,
		"INHERITS":   ecoPerfInherits,
		"OVERRIDES":  ecoPerfOverrides,
		"REFERENCES": ecoPerfReferences,
	}
	for k, want := range wantRels {
		if got := parsed.KeyRelationships[k]; got != want {
			t.Fatalf("key_relationships[%q] = %d, want %d", k, got, want)
		}
	}
	if parsed.EcosystemMap.FileCount != ecoPerfFiles ||
		parsed.EcosystemMap.WorkloadCount != ecoPerfWorkloads ||
		parsed.EcosystemMap.PlatformCount != ecoPerfPlatforms ||
		parsed.EcosystemMap.DependencyCount != ecoPerfDepRepos {
		t.Fatalf("ecosystem_map = %+v, want files=%d workloads=%d platforms=%d deps=%d",
			parsed.EcosystemMap, ecoPerfFiles, ecoPerfWorkloads, ecoPerfPlatforms, ecoPerfDepRepos)
	}
	wantLangs := []string{"go", "typescript", "python", "sql"}
	if !slices.Equal(parsed.EcosystemMap.Languages, wantLangs) {
		t.Fatalf("languages = %v, want %v", parsed.EcosystemMap.Languages, wantLangs)
	}
}
