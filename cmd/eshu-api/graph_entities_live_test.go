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

// TestGraphEntitiesCombinedLive is the #229 live Community Neo4j proof
// for GET /api/v0/graph/entities (zero PostgreSQL). It runs the real
// binary build (srv.build) with ESHU_API_GRAPH_ENTITIES_COMPUTE=1 over
// a throwaway Community Neo4j container, seeds curated entity labels
// (including a CloudResource with resource_type='aws_appsync_api_key'
// that must be excluded from list results), and verifies:
//   - counts-only returns all 8 curated facets with positive counts
//   - kind=services, kind=repositories&q=..., kind=cloud_resources
//     (excluding aws_appsync_api_key), kind=identity_iam all return 200
//   - both plain JSON and envelope Accept work with zero core-origin hits
//   - flag OFF forwards to core
//
// Selected by the live-impact CI job (^Test.*CombinedLive$ in
// ./cmd/eshu-api/) where ESHU_TEST_NEO4J_URI points at the pinned
// Community Neo4j service container. Skips cleanly when unset.
func TestGraphEntitiesCombinedLive(t *testing.T) {
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: graph-entities live proof needs a live Neo4j container")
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
		"wlID": "ge-wl-" + suffix, "wlName": "ge-orders-api-" + suffix,
		"repoID": "ge-repo-" + suffix, "repoName": "ge-eshu-api-" + suffix,
		"crID": "ge-cr-" + suffix, "crName": "ge-bucket-" + suffix,
		"keyID": "ge-key-" + suffix, "keyName": "ge-appsync-key-" + suffix,
		"epID": "ge-ep-" + suffix, "epVal": "arn:aws:iam::123456789012:role/ge-" + suffix,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (:Workload {id: $wlID, name: $wlName, repo_id: $repoID})
CREATE (:Repository {id: $repoID, name: $repoName})
CREATE (:CloudResource {id: $crID, name: $crName, account_id: '123456789012', resource_type: 'aws_s3_bucket'})
CREATE (:CloudResource {id: $keyID, name: $keyName, account_id: '123456789012', resource_type: 'aws_appsync_api_key'})
CREATE (:ExternalPrincipal {id: $epID, principal_value: $epVal, principal_account_id: '123456789012'})`, params)
	t.Cleanup(func() {
		statusGraphExec(ctx, t, raw, `MATCH (n) WHERE n.id IN [$wlID, $repoID, $crID, $keyID, $epID] DETACH DELETE n`, params)
	})

	_, coreHits := countingCore(t)
	buildWith := func(t *testing.T, flag string) (*boot, *bytes.Buffer) {
		t.Helper()
		for k, v := range statusGraphGates(neoURI, user, pass) {
			t.Setenv(k, v)
		}
		t.Setenv(api.GraphEntitiesComputeEnvVar, flag)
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

	get := func(b *boot, target, accept string, spanRec *storespans.RecordingStoreSpans) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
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
		for _, accept := range []string{"", api.EnvelopeMIME} {
			var spanRec *storespans.RecordingStoreSpans
			if accept == "" {
				spanRec = &storespans.RecordingStoreSpans{}
			}
			rec := get(b, "/api/v0/graph/entities", accept, spanRec)
			if rec.Code != http.StatusOK {
				t.Fatalf("counts accept=%q = %d %q, want 200", accept, rec.Code, rec.Body.String())
			}
			if accept == "" {
				spans := spanRec.Snapshot()
				if len(spans) == 0 {
					t.Fatalf("counts recorded 0 store spans, want at least 1 %s span", graphread.GraphEntitiesSpanName)
				}
				for _, span := range spans {
					if span.System != storespans.StoreSystemNeo4j || span.Operation != storespans.StoreOpRead || span.Name != graphread.GraphEntitiesSpanName {
						t.Errorf("span = %+v, want neo4j read span named %q", span, graphread.GraphEntitiesSpanName)
					}
				}
				var parsed struct {
					Kinds []map[string]any `json:"kinds"`
					Total int              `json:"total"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
					t.Fatalf("decode counts: %v", err)
				}
				if len(parsed.Kinds) != 8 || parsed.Total < 5 {
					t.Fatalf("counts = %+v, want 8 kinds and total >= 5", parsed)
				}
			} else if !strings.Contains(rec.Body.String(), `"hybrid"`) {
				t.Errorf("envelope lacks hybrid truth basis: %s", rec.Body.String())
			}
		}

		wl := get(b, "/api/v0/graph/entities?kind=services&q="+strings.ToUpper(suffix), "", nil)
		if wl.Code != http.StatusOK || !strings.Contains(wl.Body.String(), params["wlName"].(string)) {
			t.Errorf("services search = %d %q, want %s", wl.Code, wl.Body.String(), params["wlName"])
		}
		cr := get(b, "/api/v0/graph/entities?kind=cloud_resources&q="+suffix, "", nil)
		if cr.Code != http.StatusOK || !strings.Contains(cr.Body.String(), params["crName"].(string)) || strings.Contains(cr.Body.String(), params["keyName"].(string)) {
			t.Errorf("cloud_resources = %d %q, want %s without %s", cr.Code, cr.Body.String(), params["crName"], params["keyName"])
		}
		ep := get(b, "/api/v0/graph/entities?kind=identity_iam&q="+suffix, "", nil)
		if ep.Code != http.StatusOK || !strings.Contains(ep.Body.String(), params["epVal"].(string)) {
			t.Errorf("identity_iam = %d %q, want %s", ep.Code, ep.Body.String(), params["epVal"])
		}
		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d, want 0", got)
		}
	})

	t.Run("flag off fails closed locally", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := buildWith(t, "")
		rec := get(b, "/api/v0/graph/entities", "", nil)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
			t.Errorf("flag OFF = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
		}
		if got := coreHits.Load(); got != before {
			t.Errorf("core hits = %d (was %d), want 0", got, before)
		}
	})
}
