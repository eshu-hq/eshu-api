// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestEcosystemCombinedLive is the #219 / #407 live Community Neo4j
// proof for GET /api/v0/ecosystem/overview and POST
// /api/v0/ecosystem/graph-summary (zero PostgreSQL). It runs the real
// binary build (srv.build) with ESHU_API_ECOSYSTEM_COMPUTE=1 over a
// throwaway Community Neo4j container, seeds Repository, Workload,
// WorkloadInstance, Platform, File, and Function nodes with CALLS /
// IMPORTS / DEFINES / INSTANCE_OF / RUNS_ON edges, and verifies:
//   - GET /api/v0/ecosystem/overview returns positive counts in plain
//     JSON and envelope Accept, recording graphread.EcosystemSpanName
//     spans with zero core-origin hits
//   - POST /api/v0/ecosystem/graph-summary ecosystem-wide ({}) and
//     repo-scoped ({"repo_id": ..., "limit": 5}) return 200 with hot
//     entities, key_relationships, ecosystem_map, and languages in plain
//     JSON and envelope Accept with zero core-origin hits
//   - flag OFF forwards both routes to core
//   - high-cardinality before/after over live Neo4j measures flag-OFF
//     HTTP relay to real coreserve vs flag-ON local compute (0 core hits)
//     over a fast UNWIND-seeded hot-repo graph (240 functions, 2,600 CALLS)
//
// Selected by the live-impact CI job (^Test.*CombinedLive$ in
// ./cmd/eshu-api/) where ESHU_TEST_NEO4J_URI points at the pinned
// Community Neo4j service container. Skips cleanly when unset.
func TestEcosystemCombinedLive(t *testing.T) {
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: ecosystem live proof needs a live Neo4j container")
	}
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw neo4j driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })

	suffix := liveHex(t, 4)
	repoID := "eco-repo-" + suffix
	params := map[string]any{
		"repoID":  repoID,
		"depID":   "eco-dep-" + suffix,
		"wlID":    "eco-wl-" + suffix,
		"instID":  "eco-inst-" + suffix,
		"platID":  "eco-plat-" + suffix,
		"file1ID": "eco-f1-" + suffix,
		"file2ID": "eco-f2-" + suffix,
		"fn1ID":   "eco-fn1-" + suffix,
		"fn2ID":   "eco-fn2-" + suffix,
		"fn1UID":  "uid:eco-fn1-" + suffix,
		"fn2UID":  "uid:eco-fn2-" + suffix,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (r:Repository {id: $repoID, name: $repoID})
CREATE (dep:Repository {id: $depID, name: $depID})
CREATE (w:Workload {id: $wlID, name: $wlID, repo_id: $repoID})
CREATE (i:WorkloadInstance {id: $instID, name: $instID, repo_id: $repoID})
CREATE (p:Platform {id: $platID, name: $platID})
CREATE (f1:File {id: $file1ID, repo_id: $repoID, relative_path: 'api/server.go', language: 'go'})
CREATE (f2:File {id: $file2ID, repo_id: $repoID, relative_path: 'api/router.go', language: 'go'})
CREATE (fn1:Function {id: $fn1ID, uid: $fn1UID, name: 'Handle', relative_path: 'api/server.go', repo_id: $repoID, start_line: 10})
CREATE (fn2:Function {id: $fn2ID, uid: $fn2UID, name: 'Route', relative_path: 'api/router.go', repo_id: $repoID, start_line: 20})
CREATE (r)-[:DEFINES]->(w)
CREATE (i)-[:INSTANCE_OF]->(w)
CREATE (i)-[:RUNS_ON]->(p)
CREATE (r)-[:DEPENDS_ON]->(dep)
CREATE (r)-[:REPO_CONTAINS]->(f1)
CREATE (r)-[:REPO_CONTAINS]->(f2)
CREATE (f1)-[:IMPORTS]->(f2)
CREATE (f1)-[:CONTAINS]->(fn1)
CREATE (f2)-[:CONTAINS]->(fn2)
CREATE (fn1)-[:CALLS]->(fn2)`, params)
	t.Cleanup(func() {
		statusGraphExec(ctx, t, raw, `MATCH (n) WHERE n.id IN [$repoID, $depID, $wlID, $instID, $platID, $file1ID, $file2ID, $fn1ID, $fn2ID] DETACH DELETE n`, params)
	})

	core, coreHits := countingCore(t)
	buildWithCore := func(t *testing.T, coreURL, flag string) (*boot, *bytes.Buffer) {
		t.Helper()
		for k, v := range statusGraphGates(neoURI, user, pass) {
			t.Setenv(k, v)
		}
		t.Setenv(api.EcosystemComputeEnvVar, flag)
		t.Setenv(api.GraphEntitiesComputeEnvVar, "")
		t.Setenv(api.ImpactComputeEnvVar, "")
		t.Setenv(api.RepositoriesComputeEnvVar, "")
		t.Setenv(api.StatusComputeEnvVar, "")
		t.Setenv(api.DeltaUnionComputeEnvVar, "")
		t.Setenv(api.SecretsIAMComputeEnvVar, "")
		t.Setenv(api.IaCComputeEnvVar, "")
		t.Setenv(api.DocumentationComputeEnvVar, "")
		t.Setenv(api.PackageRegistryComputeEnvVar, "")
		var logs bytes.Buffer
		s := newServer("live-key", slog.New(slog.NewJSONHandler(&logs, nil)))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(flag=%q): %v\nlogs:\n%s", flag, err, logs.String())
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, s.log) })
		return b, &logs
	}
	buildWith := func(t *testing.T, flag string) (*boot, *bytes.Buffer) {
		t.Helper()
		return buildWithCore(t, core.URL, flag)
	}

	call := func(b *boot, method, target, body, accept string, spanRec *storespans.RecordingStoreSpans) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rdr)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if spanRec != nil {
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
		}
		req.Header.Set("Authorization", "Bearer live-key")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on serves live Neo4j with zero core hits", func(t *testing.T) {
		b, logs := buildWith(t, "1")
		if !strings.Contains(logs.String(), `"graph_ready":true`) {
			t.Fatalf("boot not graph_ready; logs:\n%s", logs.String())
		}

		// #219 GET /api/v0/ecosystem/overview
		for _, accept := range []string{"", api.EnvelopeMIME} {
			var spanRec *storespans.RecordingStoreSpans
			if accept == "" {
				spanRec = &storespans.RecordingStoreSpans{}
			}
			rec := call(b, http.MethodGet, "/api/v0/ecosystem/overview", "", accept, spanRec)
			if rec.Code != http.StatusOK {
				t.Fatalf("overview accept=%q = %d %q, want 200", accept, rec.Code, rec.Body.String())
			}
			if accept == "" {
				spans := spanRec.Snapshot()
				if len(spans) != 4 {
					t.Fatalf("overview spans = %d, want 4", len(spans))
				}
				for _, span := range spans {
					if span.System != storespans.StoreSystemNeo4j || span.Operation != storespans.StoreOpRead || span.Name != graphread.EcosystemSpanName {
						t.Errorf("span = %+v, want neo4j read %q", span, graphread.EcosystemSpanName)
					}
				}
				var parsed map[string]int
				if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
					t.Fatalf("decode overview: %v", err)
				}
				if parsed["repo_count"] < 2 || parsed["workload_count"] < 1 || parsed["platform_count"] < 1 || parsed["instance_count"] < 1 {
					t.Fatalf("overview = %+v, want positive seeded counts", parsed)
				}
			} else if !strings.Contains(rec.Body.String(), `"hybrid"`) {
				t.Errorf("overview envelope lacks hybrid truth basis: %s", rec.Body.String())
			}
		}

		// #407 POST /api/v0/ecosystem/graph-summary ecosystem-wide
		ecoRec := call(b, http.MethodPost, "/api/v0/ecosystem/graph-summary", `{}`, "", nil)
		if ecoRec.Code != http.StatusOK || !strings.Contains(ecoRec.Body.String(), `"scope":"ecosystem"`) {
			t.Fatalf("ecosystem graph-summary = %d %q, want 200 ecosystem scope", ecoRec.Code, ecoRec.Body.String())
		}

		// #407 POST /api/v0/ecosystem/graph-summary repo-scoped (plain + envelope)
		repoBody := `{"repo_id":"` + repoID + `","limit":5}`
		for _, accept := range []string{"", api.EnvelopeMIME} {
			var spanRec *storespans.RecordingStoreSpans
			if accept == "" {
				spanRec = &storespans.RecordingStoreSpans{}
			}
			rec := call(b, http.MethodPost, "/api/v0/ecosystem/graph-summary", repoBody, accept, spanRec)
			if rec.Code != http.StatusOK {
				t.Fatalf("repo graph-summary accept=%q = %d %q, want 200", accept, rec.Code, rec.Body.String())
			}
			if accept == "" {
				spans := spanRec.Snapshot()
				if len(spans) != 11 {
					t.Fatalf("repo graph-summary spans = %d, want 11", len(spans))
				}
				for _, span := range spans {
					if span.System != storespans.StoreSystemNeo4j || span.Operation != storespans.StoreOpRead || span.Name != graphread.EcosystemSpanName {
						t.Errorf("span = %+v, want neo4j read %q", span, graphread.EcosystemSpanName)
					}
				}
				if !strings.Contains(rec.Body.String(), `"Handle"`) || !strings.Contains(rec.Body.String(), `"CALLS":1`) || !strings.Contains(rec.Body.String(), `"IMPORTS":1`) || !strings.Contains(rec.Body.String(), `"go"`) {
					t.Errorf("repo graph-summary body = %s, want Handle, CALLS:1, IMPORTS:1, go", rec.Body.String())
				}
			} else if !strings.Contains(rec.Body.String(), `"hybrid"`) {
				t.Errorf("repo graph-summary envelope lacks hybrid truth basis: %s", rec.Body.String())
			}
		}

		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d, want 0", got)
		}
	})

	t.Run("flag off fails closed locally on both routes", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := buildWith(t, "")
		rec1 := call(b, http.MethodGet, "/api/v0/ecosystem/overview", "", "", nil)
		rec2 := call(b, http.MethodPost, "/api/v0/ecosystem/graph-summary", `{}`, "", nil)
		if rec1.Code != http.StatusServiceUnavailable || !strings.Contains(rec1.Body.String(), "unconfigured") {
			t.Errorf("flag OFF overview = %d %q, want fail-closed 503 unconfigured", rec1.Code, rec1.Body.String())
		}
		if rec2.Code != http.StatusServiceUnavailable || !strings.Contains(rec2.Body.String(), "unconfigured") {
			t.Errorf("flag OFF graph-summary = %d %q, want fail-closed 503 unconfigured", rec2.Code, rec2.Body.String())
		}
		if got := coreHits.Load(); got != before {
			t.Errorf("core hits = %d (was %d), want 0", got, before)
		}
	})

	t.Run("high-cardinality before/after over live Neo4j", func(t *testing.T) {
		runEcosystemHighCardinalityLive(t, raw, neoURI, user, pass, buildWithCore, call)
	})
}
