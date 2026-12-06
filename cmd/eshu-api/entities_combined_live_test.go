// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/entityread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

type entitiesLiveSeed struct {
	suffix      string
	repoID      string
	neoEntityID string
	neoFnName   string
	pgEntityID  string
	pgFnName    string
}

func seedEntitiesLivePG(t *testing.T, db *retireLiveDB, s entitiesLiveSeed) {
	t.Helper()
	now := time.Now().UTC()
	genID := "ent-gen-" + s.suffix

	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id, payload
	) VALUES ($1, 'repository', 'git', $1, 'git', $1, $2, $2, 'active', NULL, $3::jsonb)`,
		s.repoID, now, fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":"org/%s"}`, s.repoID, "repo-"+s.suffix, s.suffix))
	db.exec(t, `INSERT INTO scope_generations (
		scope_id, generation_id, status, trigger_kind, observed_at, ingested_at
	) VALUES ($1, $2, 'active', 'snapshot', $3, $3)`, s.repoID, genID, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, genID, s.repoID)

	db.exec(t, `INSERT INTO content_files (
		repo_id, relative_path, commit_sha, content, content_hash,
		line_count, language, indexed_at, artifact_type
	) VALUES ($1, 'pkg/fallback.go', 'sha-ent-1', 'package pkg\nfunc pgFallbackFn() {}\n', 'hash-ent-1', 2, 'go', $2, 'source')`,
		s.repoID, now)

	db.exec(t, `INSERT INTO content_entities (
		entity_id, repo_id, relative_path, entity_type, entity_name,
		start_line, end_line, language, source_cache, metadata, indexed_at
	) VALUES ($1, $2, 'pkg/fallback.go', 'Function', $3, 2, 2, 'go', 'func pgFallbackFn() {}', '{}'::jsonb, $4)`,
		s.pgEntityID, s.repoID, s.pgFnName, now)
}

func seedEntitiesLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, s entitiesLiveSeed) {
	t.Helper()
	fileUID := "file:" + s.repoID + ":pkg/wire.go"
	statusGraphExec(ctx, t, raw,
		`MERGE (r:Repository {id: $repoID})
		 SET r.uid = $repoID, r.name = $repoName, r.full_name = $repoName
		 MERGE (f:File {uid: $fileUID})
		 SET f.id = $fileUID, f.relative_path = 'pkg/wire.go', f.path = 'pkg/wire.go', f.repo_id = $repoID, f.repository_id = $repoID, f.language = 'go'
		 MERGE (e:Function {uid: $entityID})
		 SET e.id = $entityID, e.name = $fnName, e.relative_path = 'pkg/wire.go', e.repo_id = $repoID, e.repository_id = $repoID, e.start_line = 10, e.end_line = 25, e.language = 'go'
		 MERGE (r)-[:REPO_CONTAINS]->(f)
		 MERGE (f)-[:CONTAINS]->(e)`,
		map[string]any{
			"repoID":   s.repoID,
			"repoName": "org/ent-" + s.suffix,
			"fileUID":  fileUID,
			"entityID": s.neoEntityID,
			"fnName":   s.neoFnName,
		})
}

func verifyEntitiesLivePrivilegeChecks(ctx context.Context, t *testing.T, db *retireLiveDB, role liveRole, readerPool *sql.DB) {
	t.Helper()
	// Verify least privilege refuses ungranted columns/tables with 42501.
	for _, stmt := range []string{
		"SELECT content FROM public.content_files LIMIT 1",
		"SELECT content_lower FROM public.content_files LIMIT 1",
		"SELECT * FROM public.content_files LIMIT 1",
		"SELECT * FROM public.eshu_schema_migrations LIMIT 1",
		"SELECT * FROM public.fact_records LIMIT 1",
	} {
		if _, err := readerPool.ExecContext(ctx, stmt); err == nil {
			t.Fatalf("least-privilege query %q succeeded, want 42501", stmt)
		} else {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Fatalf("query %q err = %v, want SQLSTATE 42501", stmt, err)
			}
		}
	}

	// Revoke one censused column and confirm Probe fails incompatible, then restore.
	db.exec(t, fmt.Sprintf("REVOKE SELECT (source_cache) ON public.content_entities FROM %s", role.name))
	defer db.exec(t, fmt.Sprintf("GRANT SELECT (source_cache) ON public.content_entities TO %s", role.name))
	rep, err := entityread.Probe(ctx, readerPool)
	if err != nil {
		t.Fatalf("Probe after revoke: %v", err)
	}
	if rep.Verdict != entityread.VerdictIncompatible || !slices.Contains(rep.Missing, "content_entities.source_cache") {
		t.Fatalf("Probe after revoke = %+v, want incompatible [content_entities.source_cache]", rep)
	}
}

// TestEntitiesCombinedLive is the dual-store live proof for #220
// (GET /api/v0/entities/{entity_id}/context, covering BOTH the Neo4j
// CALL () anchor and the PG content fallback) and #408
// (POST /api/v0/entities/resolve). Selected by the dual-store live-impact
// CI job via ^Test.*CombinedLive$ and excluded from live-postgres.
func TestEntitiesCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined entities proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined entities proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestEntitiesCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "ent", entityread.Grants())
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
	seed := entitiesLiveSeed{
		suffix:      suffix,
		repoID:      "ent-live-repo-" + suffix,
		neoEntityID: "ent-live-neo-" + suffix,
		neoFnName:   "neoAnchorFn_" + suffix,
		pgEntityID:  "ent-live-pg-" + suffix,
		pgFnName:    "pgFallbackFn_" + suffix,
	}
	seedEntitiesLivePG(t, db, seed)
	seedEntitiesLiveGraph(ctx, t, raw, seed)

	makeEnv := func(on bool) map[string]string {
		flagVal := ""
		if on {
			flagVal = "true"
		}
		env := map[string]string{
			api.EntitiesComputeEnvVar:      flagVal,
			entityread.DSNEnv:              db.roleDSN(role, "auto"),
			entityread.MaxConnsEnv:         "",
			api.ServicesComputeEnvVar:      "",
			servicesread.DSNEnv:            "",
			api.CompareComputeEnvVar:       "",
			compareread.DSNEnv:             "",
			api.CodeownersComputeEnvVar:    "",
			codeownersread.DSNEnv:          "",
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

	refCfg, err := entityread.LoadConfig(func(k string) string {
		if k == entityread.DSNEnv {
			return db.roleDSN(role, "auto")
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ref entityread.LoadConfig: %v", err)
	}
	refDB, err := entityread.Open(refCfg, entityread.OpenOptions{})
	if err != nil {
		t.Fatalf("ref entityread.Open: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	refGraphCfg, refGraphEnabled, err := graphread.LoadConfig(func(k string) string { return statusGraphGates(neoURI, user, pass)[k] }, "neo4j")
	if err != nil || !refGraphEnabled {
		t.Fatalf("ref graphread.LoadConfig: enabled=%v err=%v", refGraphEnabled, err)
	}
	refGraph, err := graphread.OpenSource(refGraphCfg)
	if err != nil {
		t.Fatalf("ref graphread.OpenSource: %v", err)
	}
	t.Cleanup(func() { _ = refGraph.Close(context.Background()) })

	refMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refDB,
		Graph:                     refGraph.QueryRunner().ForEntitiesLane(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    "key",
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}

	doReq := func(h http.Handler, method, target, body, accept string) *httptest.ResponseRecorder {
		var rBody io.Reader
		if body != "" {
			rBody = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rBody)
		req.Header.Set("Authorization", "Bearer key")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on differential parity for #220 (Neo4j CALL () + PG fallback) and #408 with zero core hits", func(t *testing.T) {
		b, logs := bootRetireLane(t, core.URL, makeEnv(true))
		if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
			!strings.Contains(logs.String(), `"library":true`) {
			t.Fatalf("entities boot is not ready; logs:\n%s", logs.String())
		}

		cases := []struct {
			name       string
			method     string
			target     string
			body       string
			accept     string
			wantStatus int
			wantSubstr string
		}{
			{"context neo4j CALL () 200", http.MethodGet, "/api/v0/entities/" + seed.neoEntityID + "/context", "", "", http.StatusOK, seed.neoFnName},
			{"context neo4j v1 envelope", http.MethodGet, "/api/v1/entities/" + seed.neoEntityID + "/context", "", api.EnvelopeMIME, http.StatusOK, seed.neoFnName},
			{"context pg fallback 200", http.MethodGet, "/api/v0/entities/" + seed.pgEntityID + "/context", "", "", http.StatusOK, seed.pgFnName},
			{"context 404 unknown", http.MethodGet, "/api/v0/entities/ent-none-" + suffix + "/context", "", "", http.StatusNotFound, ""},
			{"resolve neo4j 200", http.MethodPost, "/api/v0/entities/resolve", fmt.Sprintf(`{"name":%q,"entity_type":"Function","repo_id":%q}`, seed.neoFnName, seed.repoID), "", http.StatusOK, seed.neoEntityID},
			{"resolve pg content 200", http.MethodPost, "/api/v0/entities/resolve", fmt.Sprintf(`{"name":%q,"repo_id":%q}`, seed.pgFnName, seed.repoID), api.EnvelopeMIME, http.StatusOK, seed.pgEntityID},
			{"resolve bad 400", http.MethodPost, "/api/v0/entities/resolve", `{}`, "", http.StatusBadRequest, ""},
		}

		for _, tc := range cases {
			got := doReq(b.handler, tc.method, tc.target, tc.body, tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := doReq(refMux, tc.method, directTarget, tc.body, tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d; body=%s", tc.name, got.Code, tc.wantStatus, got.Body.String())
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s: differential mismatch:\ngot  (%d): %s\nwant (%d): %s", tc.name, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(got.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body missing %q: %s", tc.name, tc.wantSubstr, got.Body.String())
			}
		}

		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}
	})

	t.Run("least privilege necessity and ungranted column refusal on PG18", func(t *testing.T) {
		verifyEntitiesLivePrivilegeChecks(ctx, t, db, role, refDB)
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, core.URL, makeEnv(false))

		recGet := doReq(b.handler, http.MethodGet, "/api/v0/entities/"+seed.neoEntityID+"/context", "", "")
		if recGet.Code != http.StatusOK || !strings.Contains(recGet.Body.String(), `"relayed":true`) {
			t.Errorf("flag OFF context = %d %s, want core stub relay 200", recGet.Code, recGet.Body.String())
		}
		recPost := doReq(b.handler, http.MethodPost, "/api/v0/entities/resolve", fmt.Sprintf(`{"name":%q}`, seed.neoFnName), "")
		if recPost.Code != http.StatusOK || !strings.Contains(recPost.Body.String(), `"relayed":true`) {
			t.Errorf("flag OFF resolve = %d %s, want core stub relay 200", recPost.Code, recPost.Body.String())
		}
		if got := coreHits.Load(); got != before+2 {
			t.Errorf("core hits = %d (was %d), want +2 forwards", got, before)
		}
	})

	t.Run("high_cardinality_before_after_perf", func(t *testing.T) {
		runEntitiesHighCardinalityLive(t, db, raw, refMux, makeEnv, doReq)
	})
}
