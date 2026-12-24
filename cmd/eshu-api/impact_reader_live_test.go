// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// TestImpactReaderLive is the impact reader lane's least-privilege
// live proof (epic eshu-hq/eshu-api#69 L5 head, extended at L7
// for the dual-pin closure): a scratch database bootstrapped by
// core at the pinned parent and one login role holding only
// impactread.Grants (plus the schema probe rows every reader
// fixture grants). The role probes compatible through the real
// reader runtime and reads exactly its granted columns — at L7
// including the fact-table, relationship-table, and file-leg
// rows of the TraceContext/Entity closure (grants.go), and the
// evidence read model's r.* shape over resolved_relationships
// (all twelve columns granted, so its SELECT * succeeds while
// its writes still refuse); every ungranted column and every
// write shape is 42501. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster;
// the live-postgres CI job selects it by name and fails on a
// skip. Live serve parity over shaped content rows rides the
// combined PG+Neo4j lane (census L8), not this proof.
func TestImpactReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the impact reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	grants := append(pgpools.ReadGrants(), coreserve.AdminMutationSchemaProbeGrants()...)
	role := db.createLoginRole(t, "ir", grants)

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
		rt := newImpactReaderRuntime(b, srv, env, log)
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
			`SELECT repo_id, relative_path, commit_sha, content, content_hash, line_count, language, artifact_type FROM content_files`,
			`SELECT repo_id, relative_path, reference_kind, reference_value FROM content_file_references`,
			`SELECT singleton, state FROM content_substring_index_state`,
			// L7 closure rows (grants.go): fact tables, scope
			// catalog, and relationship read models.
			`SELECT fact_id, scope_id, generation_id, fact_kind, is_tombstone, observed_at, payload FROM fact_records`,
			`SELECT scope_id, scope_kind, source_key, source_system, status, active_generation_id, payload FROM ingestion_scopes`,
			`SELECT generation_id, scope_id, status FROM scope_generations`,
			`SELECT generation_id, scope, status FROM relationship_generations`,
			// The evidence read model's CTE selects r.*, so the
			// full twelve-column expansion must succeed.
			`SELECT * FROM resolved_relationships`,
		}
		// Since #889 the role holds the cohesive pgpools.ReadGrants()
		// union: indexed_at, stable keys, collector kinds, scope
		// payloads, and relationship run ids read legitimately, and
		// fact_records is fully SELECT-granted. The denied set is
		// the credential columns no read census carries, the still-
		// ungranted content columns, and every write shape.
		denied := []string{
			`SELECT start_byte FROM content_entities`,
			`SELECT artifact_type FROM content_entities`,
			`SELECT template_dialect FROM content_files`,
			`SELECT indexed_at FROM content_file_references`,
			`SELECT partition_key FROM ingestion_scopes`,
			`SELECT password_hash FROM identity_local_credentials`,
			`SELECT sealed_credential FROM identity_bootstrap_credentials`,
			`SELECT session_hash FROM browser_sessions`,
		}
		for table, column := range map[string]string{
			"content_entities": "entity_name", "content_files": "relative_path",
			"content_file_references": "reference_value", "fact_records": "fact_kind",
			"ingestion_scopes": "scope_kind", "scope_generations": "status",
			"relationship_generations":      "status",
			"content_substring_index_state": "state",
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
		// resolved_relationships is fully SELECT-granted (the
		// r.* CTE), so only its writes join the denied set.
		denied = append(denied,
			`INSERT INTO resolved_relationships DEFAULT VALUES`,
			`UPDATE resolved_relationships SET rationale = rationale`,
			`DELETE FROM resolved_relationships`,
			`TRUNCATE resolved_relationships`)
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
}
