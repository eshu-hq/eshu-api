// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// TestCodeownersCombinedLive is the dual-store live proof for
// GET /api/v0/codeowners/ownership (#205): the real binary boot
// (srv.build) with ESHU_API_CODEOWNERS_COMPUTE=true serves from a
// disposable PostgreSQL (a least-privilege role holding ONLY
// codeownersread.Grants) and a disposable Neo4j (seeded
// DECLARES_CODEOWNER edges), with zero core-origin hits. Selected by
// the dual-store live-impact CI job via ^Test.*CombinedLive$ and
// excluded by live-postgres.
func TestCodeownersCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined codeowners proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined codeowners proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestCodeownersCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "co", codeownersread.Grants())
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })
	_, coreHits := countingCore(t)

	suffix := liveHex(t, 4)
	repoA := "co-live-repo-a-" + suffix
	repoB := "co-live-repo-b-" + suffix
	seedCodeownersLivePG(t, db, suffix, repoA, repoB)
	seedCodeownersLiveGraph(ctx, t, raw, repoA, repoB, suffix)

	makeEnv := func(on bool) map[string]string {
		flagVal := ""
		if on {
			flagVal = "true"
		}
		env := map[string]string{
			api.CodeownersComputeEnvVar:    flagVal,
			codeownersread.DSNEnv:          db.roleDSN(role, "auto"),
			codeownersread.MaxConnsEnv:     "",
			api.DocumentationComputeEnvVar: "",
			api.SecretsIAMComputeEnvVar:    "",
			api.IaCComputeEnvVar:           "",
			api.IaCDeadComputeEnvVar:       "",
			findingsread.DSNEnv:            "",
			api.ImpactComputeEnvVar:        "",
			impactread.DSNEnv:              "",
			api.StatusComputeEnvVar:        "",
			statusread.DSNEnv:              "",
			api.SupplyChainComputeEnvVar:   "",
			supplyread.DSNEnv:              "",
			api.DeltaUnionComputeEnvVar:    "",
			"ESHU_API_AUTH_COMPUTE":        "",
			"ESHU_API_ADMIN_READ_DSN":      "",
			"ESHU_API_AUTH_READ_DSN":       "",
			ackFlag:                        "",
			retireFlag:                     "",
			scopedTokensFileEnv:            "",
		}
		for k, v := range statusGraphGates(neoURI, user, pass) {
			env[k] = v
		}
		return env
	}

	getAccept := func(b *boot, target, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer key")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on serves both stores locally with zero core hits", func(t *testing.T) {
		b, logs := bootRetireLane(t, makeEnv(true))
		if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
			!strings.Contains(logs.String(), `"library":true`) {
			t.Fatalf("codeowners boot is not ready; logs:\n%s", logs.String())
		}

		// 1) repo-a: service_catalog manifest owner wins over CODEOWNERS.
		for _, accept := range []string{"", api.EnvelopeMIME} {
			rec := getAccept(b, "/api/v0/codeowners/ownership?repository_id="+repoA, accept)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("repo-a accept=%q = %d %s, want 200", accept, rec.Code, body)
			}
			for _, want := range []string{`"owner_ref":"team-manifest-live"`, `"source":"service_catalog"`, `"count":3`} {
				if !strings.Contains(body, want) {
					t.Errorf("repo-a accept=%q lacks %s: %s", accept, want, body)
				}
			}
		}

		// 2) repo-b: stale/tombstoned PG correlations ignored; catch-all '*' CODEOWNERS rule wins (#12460).
		recB := getAccept(b, "/api/v0/codeowners/ownership?repository_id="+repoB, "")
		if recB.Code != http.StatusOK {
			t.Fatalf("repo-b = %d %s, want 200", recB.Code, recB.Body.String())
		}
		var repoBResp struct {
			Count          int `json:"count"`
			EffectiveOwner struct {
				OwnerRef string `json:"owner_ref"`
				Source   string `json:"source"`
			} `json:"effective_owner"`
			DefaultOwners []string `json:"default_owners"`
		}
		if err := json.Unmarshal(recB.Body.Bytes(), &repoBResp); err != nil {
			t.Fatalf("repo-b decode: %v (body=%s)", err, recB.Body.String())
		}
		wantRepoBOwner := "@org/live-a-" + suffix
		if repoBResp.Count != 3 || repoBResp.EffectiveOwner.OwnerRef != wantRepoBOwner ||
			repoBResp.EffectiveOwner.Source != "codeowners" {
			t.Fatalf("repo-b = %+v (body=%s), want count=3 effective_owner={%q codeowners}",
				repoBResp, recB.Body.String(), wantRepoBOwner)
		}

		// 3) Cursor pagination (3-query keyset path) across repo-a with limit=1.
		recP1 := getAccept(b, "/api/v0/codeowners/ownership?repository_id="+repoA+"&limit=1", "")
		if recP1.Code != http.StatusOK {
			t.Fatalf("page 1 = %d %s", recP1.Code, recP1.Body.String())
		}
		var page1 struct {
			Truncated  bool `json:"truncated"`
			NextCursor *struct {
				AfterOrderIndex int    `json:"after_order_index"`
				AfterPattern    string `json:"after_pattern"`
				AfterRef        string `json:"after_ref"`
			} `json:"next_cursor"`
		}
		if err := json.Unmarshal(recP1.Body.Bytes(), &page1); err != nil || !page1.Truncated || page1.NextCursor == nil {
			t.Fatalf("page 1 decode = %+v err=%v body=%s", page1, err, recP1.Body.String())
		}
		p2Target := fmt.Sprintf("/api/v0/codeowners/ownership?repository_id=%s&limit=2&after_order_index=%d&after_pattern=%s&after_ref=%s",
			url.QueryEscape(repoA), page1.NextCursor.AfterOrderIndex, url.QueryEscape(page1.NextCursor.AfterPattern), url.QueryEscape(page1.NextCursor.AfterRef))
		recP2 := getAccept(b, p2Target, "")
		if recP2.Code != http.StatusOK || !strings.Contains(recP2.Body.String(), `"count":2`) || !strings.Contains(recP2.Body.String(), `"truncated":false`) {
			t.Fatalf("page 2 = %d %s, want count=2 truncated=false", recP2.Code, recP2.Body.String())
		}

		// 4) POST /api/v0/ownership/resolve (#12463) over the exact 13-column
		// least-privilege role (including ingestion_scopes payload/scope_kind
		// catalog lookup via repo slug and batch correlations + Neo4j hydration).
		repoASlug := "org/live-repo-a-" + suffix
		resolvePayload, err := json.Marshal(map[string]any{
			"resources": []string{repoASlug, repoB},
		})
		if err != nil {
			t.Fatalf("marshal resolve request: %v", err)
		}
		resolveReq := httptest.NewRequest(http.MethodPost, "/api/v0/ownership/resolve", bytes.NewReader(resolvePayload))
		resolveReq.Header.Set("Authorization", "Bearer key")
		resolveReq.Header.Set("Content-Type", "application/json")
		resolveRec := httptest.NewRecorder()
		b.handler.ServeHTTP(resolveRec, resolveReq)
		if resolveRec.Code != http.StatusOK {
			t.Fatalf("POST /api/v0/ownership/resolve = %d %s, want 200", resolveRec.Code, resolveRec.Body.String())
		}
		var resolveResp struct {
			Count           int `json:"count"`
			ResolvedCount   int `json:"resolved_count"`
			AmbiguousCount  int `json:"ambiguous_count"`
			UnresolvedCount int `json:"unresolved_count"`
			Results         []struct {
				Selector       string `json:"selector"`
				Status         string `json:"status"`
				RepositoryID   string `json:"repository_id"`
				HasCodeowners  bool   `json:"has_codeowners"`
				EffectiveOwner *struct {
					OwnerRef string `json:"owner_ref"`
					Source   string `json:"source"`
				} `json:"effective_owner"`
			} `json:"results"`
		}
		if err := json.Unmarshal(resolveRec.Body.Bytes(), &resolveResp); err != nil {
			t.Fatalf("decode resolve response: %v (body=%s)", err, resolveRec.Body.String())
		}
		if resolveResp.Count != 2 || resolveResp.ResolvedCount != 2 || resolveResp.AmbiguousCount != 0 || resolveResp.UnresolvedCount != 0 {
			t.Fatalf("resolve summary = %+v (body=%s), want 2/2/0/0", resolveResp, resolveRec.Body.String())
		}
		if resolveResp.Results[0].RepositoryID != repoA || !resolveResp.Results[0].HasCodeowners ||
			resolveResp.Results[0].EffectiveOwner == nil ||
			resolveResp.Results[0].EffectiveOwner.OwnerRef != "team-manifest-live" ||
			resolveResp.Results[0].EffectiveOwner.Source != "service_catalog" {
			t.Fatalf("resolve results[0] = %+v, want %s with service_catalog team-manifest-live", resolveResp.Results[0], repoA)
		}
		if resolveResp.Results[1].RepositoryID != repoB || !resolveResp.Results[1].HasCodeowners ||
			resolveResp.Results[1].EffectiveOwner == nil ||
			resolveResp.Results[1].EffectiveOwner.OwnerRef != wantRepoBOwner ||
			resolveResp.Results[1].EffectiveOwner.Source != "codeowners" {
			t.Fatalf("resolve results[1] = %+v, want %s with codeowners %s", resolveResp.Results[1], repoB, wantRepoBOwner)
		}

		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}

		t.Run("100-selector mixed-batch latency probe", func(t *testing.T) {
			runCodeownersResolveLatencyProbe(ctx, t, b, db, raw, coreHits, suffix)
		})
	})

	t.Run("flag off fails closed locally", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, makeEnv(false))
		rec := getAccept(b, "/api/v0/codeowners/ownership?repository_id="+repoA, "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
			t.Errorf("flag OFF = %d %s, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
		}
		resReq := httptest.NewRequest(http.MethodPost, "/api/v0/ownership/resolve", strings.NewReader(`{"resources":["`+repoA+`"]}`))
		resReq.Header.Set("Authorization", "Bearer key")
		resReq.Header.Set("Content-Type", "application/json")
		resRec := httptest.NewRecorder()
		b.handler.ServeHTTP(resRec, resReq)
		if resRec.Code != http.StatusServiceUnavailable || !strings.Contains(resRec.Body.String(), "unconfigured") {
			t.Errorf("flag OFF POST /api/v0/ownership/resolve = %d %s, want fail-closed 503 unconfigured", resRec.Code, resRec.Body.String())
		}
		if got := coreHits.Load(); got != before {
			t.Errorf("core hits = %d (was %d), want 0", got, before)
		}
	})
}

func seedCodeownersLivePG(t *testing.T, db *retireLiveDB, suffix, repoA, repoB string) {
	t.Helper()
	now := time.Now().UTC()
	scope := "co-live-scope-" + suffix
	activeGen := "co-live-gen-active-" + suffix
	staleGen := "co-live-gen-stale-" + suffix

	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id)
		VALUES ($1, 'service_catalog', 'eshu', $1, 'service_catalog', $1, $2, $2, 'active', NULL)`, scope, now)
	// Seed repository catalog scope rows so ContentReader.ListRepositories /
	// MatchRepositories exercise ingestion_scopes (payload, scope_kind) live.
	repoScopeA := "co-live-repo-scope-a-" + suffix
	repoPayloadA := fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":"org/live-repo-a-%s"}`, repoA, repoA, suffix)
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, payload)
		VALUES ($1, 'repository', 'git', $2, 'git', $1, $3, $3, 'active', $4::jsonb)`,
		repoScopeA, repoA, now, repoPayloadA)
	repoScopeB := "co-live-repo-scope-b-" + suffix
	repoPayloadB := fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":"org/live-repo-b-%s"}`, repoB, repoB, suffix)
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, payload)
		VALUES ($1, 'repository', 'git', $2, 'git', $1, $3, $3, 'active', $4::jsonb)`,
		repoScopeB, repoB, now, repoPayloadB)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'active')`, activeGen, scope, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'superseded')`, staleGen, scope, now.Add(-time.Hour))
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, activeGen, scope)

	insertFact := func(id, gen string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, 'reducer_service_catalog_correlation', $1, 'service_catalog', $1, $4, $4, $5, $6::jsonb, fact_domain_family('reducer_service_catalog_correlation'))`,
			id, scope, gen, now, tombstone, payload)
	}
	// Active exact manifest owner for repoA.
	insertFact("co-corr-a-"+suffix, activeGen, false, fmt.Sprintf(`{"repository_id":%q,"owner_ref":"team-manifest-live","outcome":"exact"}`, repoA))
	// Superseded generation + tombstoned active row for repoB (both must be excluded).
	insertFact("co-corr-b-stale-"+suffix, staleGen, false, fmt.Sprintf(`{"repository_id":%q,"owner_ref":"team-stale-gen","outcome":"exact"}`, repoB))
	insertFact("co-corr-b-tomb-"+suffix, activeGen, true, fmt.Sprintf(`{"repository_id":%q,"owner_ref":"team-tombstoned","outcome":"exact"}`, repoB))
}

func seedCodeownersLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, repoA, repoB, suffix string) {
	t.Helper()
	t1, t2, t3 := "@org/live-a-"+suffix, "@org/live-b-"+suffix, "@org/live-last-a"
	t4 := "@org/live-last-b"
	params := map[string]any{
		"repoA": repoA, "repoB": repoB,
		"t1": t1, "t2": t2, "t3": t3, "t4": t4,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (ra:Repository {id: $repoA}), (rb:Repository {id: $repoB})
CREATE (t1:CodeownerTeam {ref: $t1}), (t2:CodeownerTeam {ref: $t2}), (t3:CodeownerTeam {ref: $t3}), (t4:CodeownerTeam {ref: $t4})
CREATE (ra)-[:DECLARES_CODEOWNER {pattern: '*', source_path: '.github/CODEOWNERS', order_index: 0}]->(t1)
CREATE (ra)-[:DECLARES_CODEOWNER {pattern: '*', source_path: '.github/CODEOWNERS', order_index: 0}]->(t2)
CREATE (ra)-[:DECLARES_CODEOWNER {pattern: '/api/', source_path: '.github/CODEOWNERS', order_index: 2}]->(t2)
CREATE (rb)-[:DECLARES_CODEOWNER {pattern: '*', source_path: 'CODEOWNERS', order_index: 0}]->(t1)
CREATE (rb)-[:DECLARES_CODEOWNER {pattern: '/svc/', source_path: 'CODEOWNERS', order_index: 4}]->(t4)
CREATE (rb)-[:DECLARES_CODEOWNER {pattern: '/svc/', source_path: 'CODEOWNERS', order_index: 4}]->(t3)`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (r:Repository) WHERE r.id IN [$repoA, $repoB] DETACH DELETE r`, params)
		statusGraphExec(context.Background(), t, raw,
			`MATCH (c:CodeownerTeam) WHERE c.ref IN [$t1, $t2, $t3, $t4] DETACH DELETE c`, params)
	})
}
