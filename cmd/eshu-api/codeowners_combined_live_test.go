// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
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
	core, coreHits := countingCore(t)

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
			"ESHU_LOCAL_AUTH":              "",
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
		b, logs := bootRetireLane(t, core.URL, makeEnv(true))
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

		// 2) repo-b: stale/tombstoned PG correlations ignored; CODEOWNERS last-match wins.
		recB := getAccept(b, "/api/v0/codeowners/ownership?repository_id="+repoB, "")
		if recB.Code != http.StatusOK || !strings.Contains(recB.Body.String(), `"owner_ref":"@org/live-last-a"`) ||
			!strings.Contains(recB.Body.String(), `"source":"codeowners"`) {
			t.Fatalf("repo-b = %d %s, want codeowners fallback @org/live-last-a", recB.Code, recB.Body.String())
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

		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, core.URL, makeEnv(false))
		rec := getAccept(b, "/api/v0/codeowners/ownership?repository_id="+repoA, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("flag OFF = %d %s, want core stub relay 200", rec.Code, rec.Body.String())
		}
		if got := coreHits.Load(); got != before+1 {
			t.Errorf("core hits = %d (was %d), want +1 forward", got, before)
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
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'active')`, activeGen, scope, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'superseded')`, staleGen, scope, now.Add(-time.Hour))
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, activeGen, scope)

	insertFact := func(id, gen string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload)
			VALUES ($1, $2, $3, 'reducer_service_catalog_correlation', $1, 'service_catalog', $1, $4, $4, $5, $6::jsonb)`,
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
