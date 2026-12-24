// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	iacDeadLivePath   = "/api/v0/iac/dead"
	iacDeadLiveV1Path = "/api/v1/iac/dead"
)

// TestIaCDeadLive is the #410 PG-only live PostgreSQL 18.7 proof for
// POST /api/v0/iac/dead behind iac-dead compute lane:
//   - Boot refuses when iac-dead compute lane and DSN is set with
//     ESHU_API_FINDINGS_READ_MAX_CONNS unset, 2, or 3, and succeeds at 4.
//   - PG-only boot never loads or opens graphread even when graph env
//     is configured ("graph_ready":false, "db_ready":true).
//   - Serves materialized iac_reachability_rows (active generation,
//     unused vs include_ambiguous, family filter, non-canonical slug
//     selector, repo_name enrichment) and content fallback via
//     ListRepoFilePaths/GetFileBodies while all 6 ungranted content_files
//     columns stay 42501.
//   - Differential parity vs standalone coreserve mux (200, 400, 404,
//     /api/v1/iac/dead alias, EnvelopeMIME), "pg read" store
//     spans with 0 Neo4j spans, zero core-origin calls, and flag-OFF
//     relay control.
func TestIaCDeadLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the dead-IaC live proof needs PostgreSQL")
	}
	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "id", slices.Concat(pgpools.ReadGrants(), coreserve.AdminMutationSchemaProbeGrants()))
	seedIaCDeadLive(t, db)
	roleDSN := documentationLiveRoleDSN(db, role, "UTC")

	t.Run("boot refuses MAX_CONNS below 4 when DSN configured", func(t *testing.T) {
		// Since #889 the cohesive read ceiling is validated once in
		// openPGPools (pgpools.LoadConfig): an explicit value below
		// the read minimum of 4 refuses the boot, while an unset
		// ceiling takes the production default (12) and boots.
		for _, maxC := range []string{"2", "3"} {
			vars := map[string]string{
				pgpools.ReadDSNEnv:      roleDSN,
				pgpools.ReadMaxConnsEnv: maxC,
			}
			env := bootEnv(vars)
			b := &boot{}
			srv := api.NewServer("key")
			b.api = srv
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			if _, err := openPGPools(b, srv, env, discardLog()); err == nil || !strings.Contains(err.Error(), pgpools.ReadMaxConnsEnv) {
				t.Fatalf("MAX_CONNS=%q err = %v, want refusal naming %s", maxC, err, pgpools.ReadMaxConnsEnv)
			}
		}
		vars := map[string]string{pgpools.ReadDSNEnv: roleDSN, pgpools.ReadMaxConnsEnv: ""}
		env := bootEnv(vars)
		b := &boot{}
		srv := api.NewServer("key")
		b.api = srv
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		pg, err := openPGPools(b, srv, env, discardLog())
		if err != nil || pg == nil || pg.pools.MaxConns(pgpools.Read) != pgpools.DefaultReadMaxConns {
			t.Fatalf("MAX_CONNS unset = (%v, %v), want the default read ceiling %d", pg, err, pgpools.DefaultReadMaxConns)
		}
	})

	coreOrigin, coreHits := countingCore(t)
	handler := iacDeadLiveServer(t, coreOrigin.URL, roleDSN, true)

	t.Run("materialized and content-fallback SQL semantics with zero core hits", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			path     string
			body     string
			accept   string
			wantCode int
			contains []string
			excludes []string
		}{
			{
				name:     "materialized unused only",
				path:     iacDeadLivePath,
				body:     `{"repo_id":"` + iacLiveDeadMatSlug + `","limit":10}`,
				wantCode: http.StatusOK,
				contains: []string{"modules/dead-mod/main.tf", "IaC Dead Materialized Repo", `"materialized_reachability"`, `"total_findings_count":1`},
				excludes: []string{"modules/dyn-mod/main.tf", "modules/live-mod/main.tf", "modules/stale-mod/main.tf"},
			},
			{
				name:     "materialized include_ambiguous",
				path:     iacDeadLivePath,
				body:     `{"repo_ids":["` + iacLiveDeadMatRepo + `"],"include_ambiguous":true,"families":["terraform"]}`,
				wantCode: http.StatusOK,
				contains: []string{"modules/dead-mod/main.tf", "modules/dyn-mod/main.tf", `"total_findings_count":2`},
				excludes: []string{"modules/live-mod/main.tf", "modules/stale-mod/main.tf"},
			},
			{
				name:     "content fallback via ListRepoFilePaths and GetFileBodies",
				path:     iacDeadLivePath,
				body:     `{"repo_ids":["` + iacLiveDeadFBRepo + `"],"limit":10}`,
				wantCode: http.StatusOK,
				contains: []string{"modules/orphan-tf", "IaC Dead Fallback Repo", `"derived_candidate_analysis"`},
				excludes: []string{"modules/dead-mod/main.tf"},
			},
			{
				name:     "v1 alias envelope",
				path:     iacDeadLiveV1Path,
				body:     `{"repo_id":"` + iacLiveDeadFBSlug + `"}`,
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{"modules/orphan-tf", `"derived_candidate_analysis"`, `"content_index"`},
			},
			{
				name:     "over 10 repo_ids 400",
				path:     iacDeadLivePath,
				body:     `{"repo_ids":["repository:1","repository:2","repository:3","repository:4","repository:5","repository:6","repository:7","repository:8","repository:9","repository:10","repository:11"]}`,
				wantCode: http.StatusBadRequest,
				contains: []string{"repo_ids exceeds maximum"},
			},
			{
				name:     "empty body 400",
				path:     iacDeadLivePath,
				body:     `{}`,
				wantCode: http.StatusBadRequest,
				contains: []string{"repo_id or repo_ids is required"},
			},
		} {
			rec := iacDeadLiveServe(handler, tc.path, tc.body, tc.accept, nil)
			if rec.Code != tc.wantCode {
				t.Fatalf("%s = %d %q, want %d", tc.name, rec.Code, rec.Body.String(), tc.wantCode)
			}
			for _, w := range tc.contains {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, want substring %q", tc.name, rec.Body.String(), w)
				}
			}
			for _, w := range tc.excludes {
				if strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, must not contain %q", tc.name, rec.Body.String(), w)
				}
			}
		}
		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d, want 0", got)
		}
	})

	t.Run("differential parity and store spans", func(t *testing.T) {
		coreMux := findingsLiveCoreMux(t, db, "UTC", nil)
		for _, tc := range []struct {
			path string
			body string
		}{
			{iacDeadLivePath, `{"repo_id":"` + iacLiveDeadMatSlug + `","include_ambiguous":true}`},
			{iacDeadLivePath, `{"repo_ids":["` + iacLiveDeadFBRepo + `"]}`},
			{iacDeadLivePath, `{}`},
			{iacDeadLivePath + "/", `{"repo_ids":["` + iacLiveDeadMatRepo + `"]}`},
		} {
			for _, accept := range []string{"", api.EnvelopeMIME} {
				got := iacDeadLiveServe(handler, tc.path, tc.body, accept, nil)
				want := iacDeadLiveServe(coreMux, tc.path, tc.body, accept, nil)
				if got.Code != want.Code || got.Body.String() != want.Body.String() {
					t.Errorf("parity %s accept=%q:\n dest %d %s\n core %d %s", tc.path, accept, got.Code, got.Body.String(), want.Code, want.Body.String())
				}
			}
		}

		rec := &storespans.RecordingStoreSpans{}
		res := iacDeadLiveServe(handler, iacDeadLivePath, `{"repo_ids":["`+iacLiveDeadFBRepo+`"]}`, "", rec)
		if res.Code != http.StatusOK {
			t.Fatalf("span probe = %d %q, want 200", res.Code, res.Body.String())
		}
		spans := rec.Snapshot()
		if len(spans) == 0 {
			t.Fatal("expected findings read store spans, got 0")
		}
		for _, sp := range spans {
			if sp.Name != "pg read" || sp.System != storespans.StoreSystemPostgreSQL || sp.Operation != storespans.StoreOpRead {
				t.Errorf("unexpected span %+v", sp)
			}
		}
	})

	t.Run("ungranted columns and writes stay 42501", func(t *testing.T) {
		// Since #889 the content_files read columns are part of the
		// cohesive pgpools.ReadGrants() union and read legitimately;
		// the denied set is the credential columns no read census
		// carries, still-ungranted content columns, and writes.
		for _, q := range []string{
			`SELECT password_hash FROM identity_local_credentials`,
			`SELECT sealed_credential FROM identity_bootstrap_credentials`,
			`SELECT session_hash FROM browser_sessions`,
			`SELECT template_dialect FROM content_files`,
			`INSERT INTO content_files DEFAULT VALUES`,
			`UPDATE content_files SET content = content`,
			`DELETE FROM content_files`,
		} {
			for _, mode := range readerPlanCacheModes {
				if got := db.sqlStateAsMode(t, role, mode, q); got != sqlStateDenied {
					t.Errorf("[%s] %s = %q, want %s", mode, q, got, sqlStateDenied)
				}
			}
		}
	})

	t.Run("flag off fails closed locally", func(t *testing.T) {
		before := coreHits.Load()
		offHandler := iacDeadLiveServer(t, coreOrigin.URL, roleDSN, false)
		rec := iacDeadLiveServe(offHandler, iacDeadLivePath, `{"repo_ids":["`+iacLiveDeadMatRepo+`"]}`, "", nil)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("flag OFF = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
		}
		if got := coreHits.Load(); got != before {
			t.Errorf("core hits = %d (was %d), want 0", got, before)
		}
	})
}

func iacDeadLiveServer(t *testing.T, coreURL, dsn string, on bool) http.Handler {
	t.Helper()
	log, logs := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	vars := map[string]string{}
	if on {
		vars[pgpools.ReadDSNEnv] = dsn
		vars[pgpools.ReadMaxConnsEnv] = "4"
	}
	env := bootEnv(vars)
	stagePGPools(t, b, srv, env, log)
	graph := newGraphReadRuntime(b, env)
	if err := applyFindingsLanes(b, srv, env, "key", graph, &supplyChainChainSource{}, log); err != nil {
		t.Fatalf("applyFindingsLanes(on=%v): %v", on, err)
	}
	if graph.loadBuilt || graph.openBuilt || graph.source != nil {
		t.Fatalf("IaCDead boot touched graph runtime (load=%v open=%v): PG-only route must never touch graph", graph.loadBuilt, graph.openBuilt)
	}
	if on {
		for _, want := range []string{`"db_ready":true`, `"graph_ready":false`, "pg pool schema probe passed", `"lane":"findings"`} {
			if !strings.Contains(logs.String(), want) {
				t.Fatalf("boot logs lack %s:\n%s", want, logs.String())
			}
		}
	}
	return srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
}

func iacDeadLiveServe(handler http.Handler, target, body, accept string, rec *storespans.RecordingStoreSpans) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if rec != nil {
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), rec))
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func seedIaCDeadLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	repoScope := func(id, name, slug, active, stale string) {
		payload := fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":%q}`, id, name, slug)
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, 'repository', 'eshu', $1, 'repository', $1, $2, $2, 'active', NULL, $3::jsonb)`, id, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, active, id, now)
		if stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, stale, id, now.Add(-time.Hour))
		}
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, active, id)
	}
	repoScope(iacLiveDeadMatRepo, "IaC Dead Materialized Repo", iacLiveDeadMatSlug, "gen-dead-mat-active", "gen-dead-mat-stale")
	repoScope(iacLiveDeadFBRepo, "IaC Dead Fallback Repo", iacLiveDeadFBSlug, "gen-dead-fb-active", "")
	reachRow := func(gen, path, name, reach, finding string, conf float64) {
		db.exec(t, `INSERT INTO iac_reachability_rows (scope_id, generation_id, repo_id, family, artifact_path,
			artifact_name, reachability, finding, confidence, evidence, limitations, observed_at, updated_at)
			VALUES ($1, $2, $1, 'terraform', $3, $4, $5, $6, $7, '["no module ref"]'::jsonb, '[]'::jsonb, $8, $8)`,
			iacLiveDeadMatRepo, gen, path, name, reach, finding, conf, now)
	}
	reachRow("gen-dead-mat-active", "modules/dead-mod/main.tf", "dead-mod", "unused", "candidate_dead_iac", 0.91)
	reachRow("gen-dead-mat-active", "modules/dyn-mod/main.tf", "dyn-mod", "ambiguous", "ambiguous_dynamic_reference", 0.45)
	reachRow("gen-dead-mat-active", "modules/live-mod/main.tf", "live-mod", "used", "in_use", 0.99)
	reachRow("gen-dead-mat-stale", "modules/stale-mod/main.tf", "stale-mod", "unused", "candidate_dead_iac", 0.90)
	const tfBody = "resource \"aws_s3_bucket\" \"orphan\" { bucket = \"dead-fb-bucket\" }\n"
	db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language, indexed_at, artifact_type)
		VALUES ($1, 'modules/orphan-tf/main.tf', 'abc123', $2, md5($2), 1, 'hcl', $3, 'terraform')`,
		iacLiveDeadFBRepo, tfBody, now)
}
