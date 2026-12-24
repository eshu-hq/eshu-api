// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// TestRepositoriesReaderLive is the repositories reader lane's
// least-privilege live proof (epic eshu-hq/eshu-api#69 wave L0): a
// scratch database bootstrapped by core at the pinned parent and one
// login role holding only repositoriesread.Grants (plus the schema
// probe rows every reader fixture grants). The role probes compatible
// through the real reader runtime and reads exactly its granted
// columns; every ungranted column, every write shape, and the
// never-granted topic-index state is 42501. A revoked column probes
// incompatible and a dropped table probes absent. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster;
// the live-postgres CI job selects it by name and fails on a skip.
func TestRepositoriesReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the repositories reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	grants := append(pgpools.ReadGrants(), coreserve.AdminMutationSchemaProbeGrants()...)
	role := db.createLoginRole(t, "rr", grants)

	t.Run("runtime probes compatible and serves a reader", func(t *testing.T) {
		log, _ := bootLog()
		srv := api.NewServer("key")
		b := &boot{api: srv}
		env := func(k string) string {
			if k == pgpools.ReadDSNEnv {
				return db.roleDSN(role, "auto")
			}
			return ""
		}
		stagePGPools(t, b, srv, env, log)
		rt := newRepositoriesReaderRuntime(b, srv, env, log)
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		reader, missing, err := rt.source()
		if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
			t.Fatalf("source = (%v, %v, %v), want a probed-compatible reader", reader, missing, err)
		}
		// The pinned pool answers as the role on the primary:
		// current_user is the fixture role and the session is
		// not in recovery (the pin refuses a standby at connect
		// before this query could run).
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var user string
		var inRecovery bool
		if err := reader.DB.QueryRowContext(ctx, `SELECT current_user, pg_is_in_recovery()`).Scan(&user, &inRecovery); err != nil {
			t.Fatalf("identity query: %v", err)
		}
		if user != role.name || inRecovery {
			t.Fatalf("session = user %q in_recovery %v, want the reader role on the primary", user, inRecovery)
		}
	})

	t.Run("granted columns read and everything else is 42501", func(t *testing.T) {
		granted := []string{
			`SELECT entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, language, source_cache, metadata FROM content_entities`,
			`SELECT artifact_type, commit_sha, content, content_hash, indexed_at, language, line_count, relative_path, repo_id FROM content_files`,
			`SELECT collector_kind, fact_id, fact_kind, fencing_token, generation_id, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence, source_fact_key, source_record_id, source_system, source_uri, stable_fact_key FROM fact_records`,
			`SELECT generation_id, scope_id, stage, status FROM fact_work_items`,
			`SELECT generation_id_hash, scope_id_hash FROM generation_retention_events`,
			`SELECT active_generation_id, payload, scope_id, scope_kind, source_key FROM ingestion_scopes`,
			`SELECT head_sha, indexed_at, is_default, name, observed_at, ref_kind, repo_id FROM repository_refs`,
			`SELECT phase, readmitted_at, repo_id, retired_at, retirement_id, scope_id, state FROM repository_retirements`,
			`SELECT classified_at, evaluated_at, last_listed_at, liveness_window_seconds, scope_id, selector_id, state, state_cycle_count, state_since, successor_slug, upstream_classification FROM repository_selection_observations`,
			`SELECT generation_id, scope, status FROM relationship_generations`,
			`SELECT confidence, details, evidence_count, generation_id, rationale, relationship_type, resolution_source, resolved_id, source_entity_id, source_repo_id, target_entity_id, target_repo_id FROM resolved_relationships`,
			`SELECT activated_at, delta_baseline_commit_sha, delta_union_base_commit_sha, generation_id, ingested_at, is_delta, observed_at, scope_id, source_commit_sha, status, trigger_kind FROM scope_generations`,
			`SELECT completed_at, generation_id, projection_domain, repository_id FROM shared_projection_intents`,
			`SELECT received_at, ref, repository_full_name, status, target_sha, trigger_id FROM webhook_refresh_triggers`,
		}
		// Since #889 the role holds the cohesive pgpools.ReadGrants()
		// union: repository_retirements and relationship run ids and
		// the substring-index state read legitimately, and
		// fact_records is fully SELECT-granted. The denied set is
		// the credential columns no read census carries, the still-
		// ungranted content columns, and every write shape.
		denied := []string{
			`SELECT start_byte FROM content_entities`,
			`SELECT template_dialect FROM content_files`,
			`SELECT password_hash FROM identity_local_credentials`,
			`SELECT sealed_credential FROM identity_bootstrap_credentials`,
			`SELECT session_hash FROM browser_sessions`,
			`SELECT created_at FROM relationship_generations`,
			`SELECT * FROM relationship_generations`,
			// No SELECT * on resolved_relationships: the role
			// holds every one of its 12 columns, so the star
			// succeeds — only the never-granted writes deny.
			`INSERT INTO relationship_generations DEFAULT VALUES`,
			`UPDATE relationship_generations SET status = status`,
			`DELETE FROM relationship_generations`,
			`TRUNCATE relationship_generations`,
			`INSERT INTO resolved_relationships DEFAULT VALUES`,
			`UPDATE resolved_relationships SET relationship_type = relationship_type`,
			`DELETE FROM resolved_relationships`,
			`TRUNCATE resolved_relationships`,
		}
		for table, column := range map[string]string{
			"content_entities": "entity_name", "content_files": "relative_path",
			"fact_records": "payload",
		} {
			if table != "fact_records" {
				denied = append(denied, `SELECT * FROM `+table)
			}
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

	t.Run("revoked column probes incompatible", func(t *testing.T) {
		short := withoutColumn(grants, "content_files", coreserve.AdminMutationPrivilegeSelect, "content")
		weakRole := db.createLoginRole(t, "rv", short)
		roleDB, err := sql.Open("pgx", db.roleDSN(weakRole, "auto"))
		if err != nil {
			t.Fatalf("open role pool: %v", err)
		}
		t.Cleanup(func() { _ = roleDB.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, err := pgpools.ProbeRead(ctx, roleDB)
		if err != nil || report.Verdict != pgpools.VerdictIncompatible {
			t.Fatalf("Probe = (%v, %v), want incompatible on the revoked column", report, err)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "content_files.content SELECT" {
			t.Fatalf("Missing = %v, want [content_files.content SELECT]", report.Missing)
		}
	})

	// Destructive: runs last. Renaming the table away on the
	// scratch database turns the role's probe absent: the probe
	// resolves the census name through a pg_class join, which no
	// longer matches once the name is gone, while dependent views
	// track the table by OID and keep working, so (unlike DROP TABLE)
	// the rename cannot fail on dependents the full core
	// schema adds after the branch's minimal-schema probe.
	t.Run("dropped table probes absent", func(t *testing.T) {
		db.exec(t, `ALTER TABLE public.fact_records RENAME TO fact_records_absent_probe`)
		roleDB, err := sql.Open("pgx", db.roleDSN(role, "auto"))
		if err != nil {
			t.Fatalf("open role pool: %v", err)
		}
		t.Cleanup(func() { _ = roleDB.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, err := pgpools.ProbeRead(ctx, roleDB)
		if err != nil || report.Verdict != pgpools.VerdictAbsent {
			t.Fatalf("Probe = (%v, %v), want absent on the dropped table", report, err)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table fact_records" {
			t.Fatalf("Missing = %v, want [table fact_records]", report.Missing)
		}
	})
}
