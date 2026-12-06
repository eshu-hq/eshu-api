// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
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

// TestRelationshipsCombinedLive is the live Community Neo4j proof for
// POST /api/v0/relationships/catalog (#433) and POST /api/v0/relationships/edges
// (#434) (zero PostgreSQL). It boots the real binary (srv.build) with
// ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE=1 and
// ESHU_API_RELATIONSHIPS_EDGES_COMPUTE=1 over a throwaway Community Neo4j
// container, seeds disposable Repository and Workload DEPENDS_ON edges with
// source_tool and rationale (cleaned up via t.Cleanup), and verifies:
//   - catalog 200 (plain & envelope, /api/v1 alias, Neo4j spans)
//   - edges 200 (plain & envelope, /api/v1 alias, source_tool filter)
//   - edges 400 (unknown verb) and trailing-slash 404 on both routes
//   - zero core-origin HTTP hits (screaming core)
//   - flag-OFF forward control
//
// Selected by the live-impact CI job (^Test.*CombinedLive$ in
// ./cmd/eshu-api/) where ESHU_TEST_NEO4J_URI points at the pinned
// Community Neo4j service container. Skips cleanly when unset.
func TestRelationshipsCombinedLive(t *testing.T) {
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: relationships live proof needs a live Neo4j container")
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
	params := map[string]any{
		"repoA": "rel-repo-a-" + suffix, "repoAName": "rel-orders-repo-" + suffix,
		"repoB": "rel-repo-b-" + suffix, "repoBName": "rel-payments-repo-" + suffix,
		"wlA": "rel-wl-a-" + suffix, "wlAName": "rel-orders-wl-" + suffix,
		"wlB": "rel-wl-b-" + suffix, "wlBName": "rel-payments-wl-" + suffix,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (ra:Repository {id: $repoA, name: $repoAName})
CREATE (rb:Repository {id: $repoB, name: $repoBName})
CREATE (ra)-[:DEPENDS_ON {source_tool: 'terraform', rationale: 'live repo dependency'}]->(rb)
CREATE (wa:Workload {id: $wlA, name: $wlAName})
CREATE (wb:Workload {id: $wlB, name: $wlBName})
CREATE (wa)-[:DEPENDS_ON {source_tool: 'terraform', rationale: 'live workload dependency'}]->(wb)`, params)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		statusGraphExec(cleanCtx, t, raw, `MATCH (n) WHERE n.id IN [$repoA, $repoB, $wlA, $wlB] DETACH DELETE n`, params)
	})

	buildWith := func(t *testing.T, coreURL, flag string) *boot {
		t.Helper()
		for k, v := range statusGraphGates(neoURI, user, pass) {
			t.Setenv(k, v)
		}
		for _, lane := range api.WaveComputeLanes() {
			t.Setenv(api.WaveComputeEnvVar(lane), "")
		}
		t.Setenv(api.RelationshipsCatalogComputeEnvVar, flag)
		t.Setenv(api.RelationshipsEdgesComputeEnvVar, flag)
		t.Setenv(api.ImpactComputeEnvVar, "")
		t.Setenv(api.RepositoriesComputeEnvVar, "")
		t.Setenv(api.StatusComputeEnvVar, "")
		t.Setenv(api.DeltaUnionComputeEnvVar, "")
		t.Setenv(api.SecretsIAMComputeEnvVar, "")
		t.Setenv(api.IaCComputeEnvVar, "")
		t.Setenv(api.DocumentationComputeEnvVar, "")
		t.Setenv(api.PackageRegistryComputeEnvVar, "")
		t.Setenv(api.GraphEntitiesComputeEnvVar, "")
		var logs bytes.Buffer
		s := newServer(coreURL, "live-key", slog.New(slog.NewJSONHandler(&logs, nil)))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(flag=%q): %v\nlogs:\n%s", flag, err, logs.String())
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, s.log) })
		return b
	}

	post := func(b *boot, target, body, accept string, spanRec *storespans.RecordingStoreSpans) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer live-key")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if spanRec != nil {
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on serves live Neo4j with zero core hits", func(t *testing.T) {
		scream := screamingCore(t)
		defer scream.Close()
		b := buildWith(t, scream.URL, "1")

		for _, accept := range []string{"", api.EnvelopeMIME} {
			var spanRec *storespans.RecordingStoreSpans
			if accept == "" {
				spanRec = &storespans.RecordingStoreSpans{}
			}
			rec := post(b, "/api/v0/relationships/catalog", `{}`, accept, spanRec)
			if rec.Code != http.StatusOK {
				t.Fatalf("catalog accept=%q = %d %q, want 200", accept, rec.Code, rec.Body.String())
			}
			if accept == "" {
				spans := spanRec.Snapshot()
				if len(spans) < 23 {
					t.Fatalf("catalog spans = %d, want >= 23", len(spans))
				}
				for _, sp := range spans {
					if sp.System != storespans.StoreSystemNeo4j || sp.Operation != storespans.StoreOpRead || sp.Name != graphread.ImpactSpanName {
						t.Errorf("span = %+v, want neo4j read %q", sp, graphread.ImpactSpanName)
					}
				}
				var parsed struct {
					VerbCount int `json:"verb_count"`
					Verbs     []struct {
						Verb        string         `json:"verb"`
						Count       int            `json:"count"`
						SourceTools map[string]int `json:"source_tools"`
					} `json:"verbs"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
					t.Fatalf("decode catalog: %v", err)
				}
				if parsed.VerbCount != 21 {
					t.Fatalf("verb_count = %d, want 21", parsed.VerbCount)
				}
				var foundDeps bool
				for _, v := range parsed.Verbs {
					if v.Verb == "DEPENDS_ON" && v.Count >= 2 && v.SourceTools["terraform"] >= 1 {
						foundDeps = true
					}
				}
				if !foundDeps {
					t.Fatalf("catalog missing seeded DEPENDS_ON count/source_tools: %s", rec.Body.String())
				}
			} else if !strings.Contains(rec.Body.String(), `"authoritative_graph"`) {
				t.Errorf("catalog envelope missing authoritative_graph truth: %s", rec.Body.String())
			}
		}

		for _, accept := range []string{"", api.EnvelopeMIME} {
			rec := post(b, "/api/v0/relationships/edges", `{"verb":"DEPENDS_ON","source_tool":"terraform","limit":50}`, accept, nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), params["wlAName"].(string)) ||
				!strings.Contains(rec.Body.String(), "live workload dependency") {
				t.Fatalf("edges accept=%q = %d %q, want 200 with seeded edge", accept, rec.Code, rec.Body.String())
			}
		}

		if rec := post(b, "/api/v1/relationships/catalog", `{}`, "", nil); rec.Code != http.StatusOK {
			t.Errorf("v1 catalog = %d %q, want 200", rec.Code, rec.Body.String())
		}
		if rec := post(b, "/api/v1/relationships/edges", `{"verb":"DEPENDS_ON","source_tool":"terraform"}`, "", nil); rec.Code != http.StatusOK {
			t.Errorf("v1 edges = %d %q, want 200", rec.Code, rec.Body.String())
		}
		if rec := post(b, "/api/v0/relationships/edges", `{"verb":"UNKNOWN_VERB"}`, "", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("unknown verb = %d %q, want 400", rec.Code, rec.Body.String())
		}
		for _, target := range []string{"/api/v0/relationships/catalog/", "/api/v0/relationships/edges/"} {
			if rec := post(b, target, `{}`, "", nil); rec.Code != http.StatusNotFound {
				t.Errorf("trailing slash %s = %d %q, want 404", target, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		core, hits := countingCore(t)
		b := buildWith(t, core.URL, "")
		for _, tc := range []struct{ target, body string }{
			{"/api/v0/relationships/catalog", `{}`},
			{"/api/v0/relationships/edges", `{"verb":"DEPENDS_ON"}`},
		} {
			rec := post(b, tc.target, tc.body, "", nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Fatalf("flag OFF %s = %d %q, want relayed 200", tc.target, rec.Code, rec.Body.String())
			}
		}
		if got := hits.Load(); got != 2 {
			t.Fatalf("flag OFF core hits = %d, want 2", got)
		}
	})
}
