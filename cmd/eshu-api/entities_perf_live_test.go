// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	entPerfRepos           = 6
	entPerfFilesPerRepo    = 4
	entPerfEntitiesPerFile = 5
	entPerfTotalFiles      = entPerfRepos * entPerfFilesPerRepo         // 24
	entPerfTotalEntities   = entPerfTotalFiles * entPerfEntitiesPerFile // 120
	entPerfCallsPerFn      = 4                                          // 480 base CALLS
	entPerfHubCalls        = 15                                         // +15 inbound, +15 outbound on hot anchor
	entPerfImportsPerFile  = 2                                          // 48 IMPORTS
	entPerfWarmupRounds    = 2
	entPerfTimedRounds     = 10
)

type entitiesPerfSeed struct {
	runID          string
	hotRepoID      string
	hotNeoEntityID string
	hotFnName      string
	hotPGEntityID  string
	hotPGFnName    string
	sharedFnName   string
}

type entitiesPerfSummary struct {
	coldMs float64
	minMs  float64
	p50Ms  float64
	maxMs  float64
	meanMs float64
}

func summarizeEntitiesLatencies(cold time.Duration, rounds []time.Duration) entitiesPerfSummary {
	sorted := slices.Clone(rounds)
	slices.Sort(sorted)
	var sum time.Duration
	for _, d := range sorted {
		sum += d
	}
	return entitiesPerfSummary{
		coldMs: float64(cold.Microseconds()) / 1000.0,
		minMs:  float64(sorted[0].Microseconds()) / 1000.0,
		p50Ms:  float64(sorted[len(sorted)/2].Microseconds()) / 1000.0,
		maxMs:  float64(sorted[len(sorted)-1].Microseconds()) / 1000.0,
		meanMs: float64(sum.Microseconds()) / float64(len(sorted)) / 1000.0,
	}
}

func runEntitiesHighCardinalityLive(
	t *testing.T,
	db *retireLiveDB,
	raw neo4j.DriverWithContext,
	refMux http.Handler,
	makeEnv func(on bool) map[string]string,
	doReq func(h http.Handler, method, target, body, accept string) *httptest.ResponseRecorder,
) {
	t.Helper()

	seedCtx, seedCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(seedCancel)

	runID := "ent-perf-" + liveHex(t, 4)
	seed := entitiesPerfSeed{
		runID:          runID,
		hotRepoID:      runID + "-repo-00",
		hotNeoEntityID: runID + "-fn-001",
		hotFnName:      "HotAnchor_" + runID,
		hotPGEntityID:  runID + "-pg-only",
		hotPGFnName:    "PGFallbackAnchor_" + runID,
		sharedFnName:   "SharedDispatch_" + runID,
	}

	seedStart := time.Now()
	seedEntitiesPerfPG(t, db, seed)
	seedEntitiesPerfGraph(seedCtx, t, raw, seed)
	t.Logf("seeded live PG+Neo4j entities fixture in %s: repos=%d files=%d content_entities=%d neo4j_functions=%d calls=%d imports=%d references=%d",
		time.Since(seedStart).Round(time.Millisecond),
		entPerfRepos, entPerfTotalFiles, entPerfTotalEntities+1, entPerfTotalEntities,
		entPerfTotalEntities*entPerfCallsPerFn+2*entPerfHubCalls,
		entPerfTotalFiles*entPerfImportsPerFile,
		entPerfTotalEntities,
	)

	var relayHits atomic.Int64
	relayCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayHits.Add(1)
		refMux.ServeHTTP(w, r)
	}))
	t.Cleanup(relayCore.Close)

	bOff, _ := bootRetireLane(t, makeEnv(false))
	bOn, logsOn := bootRetireLane(t, makeEnv(true))
	refBoot := &boot{handler: relayCore.Config.Handler}
	if !strings.Contains(logsOn.String(), `"graph_ready":true`) ||
		!strings.Contains(logsOn.String(), `"db_ready":true`) ||
		!strings.Contains(logsOn.String(), `"library":true`) {
		t.Fatalf("flag-ON boot not ready; logs:\n%s", logsOn.String())
	}

	routes := []struct {
		name   string
		method string
		target string
		body   string
	}{
		{
			name:   "context_neo4j_hot_200",
			method: http.MethodGet,
			target: "/api/v0/entities/" + seed.hotNeoEntityID + "/context",
		},
		{
			name:   "context_pg_fallback_200",
			method: http.MethodGet,
			target: "/api/v0/entities/" + seed.hotPGEntityID + "/context",
		},
		{
			name:   "resolve_repo_scoped_200",
			method: http.MethodPost,
			target: "/api/v0/entities/resolve",
			body:   fmt.Sprintf(`{"name":%q,"entity_type":"Function","repo_id":%q}`, seed.hotFnName, seed.hotRepoID),
		},
		{
			name:   "resolve_name_first_200",
			method: http.MethodPost,
			target: "/api/v0/entities/resolve",
			body:   fmt.Sprintf(`{"name":%q}`, seed.sharedFnName),
		},
	}

	beforeCold := make([]time.Duration, len(routes))
	afterCold := make([]time.Duration, len(routes))
	beforeWarm := make([][]time.Duration, len(routes))
	afterWarm := make([][]time.Duration, len(routes))
	for i := range routes {
		beforeWarm[i] = make([]time.Duration, 0, entPerfTimedRounds)
		afterWarm[i] = make([]time.Duration, 0, entPerfTimedRounds)
	}

	var beforeTotalHits, afterTotalHits int64
	measureOne := func(mode string, b *boot, wantDelta int64, routeIdx int) (time.Duration, []byte) {
		rt := routes[routeIdx]
		hitsBefore := relayHits.Load()
		start := time.Now()
		rec := doReq(b.handler, rt.method, rt.target, rt.body, "")
		dur := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d %q, want 200", mode, rt.name, rec.Code, rec.Body.String())
		}
		if dur >= api.EntitiesRequestBudget {
			t.Fatalf("%s %s: took %s >= EntitiesRequestBudget %s", mode, rt.name, dur, api.EntitiesRequestBudget)
		}
		delta := relayHits.Load() - hitsBefore
		if delta != wantDelta {
			t.Fatalf("%s %s: core hits delta = %d, want %d", mode, rt.name, delta, wantDelta)
		}
		if wantDelta == 0 {
			afterTotalHits += delta
		} else {
			beforeTotalHits += delta
		}
		return dur, rec.Body.Bytes()
	}

	for _, rt := range routes {
		offRec := doReq(bOff.handler, rt.method, rt.target, rt.body, "")
		if offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), "unconfigured") {
			t.Fatalf("flag-OFF %s: status = %d %q, want fail-closed 503 unconfigured", rt.name, offRec.Code, offRec.Body.String())
		}
	}
	if got := relayHits.Load(); got != 0 {
		t.Fatalf("flag-OFF core hits = %d, want 0", got)
	}

	// Warm-up passes (excluded from warm p50/max; round 0 recorded as cold).
	for w := 0; w < entPerfWarmupRounds; w++ {
		for i, rt := range routes {
			durOff, bodyOff := measureOne("before_warmup", refBoot, 1, i)
			durOn, bodyOn := measureOne("after_warmup", bOn, 0, i)
			if w == 0 {
				beforeCold[i] = durOff
				afterCold[i] = durOn
			}
			assertEntitiesPerfPayload(t, rt.name, seed, bodyOff, bodyOn)
		}
	}

	// Timed alternating A/B warm iterations against the same live PG + Neo4j.
	for round := 0; round < entPerfTimedRounds; round++ {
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
			assertEntitiesPerfPayload(t, rt.name, seed, bodyOff, bodyOn)
		}
	}

	wantBeforeHits := int64(len(routes) * (entPerfWarmupRounds + entPerfTimedRounds))
	if afterTotalHits != 0 || beforeTotalHits != wantBeforeHits {
		t.Fatalf("core hits totals: after=%d (want 0) before=%d (want %d)", afterTotalHits, beforeTotalHits, wantBeforeHits)
	}

	for i, rt := range routes {
		bSum := summarizeEntitiesLatencies(beforeCold[i], beforeWarm[i])
		aSum := summarizeEntitiesLatencies(afterCold[i], afterWarm[i])
		t.Logf("perf_live route=%s before_cold_ms=%.2f after_cold_ms=%.2f before_p50_ms=%.2f before_max_ms=%.2f before_mean_ms=%.2f after_p50_ms=%.2f after_max_ms=%.2f after_mean_ms=%.2f delta_p50_ms=%.2f",
			rt.name, bSum.coldMs, aSum.coldMs,
			bSum.p50Ms, bSum.maxMs, bSum.meanMs,
			aSum.p50Ms, aSum.maxMs, aSum.meanMs,
			bSum.p50Ms-aSum.p50Ms)
	}
}

func seedEntitiesPerfPG(t *testing.T, db *retireLiveDB, seed entitiesPerfSeed) {
	t.Helper()
	now := time.Now().UTC()
	langs := []string{"go", "typescript", "python", "sql"}

	var filePlaceholders []string
	fileArgs := make([]any, 0, entPerfTotalFiles*9)
	var entPlaceholders []string
	entArgs := make([]any, 0, (entPerfTotalEntities+1)*11)

	entSeq := 0
	for rIdx := 0; rIdx < entPerfRepos; rIdx++ {
		repoID := fmt.Sprintf("%s-repo-%02d", seed.runID, rIdx)
		genID := fmt.Sprintf("%s-gen-%02d", seed.runID, rIdx)
		db.exec(t, `INSERT INTO ingestion_scopes (
			scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload
		) VALUES ($1, 'repository', 'git', $1, 'git', $1, $2, $2, 'active', NULL, $3::jsonb)`,
			repoID, now, fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":"org/%s"}`, repoID, repoID, repoID))
		db.exec(t, `INSERT INTO scope_generations (
			scope_id, generation_id, status, trigger_kind, observed_at, ingested_at
		) VALUES ($1, $2, 'active', 'snapshot', $3, $3)`, repoID, genID, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, genID, repoID)

		for fIdx := 0; fIdx < entPerfFilesPerRepo; fIdx++ {
			lang := langs[fIdx%len(langs)]
			relPath := fmt.Sprintf("pkg/mod%02d/file_%02d.%s", rIdx, fIdx, lang)
			base := len(fileArgs) + 1
			filePlaceholders = append(filePlaceholders,
				fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
					base, base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8))
			fileArgs = append(fileArgs,
				repoID, relPath, fmt.Sprintf("sha-%s-%02d", seed.runID, rIdx),
				"package mod\n", fmt.Sprintf("hash-%02d-%02d", rIdx, fIdx),
				50, lang, now, "source")

			for eIdx := 0; eIdx < entPerfEntitiesPerFile; eIdx++ {
				entID := fmt.Sprintf("%s-fn-%03d", seed.runID, entSeq)
				fnName := fmt.Sprintf("PerfFunc_%03d_%s", entSeq, seed.runID)
				if fIdx == 0 && eIdx == 0 {
					fnName = seed.sharedFnName
				} else if entID == seed.hotNeoEntityID {
					fnName = seed.hotFnName
				}
				eBase := len(entArgs) + 1
				entPlaceholders = append(entPlaceholders,
					fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d::jsonb,$%d)",
						eBase, eBase+1, eBase+2, eBase+3, eBase+4, eBase+5, eBase+6, eBase+7, eBase+8, eBase+9, eBase+10))
				entArgs = append(entArgs,
					entID, repoID, relPath, "Function", fnName,
					eIdx*10+1, eIdx*10+8, lang, fmt.Sprintf("func %s() {}", fnName), `{}`, now)
				entSeq++
			}
		}
	}

	// Dedicated PG-only entity (absent from Neo4j) to exercise #220 PG fallback.
	eBase := len(entArgs) + 1
	entPlaceholders = append(entPlaceholders,
		fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d::jsonb,$%d)",
			eBase, eBase+1, eBase+2, eBase+3, eBase+4, eBase+5, eBase+6, eBase+7, eBase+8, eBase+9, eBase+10))
	entArgs = append(entArgs,
		seed.hotPGEntityID, seed.hotRepoID, "pkg/mod00/file_00.go", "Function", seed.hotPGFnName,
		100, 120, "go", fmt.Sprintf("func %s() {}", seed.hotPGFnName), `{}`, now)

	db.exec(t, `INSERT INTO content_files (
		repo_id, relative_path, commit_sha, content, content_hash,
		line_count, language, indexed_at, artifact_type
	) VALUES `+strings.Join(filePlaceholders, ","), fileArgs...)

	db.exec(t, `INSERT INTO content_entities (
		entity_id, repo_id, relative_path, entity_type, entity_name,
		start_line, end_line, language, source_cache, metadata, indexed_at
	) VALUES `+strings.Join(entPlaceholders, ","), entArgs...)
}

func seedEntitiesPerfGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, seed entitiesPerfSeed) {
	t.Helper()
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		statusGraphExec(cleanCtx, t, raw, `MATCH (n {perf_run: $runID}) DETACH DELETE n`, map[string]any{"runID": seed.runID})
	})

	langs := []string{"go", "typescript", "python", "sql"}
	repoSpecs := make([]map[string]any, 0, entPerfRepos)
	entSeq := 0
	fileSeq := 0
	for rIdx := 0; rIdx < entPerfRepos; rIdx++ {
		repoID := fmt.Sprintf("%s-repo-%02d", seed.runID, rIdx)
		files := make([]map[string]any, 0, entPerfFilesPerRepo)
		for fIdx := 0; fIdx < entPerfFilesPerRepo; fIdx++ {
			lang := langs[fIdx%len(langs)]
			relPath := fmt.Sprintf("pkg/mod%02d/file_%02d.%s", rIdx, fIdx, lang)
			fns := make([]map[string]any, 0, entPerfEntitiesPerFile)
			for eIdx := 0; eIdx < entPerfEntitiesPerFile; eIdx++ {
				entID := fmt.Sprintf("%s-fn-%03d", seed.runID, entSeq)
				fnName := fmt.Sprintf("PerfFunc_%03d_%s", entSeq, seed.runID)
				if fIdx == 0 && eIdx == 0 {
					fnName = seed.sharedFnName
				} else if entID == seed.hotNeoEntityID {
					fnName = seed.hotFnName
				}
				fns = append(fns, map[string]any{
					"id":         entID,
					"name":       fnName,
					"start_line": eIdx*10 + 1,
					"end_line":   eIdx*10 + 8,
					"seq":        entSeq,
				})
				entSeq++
			}
			files = append(files, map[string]any{
				"uid":  "file:" + repoID + ":" + relPath,
				"path": relPath,
				"lang": lang,
				"seq":  fileSeq,
				"fns":  fns,
			})
			fileSeq++
		}
		repoSpecs = append(repoSpecs, map[string]any{
			"id":    repoID,
			"name":  "org/" + repoID,
			"files": files,
		})
	}

	statusGraphExec(ctx, t, raw, `
UNWIND $repos AS rSpec
CREATE (r:Repository {id: rSpec.id, uid: rSpec.id, name: rSpec.name, full_name: rSpec.name, perf_run: $runID})
WITH r, rSpec
UNWIND rSpec.files AS fSpec
CREATE (f:File {
  id: fSpec.uid, uid: fSpec.uid, relative_path: fSpec.path, path: fSpec.path,
  repo_id: rSpec.id, repository_id: rSpec.id, language: fSpec.lang, seq: fSpec.seq, perf_run: $runID
})
CREATE (r)-[:REPO_CONTAINS]->(f)
WITH f, rSpec, fSpec
UNWIND fSpec.fns AS fnSpec
CREATE (fn:Function {
  id: fnSpec.id, uid: fnSpec.id, name: fnSpec.name,
  relative_path: fSpec.path, repo_id: rSpec.id, repository_id: rSpec.id,
  start_line: fnSpec.start_line, end_line: fnSpec.end_line,
  language: fSpec.lang, seq: fnSpec.seq, perf_run: $runID
})
CREATE (f)-[:CONTAINS]->(fn)`, map[string]any{"runID": seed.runID, "repos": repoSpecs})

	baseParams := map[string]any{"runID": seed.runID, "hotID": seed.hotNeoEntityID}
	statusGraphExec(ctx, t, raw, `
MATCH (f:File {perf_run: $runID})
WITH f ORDER BY f.seq
WITH collect(f) AS files
UNWIND range(0, size(files) - 1) AS s
UNWIND range(1, 2) AS off
WITH files[s] AS src, files[(s + off) % size(files)] AS dst
CREATE (src)-[:IMPORTS]->(dst)`, baseParams)

	statusGraphExec(ctx, t, raw, `
MATCH (fn:Function {perf_run: $runID})
WITH fn ORDER BY fn.seq
WITH collect(fn) AS fns
UNWIND range(0, size(fns) - 1) AS s
UNWIND range(1, 4) AS off
WITH fns[s] AS src, fns[(s + off) % size(fns)] AS dst
CREATE (src)-[:CALLS]->(dst)`, baseParams)

	statusGraphExec(ctx, t, raw, `
MATCH (hot:Function {id: $hotID, perf_run: $runID})
MATCH (fn:Function {perf_run: $runID})
WHERE fn.id <> $hotID
WITH hot, fn ORDER BY fn.seq
WITH hot, collect(fn) AS others
UNWIND range(0, 14) AS idx
WITH hot, others[idx] AS caller, others[idx + 15] AS callee
CREATE (caller)-[:CALLS]->(hot)
CREATE (hot)-[:CALLS]->(callee)`, baseParams)

	statusGraphExec(ctx, t, raw, `
MATCH (fn:Function {perf_run: $runID})
WITH fn ORDER BY fn.seq
WITH collect(fn) AS fns
UNWIND range(0, size(fns) - 1) AS i
WITH fns[i] AS a, fns[(i + 7) % size(fns)] AS b
CREATE (a)-[:REFERENCES]->(b)`, baseParams)
}

func assertEntitiesPerfPayload(t *testing.T, routeName string, seed entitiesPerfSeed, beforeBody, afterBody []byte) {
	t.Helper()
	if string(beforeBody) != string(afterBody) {
		t.Fatalf("%s: before vs after body mismatch:\nbefore=%s\nafter=%s", routeName, beforeBody, afterBody)
	}
	var obj map[string]any
	if err := json.Unmarshal(afterBody, &obj); err != nil {
		t.Fatalf("%s: decode json: %v (body=%s)", routeName, err, afterBody)
	}
	switch routeName {
	case "context_neo4j_hot_200":
		if !strings.Contains(string(afterBody), seed.hotNeoEntityID) || !strings.Contains(string(afterBody), seed.hotFnName) {
			t.Fatalf("%s: body missing seeded hot entity %q/%q: %s", routeName, seed.hotNeoEntityID, seed.hotFnName, afterBody)
		}
		rels, _ := obj["relationships"].([]any)
		if len(rels) == 0 {
			t.Fatalf("%s: expected non-empty graph relationships for hot entity, got 0: %s", routeName, afterBody)
		}
	case "context_pg_fallback_200":
		if !strings.Contains(string(afterBody), seed.hotPGEntityID) || !strings.Contains(string(afterBody), seed.hotPGFnName) {
			t.Fatalf("%s: body missing PG fallback entity %q/%q: %s", routeName, seed.hotPGEntityID, seed.hotPGFnName, afterBody)
		}
	case "resolve_repo_scoped_200":
		if !strings.Contains(string(afterBody), seed.hotNeoEntityID) || !strings.Contains(string(afterBody), seed.hotRepoID) {
			t.Fatalf("%s: body missing resolved entity %q/%q: %s", routeName, seed.hotNeoEntityID, seed.hotRepoID, afterBody)
		}
	case "resolve_name_first_200":
		if !strings.Contains(string(afterBody), seed.sharedFnName) {
			t.Fatalf("%s: body missing shared entity %q: %s", routeName, seed.sharedFnName, afterBody)
		}
	}
}
