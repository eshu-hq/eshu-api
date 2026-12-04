// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Helpers of TestAdminMutationRepositoryRetirementsLive. The fixture SQL
// below seeds rows and builds roles only; the statements the lane runs
// are core's own, behind the mounted handler. The seed shapes follow
// core's repository_retirements_purge_live_test.go seed at the pinned
// parent, adapted to git default-branch scopes
// (git-repository-scope:repository:r_<hex>) so the handler's catalog
// resolve accepts them.

// rrSeed names the rows one retirements seed planted for one scratch
// repository.
type rrSeed struct {
	repo, scope, gen, relGen string
	workFailed               string
	key                      string
}

// rrSeedRepo plants one scratch repository: a git default-branch scope
// with one active generation, one failed reducer row (the fence
// supersedes it; the scope delete cascades it), content/infra/ref rows
// (explicit leftover deletes), relationship rows (scope-keyed and
// generation-keyed leftover deletes), one security-alert key row (the
// factkeys sidecar prune), and grant rows (the scope-delete cascade),
// all under prefix.
func rrSeedRepo(t *testing.T, db *retireLiveDB, prefix string) rrSeed {
	t.Helper()
	now := time.Now().UTC()
	repo := "repository:r_" + prefix
	scope := "git-repository-scope:" + repo
	gen := scope + ":gen-active"
	relGen := scope + ":gen-rel"
	s := rrSeed{repo: repo, scope: scope, gen: gen, relGen: relGen, workFailed: prefix + "-w-failed", key: prefix + "-key"}
	payload := fmt.Sprintf(`{"repo_id": %q, "name": %q}`, repo, prefix)
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
    observed_at, ingested_at, status, active_generation_id, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $3, $4, $4, 'active', $5, $6::jsonb)`,
		scope, prefix+"-source", repo, now, gen, payload)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'push', $3, $3, 'active', '{}'::jsonb)`, gen, scope, now)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_class, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', 'failed', 3, 'test', 'seeded', $4, $4, '{}'::jsonb)`,
		s.workFailed, scope, gen, now)
	db.exec(t, `INSERT INTO content_files (repo_id, relative_path, content, content_hash, line_count, indexed_at)
VALUES ($1, 'r/main.go', 'package main', 'hash-1', 1, $2)`, repo, now)
	db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name,
    start_line, end_line, source_cache, indexed_at)
VALUES ($1, $2, 'r/main.go', 'func', 'main', 1, 1, '', $3)`, prefix+"-e1", repo, now)
	db.exec(t, `INSERT INTO content_file_references (repo_id, relative_path, reference_kind, reference_value, indexed_at)
VALUES ($1, 'r/main.go', 'import', 'fmt', $2)`, repo, now)
	db.exec(t, `INSERT INTO repository_refs (repo_id, ref_kind, name, head_sha, observed_at, indexed_at)
VALUES ($1, 'branch', 'main', 'sha-1', $2, $2)`, repo, now)
	db.exec(t, `INSERT INTO repository_reindex_requests (scope_id, requested_at)
VALUES ($1, $2)`, scope, now)
	db.exec(t, `INSERT INTO repository_selection_observations (scope_id, selector_id, selector_kind, selector_owner, state,
    state_since, state_cycle_count, evaluated_at, liveness_window_seconds)
VALUES ($1, 'sel-1', 'explicit', 'owner', 'selected', $2, 1, $2, 60)`, scope, now)
	db.exec(t, `INSERT INTO shared_projection_intents (intent_id, projection_domain, partition_key, scope_id, repository_id,
    source_run_id, generation_id, payload, created_at)
VALUES ($1, 'd1', $2, $3, $2, 'run-1', $4, '{}'::jsonb, $5)`, prefix+"-intent", repo, scope, gen, now)
	db.exec(t, `INSERT INTO shared_projection_unroutable_intents (intent_id, projection_domain, partition_key, repository_id,
    scope_id, generation_id, evidence_source, reason, decided_at)
VALUES ($1, 'd1', $2, $2, $3, $4, 'test', 'no-route', $5)`, prefix+"-unroutable", repo, scope, gen, now)
	db.exec(t, `INSERT INTO collector_generation_dead_letters (generation_id, scope_id, collector_kind, source_system, scope_kind,
    partition_key, trigger_kind, failure_class, failure_message, status, first_dead_lettered_at, last_dead_lettered_at, updated_at)
VALUES ($1, $2, 'git', 'git', 'repository', $3, 'push', 'test', 'seeded', 'pending', $4, $4, $4)`, gen, scope, repo, now)
	db.exec(t, `INSERT INTO supply_chain_impact_scope_pass_state (scope_id, fencing_token, partial_evidence, partial_causes,
    partial_since, last_pass_at, updated_at)
VALUES ($1, 1, true, '{evidence_budget}', $2, $3, $3)`, scope, now.Add(-48*time.Hour), now)
	db.exec(t, `INSERT INTO supply_chain_impact_write_admission (scope_id, generation_id, fencing_token, updated_at)
VALUES ($1, $2, 1, $3)`, scope, gen, now)
	db.exec(t, `INSERT INTO relationship_generations (generation_id, scope, run_id, status, created_at, activated_at)
VALUES ($1, $2, 'run-1', 'active', $3, NULL)`, relGen, scope, now)
	db.exec(t, `INSERT INTO relationship_evidence_facts (evidence_id, generation_id, evidence_kind, relationship_type,
    source_repo_id, target_repo_id, source_entity_id, target_entity_id, confidence, rationale, details, observed_at)
VALUES ($1, $2, 'kind', 'type', $3, $3, NULL, NULL, 0.9, 'r', '{}'::jsonb, $4)`, prefix+"-ev", relGen, repo, now)
	db.exec(t, `INSERT INTO relationship_candidates (candidate_id, generation_id, source_repo_id, target_repo_id,
    source_entity_id, target_entity_id, relationship_type, confidence, evidence_count, rationale, details)
VALUES ($1, $2, $3, $3, NULL, NULL, 'type', 0.9, 1, 'r', '{}'::jsonb)`, prefix+"-cand", relGen, repo)
	db.exec(t, `INSERT INTO security_alert_reconciliation_keys (fact_id, scope_id, generation_id, key_kind, key_value)
VALUES ($1, $2, $3, 'kind', 'value')`, prefix+"-fact", scope, gen)
	db.exec(t, `INSERT INTO infra_resource_entities (entity_id, repo_id, scope_id, generation_id, relative_path, label,
    entity_name, updated_at)
VALUES ($1, $2, $3, $4, 'r/main.tf', 'label', 'name', $5)`, prefix+"-infra", repo, scope, gen, now)
	rrSeedGrants(t, db, prefix, repo, scope)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations, fact_work_items`)
	return s
}

// rrSeedGrants writes one row in each of the four scope-FK grant tables
// for the repository, with the tenant/workspace/role parents they
// reference. The grants cascade with the scope delete; the parents
// stay.
func rrSeedGrants(t *testing.T, db *retireLiveDB, prefix, repo, scope string) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO tenants (tenant_id, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, 'active', 'prh', $2, $2)`, prefix+"-t", now)
	db.exec(t, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, $2, 'active', 'prh', $3, $3)`, prefix+"-t", prefix+"-w", now)
	db.exec(t, `INSERT INTO tenant_scope_grants (tenant_id, workspace_id, scope_id, subject_class, grant_source,
    policy_revision_hash, effective_at, created_at, updated_at)
VALUES ($1, $2, $3, 'user', 'test', 'prh', $4, $4, $4)`, prefix+"-t", prefix+"-w", scope, now)
	db.exec(t, `INSERT INTO tenant_repository_grants (tenant_id, workspace_id, repo_id, scope_id, subject_class, grant_source,
    policy_revision_hash, effective_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, 'user', 'test', 'prh', $5, $5, $5)`, prefix+"-t", prefix+"-w", repo, scope, now)
	db.exec(t, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ($1, $2, 'rkh', 'active', 'prh', $3, $3)`, prefix+"-t", prefix+"-r", now)
	db.exec(t, `INSERT INTO identity_role_scope_targets (tenant_id, workspace_id, role_id, scope_id, status, grant_source,
    policy_revision_hash, effective_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, 'active', 'test', 'prh', $5, $5, $5)`, prefix+"-t", prefix+"-w", prefix+"-r", scope, now)
	db.exec(t, `INSERT INTO identity_role_repository_targets (tenant_id, workspace_id, role_id, repo_id, scope_id, status,
    grant_source, policy_revision_hash, effective_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, 'active', 'test', 'prh', $6, $6, $6)`, prefix+"-t", prefix+"-w", prefix+"-r", repo, scope, now)
}

// rrRequest is a retirements body for selectors with the live proof key
// and reason.
func rrRequest(selectors []string, key string) map[string]any {
	return map[string]any{"repositories": selectors, "reason": "live proof", "idempotency_key": key}
}

// rrPost sends a retirements POST through h with the shared key and no
// Idempotency-Key header (the body key is the only key this op reads).
func rrPost(h http.Handler, body any) skipAnswer {
	payload, ok := body.(string)
	if !ok {
		b, _ := json.Marshal(body)
		payload = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, repositoryRetirementsPath, strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := skipAnswer{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal([]byte(a.raw), &a.body)
	return a
}

// rrEntry returns the first retirements entry of the answer.
func rrEntry(t *testing.T, a skipAnswer) map[string]any {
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

// rrEntries returns every retirements entry of the answer.
func rrEntries(t *testing.T, a skipAnswer) []map[string]any {
	t.Helper()
	raw, ok := a.body["retirements"].([]any)
	if !ok || len(raw) == 0 {
		t.Fatalf("answer has no retirements entry: %d %s", a.code, a.raw)
	}
	entries := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("entry is not an object: %v", item)
		}
		entries = append(entries, entry)
	}
	return entries
}

// rrTombstone reads the tombstone row for repo: state, phase, and the
// rows_deleted ledger rendered as text (the ledger is a JSONB merge of
// per-step counts, not a scalar).
func rrTombstone(t *testing.T, db *retireLiveDB, repo string) (state, phase, ledger string) {
	t.Helper()
	if err := db.admin.QueryRow(db.ctx, `SELECT state, phase, rows_deleted::text FROM repository_retirements
WHERE repo_id = $1 AND readmitted_at IS NULL`, repo).Scan(&state, &phase, &ledger); err != nil {
		t.Fatalf("read tombstone for %s: %v", repo, err)
	}
	return state, phase, ledger
}

// rrTombstones counts open plus completed tombstone rows for repo.
func rrTombstones(t *testing.T, db *retireLiveDB, repo string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM repository_retirements WHERE repo_id = $1`, repo)
}

// rrOpenOrComplete counts the rows rrTombstone can read for repo: open
// or completed, never readmitted.
func rrOpenOrComplete(t *testing.T, db *retireLiveDB, repo string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM repository_retirements WHERE repo_id = $1 AND readmitted_at IS NULL`, repo)
}

// rrText runs a superuser single-text query.
func rrText(t *testing.T, db *retireLiveDB, query string, args ...any) string {
	t.Helper()
	var s string
	if err := db.admin.QueryRow(db.ctx, query, args...).Scan(&s); err != nil {
		t.Fatalf("query %.60q: %v", query, err)
	}
	return s
}

// rrLaneEnv is the ON retirements lane environment over the two role
// DSNs, with every other lane and the auth compute flag off.
func rrLaneEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		repositoryRetirementsFlag:              repositoryRetirementsFlagOn,
		retireFlag:                             "",
		repositoryRetirementsWriterDSNEnv:      writerDSN,
		repositoryRetirementsWriterMaxConnsEnv: "",
		repositoryRetirementsAuditDSNEnv:       auditDSN,
		repositoryRetirementsAuditMaxConnsEnv:  "",
		"ESHU_API_AUTH_COMPUTE":                "",
		"ESHU_LOCAL_AUTH":                      "",
		"ESHU_API_ADMIN_READ_DSN":              "",
		"ESHU_API_AUTH_READ_DSN":               "",
	}
}

// repositoryRetirementsFlagOn is the flag value the live proof boots
// the lane with.
const repositoryRetirementsFlagOn = "true"
