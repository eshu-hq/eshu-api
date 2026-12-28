// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// TestIaCResourcesCombinedLive is the IaC lane's dual-store live proof
// (eshu-hq/eshu-api#230, #411–#414) on the shared findings harness
// (findings_combined_live_harness_test.go): the real binary build with
// iac compute lane on, a disposable PostgreSQL where the findings
// role holds only pgpools.ReadGrants, and a disposable Neo4j with
// seeded Terraform nodes. The boot probes the role compatible and opens
// the shared graph source, so every statement of the five routes runs
// on the real servers through production code: resources over the read
// model (marker set), over the active-generation CTE (no marker), and
// over the CTE again with a dirty repository, for all three Terraform
// labels, hydrated by the shared graph runner; and the four management
// POSTs over AWS drift facts. Zero core-origin calls flag ON; one
// forward flag OFF. The role is sufficient (every target 200s with the
// right rows), necessary (revoking any one IaC census column turns a
// served target into the fixed 500, including the
// infra_resource_entity_dirty_repos.repo_id grant the NOT EXISTS probe
// needs), and holds no write and no column outside the census. It needs
// both live envs and skips cleanly when either is absent; the
// dual-store live-impact CI job selects it by name and fails on a skip,
// and live-postgres excludes it (no graph there).
func TestIaCResourcesCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined IaC proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined IaC proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestIaCResourcesCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	h := newFindingsCombinedLive(t, base, neoURI)
	seedIaCLive(t, h.db)
	seedIaCLiveGraph(t, h)
	b, logs := h.boot(t, true)
	for _, want := range []string{`"graph_ready":true`, `"db_ready":true`, "pg pool schema probe passed"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("IaC boot lacks %s; logs:\n%s", want, logs.String())
		}
	}
	db, role, handler := h.db, h.role, b.handler

	t.Run("every target serves both stores locally with zero core hits", func(t *testing.T) {
		for _, tc := range iacLiveTargets() {
			rec := iacLiveServe(t, db, handler, tc)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s = %d %q, want 200", tc.name, rec.Code, rec.Body.String())
			}
			for _, w := range tc.contains {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, want it to contain %q", tc.name, rec.Body.String(), w)
				}
			}
			for _, w := range tc.excludes {
				if strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, must not contain %q (wrong store, superseded, tombstoned, or other scope)", tc.name, rec.Body.String(), w)
				}
			}
		}
		if got := h.coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON serves, want 0", got)
		}
	})

	t.Run("dead route 400 validation, v1 alias, and envelope parity with zero core hits", func(t *testing.T) {
		tooMany := `{"repo_ids":["repository:1","repository:2","repository:3","repository:4","repository:5","repository:6","repository:7","repository:8","repository:9","repository:10","repository:11"]}`
		postDead := func(path, body, accept string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer key")
			req.Header.Set("Content-Type", "application/json")
			if accept != "" {
				req.Header.Set("Accept", accept)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec
		}
		for _, tc := range []struct {
			name     string
			path     string
			body     string
			accept   string
			wantCode int
			contains string
		}{
			{"empty body 400", "/api/v0/iac/dead", `{}`, "", http.StatusBadRequest, "repo_id or repo_ids is required"},
			{"over 10 repo_ids 400", "/api/v0/iac/dead", tooMany, "", http.StatusBadRequest, "repo_ids exceeds maximum"},
			{"v1 materialized envelope", "/api/v1/iac/dead", `{"repo_id":"` + iacLiveDeadMatSlug + `","include_ambiguous":true}`, api.EnvelopeMIME, http.StatusOK, `"materialized_reachability"`},
			{"v1 fallback envelope", "/api/v1/iac/dead", `{"repo_ids":["` + iacLiveDeadFBRepo + `"]}`, api.EnvelopeMIME, http.StatusOK, `"derived_candidate_analysis"`},
		} {
			rec := postDead(tc.path, tc.body, tc.accept)
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.contains) {
				t.Errorf("%s = %d %q, want %d containing %q", tc.name, rec.Code, rec.Body.String(), tc.wantCode, tc.contains)
			}
		}
		if got := h.coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after dead validation/v1/envelope serves, want 0", got)
		}
	})

	t.Run("dead route live Neo4j GitOps control-repo discovery and KustomizeOverlay reachability", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/iac/dead", strings.NewReader(`{"repo_id":"`+iacLiveDeadGitOpsTargetRepo+`","families":["kustomize"]}`))
		req.Header.Set("Authorization", "Bearer key")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("live GitOps dead-IaC status = %d %q, want 200", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		for _, want := range []string{
			`"total_findings_count":1`,
			`"artifact":"argocd/orphan/overlays/dev"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("live GitOps dead-IaC body = %s, want %s", body, want)
			}
		}
		for _, absent := range []string{
			"argocd/addons/overlays/prod",
			"argocd/addons/base",
			"argocd/graph-only/overlays/stage",
			"argocd/graph-only/base",
			iacLiveDeadGitOpsControlRepo,
		} {
			if strings.Contains(body, absent) {
				t.Errorf("live GitOps dead-IaC body = %s, must not contain %q", body, absent)
			}
		}
		if got := h.coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after live GitOps dead-IaC serve, want 0", got)
		}
	})

	t.Run("granted columns read and everything else is 42501", func(t *testing.T) {
		granted := []string{
			`SELECT content, relative_path, repo_id FROM content_files`,
			`SELECT artifact_name, artifact_path, confidence, evidence, family, finding, generation_id, limitations, observed_at, reachability, repo_id, scope_id, updated_at FROM iac_reachability_rows`,
			`SELECT data_type, entity_id, entity_name, generation_id, label, provider, relative_path, repo_id, resource_type FROM infra_resource_entities`,
			`SELECT 1 FROM infra_resource_entity_dirty_repos`,
			`SELECT fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system FROM fact_records`,
			`SELECT generation_id, ingested_at, scope_id, status FROM scope_generations`,
			`SELECT active_generation_id, payload, scope_id, scope_kind FROM ingestion_scopes`,
			`SELECT generation_id, status FROM relationship_generations`,
			`SELECT details, generation_id, relationship_type, resolved_id, source_repo_id, target_repo_id FROM resolved_relationships`,
			`SELECT generation_id, line_number, module_name, normalized_source, raw_version, relative_path, repo_id, scope_id, source, source_kind, spec_kind, updated_at, version_major, version_minor, version_patch FROM terraform_module_declarations`,
			`SELECT constraints, generation_id, hash_count, line_number, provider_alias, provider_name, provider_source, raw_version, relative_path, repo_id, scope_id, source_kind, spec_kind, updated_at, version_major, version_minor, version_patch FROM terraform_provider_declarations`,
			`SELECT * FROM iac_reachability_rows`,
		}
		// Since #889 the role holds the cohesive
		// pgpools.ReadGrants() union: environment, marked_at, the
		// content_files read columns, relationship run ids, and
		// the fully granted resolved_relationships (and the
		// two-column dirty-repos table) read legitimately. The
		// denied set is the credential columns no read census
		// carries, still-ungranted infra columns, stars over
		// partially granted tables, and every write shape below.
		denied := []string{
			`SELECT password_hash FROM identity_local_credentials`,
			`SELECT sealed_credential FROM identity_bootstrap_credentials`,
			`SELECT session_hash FROM browser_sessions`,
			`SELECT scope_id FROM infra_resource_entities`,
			`SELECT marker_name FROM infra_resource_entity_backfill_markers`,
			`SELECT completed_at FROM infra_resource_entity_backfill_markers`,
			`SELECT cursor FROM infra_resource_entity_reconcile_cursor`,
			`SELECT * FROM content_files`,
			`SELECT * FROM infra_resource_entities`,
			`SELECT * FROM infra_resource_entity_backfill_markers`,
			`SELECT * FROM relationship_generations`,
		}
		for table, column := range map[string]string{
			"infra_resource_entities":                "entity_name",
			"infra_resource_entity_backfill_markers": "marker_name",
			"infra_resource_entity_dirty_repos":      "repo_id",
			"content_files":                          "content",
			"iac_reachability_rows":                  "artifact_path",
			"relationship_generations":               "status",
			"resolved_relationships":                 "relationship_type",
			"terraform_module_declarations":          "module_name",
			"terraform_provider_declarations":        "provider_name",
		} {
			denied = append(denied,
				`INSERT INTO `+table+` DEFAULT VALUES`,
				`UPDATE `+table+` SET `+column+` = `+column,
				`DELETE FROM `+table,
				`TRUNCATE `+table)
		}
		for _, mode := range readerPlanCacheModes {
			for _, q := range granted {
				if got := db.sqlStateAsMode(t, role, mode, q); got != "" {
					t.Fatalf("[%s] granted read %.60q = %s, want success", mode, q, got)
				}
			}
			for _, q := range denied {
				if got := db.sqlStateAsMode(t, role, mode, q); got != sqlStateDenied {
					t.Errorf("[%s] %s as the reader = %q, want %s", mode, q, got, sqlStateDenied)
				}
			}
		}
	})

	t.Run("the dirty-repos NOT EXISTS needs its column grants", func(t *testing.T) {
		// The readiness gate is a no-column NOT EXISTS over the
		// dirty-repos table: Postgres serves it while the role
		// holds SELECT on any one column. Since #889 the union
		// grants both marked_at and repo_id, so the proof revokes
		// both (denied) and restores them (served).
		const probe = `SELECT 1 FROM infra_resource_entity_dirty_repos`
		db.exec(t, `REVOKE SELECT (repo_id, marked_at) ON TABLE public.infra_resource_entity_dirty_repos FROM `+fmt.Sprintf("%q", role.name))
		got := db.sqlStateAsMode(t, role, "auto", probe)
		db.exec(t, `GRANT SELECT (repo_id, marked_at) ON TABLE public.infra_resource_entity_dirty_repos TO `+fmt.Sprintf("%q", role.name))
		if got != sqlStateDenied {
			t.Fatalf("%s without the dirty-repos grants = %q, want %s", probe, got, sqlStateDenied)
		}
		if got := db.sqlStateAsMode(t, role, "auto", probe); got != "" {
			t.Fatalf("%s with the dirty-repos grants = %q, want success", probe, got)
		}
	})

	t.Run("every IaC census column is necessary", func(t *testing.T) {
		requireIaCColumnNecessity(t, db, role, handler)
	})

	t.Run("unconfigured fails closed locally", func(t *testing.T) {
		before := h.coreHits.Load()
		off, _ := h.boot(t, false)
		for _, tc := range []iacLiveTarget{iacLiveTargets()[0], iacLiveTargets()[len(iacLiveTargets())-1]} {
			rec := iacLiveServe(t, db, off.handler, tc)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
				t.Errorf("flag OFF %s = %d %.300s, want fail-closed 503 unconfigured", tc.name, rec.Code, rec.Body.String())
			}
			if got := h.coreHits.Load(); got != before {
				t.Errorf("core hits = %d (was %d), want 0", got, before)
			}
		}
	})
}
