// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"testing"
	"time"
)

// Helpers of TestAdminMutationScopeRetirementsLive. The fixture SQL
// below seeds rows only; the statements the lane runs are core's own,
// behind the mounted handler. The seed shape follows core's
// scope_retirements_live_test.go seed at the pinned parent: a
// standalone oci_registry scope (container_registry_repository), which
// the preview and fence preconditions accept (non-repository scope,
// allowlisted collector kind, no children, no live work, no pending
// generation).

// srSeed names the rows one scope-retirements seed planted for one
// scratch standalone scope.
type srSeed struct {
	scope, gen, key string
}

// srSeedScope plants one standalone collector scope: an oci_registry
// ingestion scope with one active generation and one dead-letter row
// (a preview-count row), all under prefix.
func srSeedScope(t *testing.T, db *retireLiveDB, prefix string) srSeed {
	t.Helper()
	now := time.Now().UTC()
	scope := "oci-registry://ghcr.io/acme/live-" + prefix
	s := srSeed{scope: scope, gen: "gen-" + prefix, key: prefix + "-key"}
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
    observed_at, ingested_at, status, active_generation_id, payload)
VALUES ($1, 'container_registry_repository', 'oci_registry', $1, 'oci_registry', $1, $2, $2, 'active', $3, '{}'::jsonb)`,
		scope, now, s.gen)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'snapshot', $3, $3, 'active', '{}'::jsonb)`, s.gen, scope, now)
	db.exec(t, `INSERT INTO collector_generation_dead_letters (generation_id, scope_id, collector_kind, source_system, scope_kind,
    partition_key, trigger_kind, failure_class, failure_message, status, first_dead_lettered_at, last_dead_lettered_at, updated_at)
VALUES ($1, $2, 'oci_registry', 'oci_registry', 'container_registry_repository', $2, 'snapshot', 'test', 'seeded', 'pending', $3, $3, $3)`,
		s.gen, scope, now)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations`)
	return s
}

// srConfirmed is a confirmed (dry_run=false) scope-retirements body for
// one scope with the live proof reason and key.
func srConfirmed(scope, key string) map[string]any {
	return map[string]any{
		"scope_ids": []string{scope}, "reason": "live proof", "idempotency_key": key,
		"dry_run": false, "confirm_scope_ids": []string{scope},
	}
}

// srPost sends a scope-retirements POST through h with the shared key.
func srPost(h http.Handler, body any) skipAnswer {
	return skipPost(h, scopeRetirementsPath, body)
}

// srEntry returns the first retirements entry of the answer.
func srEntry(t *testing.T, a skipAnswer) map[string]any {
	t.Helper()
	entries, ok := a.body["retirements"].([]any)
	if !ok || len(entries) == 0 {
		t.Fatalf("answer has no retirements entry: %d %s", a.code, a.raw)
	}
	entry, ok := entries[0].(map[string]any)
	if !ok {
		t.Fatalf("entry is not an object: %v", entries[0])
	}
	return entry
}

// srPreviewRows returns the first dry-run preview entry's Postgres
// counts.
func srPreviewRows(t *testing.T, a skipAnswer) map[string]any {
	t.Helper()
	scopes, ok := a.body["scopes"].([]any)
	if !ok || len(scopes) == 0 {
		t.Fatalf("dry-run answer has no scopes entry: %d %s", a.code, a.raw)
	}
	entry, ok := scopes[0].(map[string]any)
	if !ok {
		t.Fatalf("preview entry is not an object: %v", scopes[0])
	}
	rows, ok := entry["postgres_rows"].(map[string]any)
	if !ok {
		t.Fatalf("preview entry has no postgres_rows: %v", entry)
	}
	return rows
}

// srTombstones counts scope_retirements rows for scope.
func srTombstones(t *testing.T, db *retireLiveDB, scope string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM scope_retirements WHERE scope_id = $1`, scope)
}

// srLaneEnv is the ON scope-retirements lane environment over the two
// role DSNs, with every sibling purge lane and the auth compute flag
// off.
func srLaneEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		scopeRetirementsFlag:              "true",
		retireFlag:                        "",
		repositoryRetirementsFlag:         "",
		scopeRetirementsWriterDSNEnv:      writerDSN,
		scopeRetirementsWriterMaxConnsEnv: "",
		scopeRetirementsAuditDSNEnv:       auditDSN,
		scopeRetirementsAuditMaxConnsEnv:  "",
		"ESHU_API_AUTH_COMPUTE":           "",
		"ESHU_API_ADMIN_READ_DSN":         "",
		"ESHU_API_AUTH_READ_DSN":          "",
	}
}
