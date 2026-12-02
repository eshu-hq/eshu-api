// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/impactread"
)

// TestImpactReaderLive is the impact reader lane's least-privilege
// live proof (epic eshu-hq/eshu-api#69 L5 head): a scratch
// database bootstrapped by core at the pinned parent and one
// login role holding only impactread.Grants (plus the schema
// probe rows every reader fixture grants). The role probes
// compatible through the real reader runtime and reads exactly
// its granted columns; every ungranted column, the still-ungranted
// L7 fact tables, and every write shape is 42501. It needs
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
	grants := append(impactread.Grants(), coreserve.AdminMutationSchemaProbeGrants()...)
	role := db.createLoginRole(t, "ir", grants)

	t.Run("runtime probes compatible and serves a reader", func(t *testing.T) {
		log, _ := bootLog()
		srv := api.NewServer("http://core.invalid", "key")
		b := &boot{api: srv}
		env := func(k string) string {
			if k == impactread.DSNEnv {
				return db.roleDSN(role, "auto")
			}
			return ""
		}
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
			`SELECT repo_id, relative_path, content, language, line_count FROM content_files`,
			`SELECT singleton, state FROM content_substring_index_state`,
		}
		denied := []string{
			`SELECT start_byte FROM content_entities`,
			`SELECT indexed_at FROM content_entities`,
			`SELECT artifact_type FROM content_entities`,
			`SELECT entity_id FROM content_entities WHERE indexed_at IS NOT NULL`,
			`SELECT commit_sha FROM content_files`,
			`SELECT content_hash FROM content_files`,
			`SELECT artifact_type FROM content_files`,
			// L7 legs stay ungranted at L5 head (doc.go
			// REQUIRED-at-L7): the fact tables refuse here.
			`SELECT payload FROM fact_records`,
			`SELECT scope_id FROM ingestion_scopes`,
			`SELECT generation_id FROM scope_generations`,
		}
		for table, column := range map[string]string{
			"content_entities": "entity_name", "content_files": "relative_path",
			"content_substring_index_state": "state",
		} {
			denied = append(denied,
				`SELECT * FROM `+table,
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
}
