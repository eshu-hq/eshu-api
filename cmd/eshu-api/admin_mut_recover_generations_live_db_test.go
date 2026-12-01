// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// Helpers of TestAdminMutationRecoverGenerationsLive. The fixture SQL
// below seeds rows only; the statements the lane runs are core's own,
// behind the mounted handler. The seed mirrors refinalizeSeed: the
// recover-generations lane runs the same one-transaction refinalize as
// #328, under a mandatory body idempotency_key on the shared
// admin_replay_requests ledger.

// recoverGenerationsSeedRows names the rows one recoverGenerationsSeed
// planted.
type recoverGenerationsSeedRows struct {
	scope, sourceKey, gen string
	succWorkload          string // succeeded reducer workload_materialization row on the active generation
	failedWorkload        string // failed reducer workload_materialization row on the active generation
	intents               []string
}

// recoverGenerationsSeed plants one git scope with a source key, an active
// generation (the scope's pinned pointer), one succeeded and one failed
// reducer workload_materialization row, and two completed
// repo_dependency intents each with its acceptance row and a readiness
// phase row, all under prefix.
func recoverGenerationsSeed(t *testing.T, db *retireLiveDB, prefix string) recoverGenerationsSeedRows {
	t.Helper()
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	s := recoverGenerationsSeedRows{
		scope: prefix + "-scope", sourceKey: prefix + "-key", gen: prefix + "-gen",
		succWorkload: prefix + "-succ", failedWorkload: prefix + "-failed",
	}
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, s.scope, s.sourceKey, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, s.gen, s.scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, s.gen)
	for _, row := range []struct{ id, status string }{{s.succWorkload, "succeeded"}, {s.failedWorkload, "failed"}} {
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $4, 3, 'boom', $5, $5, '{}'::jsonb)`, row.id, s.scope, s.gen, row.status, past)
	}
	for i := range 2 {
		id, unit, run := fmt.Sprintf("%s-intent-%d", prefix, i), fmt.Sprintf("%s-unit-%d", prefix, i), fmt.Sprintf("%s-run-%d", prefix, i)
		db.exec(t, `INSERT INTO shared_projection_intents (intent_id, projection_domain, partition_key, scope_id, acceptance_unit_id,
    repository_id, source_run_id, generation_id, payload, created_at, completed_at)
VALUES ($1, 'repo_dependency', 'p0', $2, $3, 'repo', $4, $5, '{}'::jsonb, $6, $7)`, id, s.scope, unit, run, s.gen, past, now)
		db.exec(t, `INSERT INTO shared_projection_acceptance (scope_id, acceptance_unit_id, source_run_id, generation_id, accepted_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)`, s.scope, unit, run, s.gen, now)
		db.exec(t, `INSERT INTO graph_projection_phase_state (scope_id, acceptance_unit_id, source_run_id, generation_id, keyspace, phase, committed_at, updated_at)
VALUES ($1, $2, $3, $4, 'deps', 'resolved', $5, $5)`, s.scope, unit, run, s.gen, now)
		s.intents = append(s.intents, id)
	}
	db.exec(t, `ANALYZE fact_work_items, ingestion_scopes, scope_generations, shared_projection_intents,
    shared_projection_acceptance, graph_projection_phase_state`)
	return s
}

// recoverGenerationsWorkState reads one work item's status.
func recoverGenerationsWorkState(t *testing.T, db *retireLiveDB, id string) string {
	t.Helper()
	return replayText(t, db, `SELECT status FROM fact_work_items WHERE work_item_id = $1`, id)
}

// recoverGenerationsNumber is the numeric field of the answer, or -1.
func recoverGenerationsNumber(a replayAnswer, field string) int {
	n, ok := a.body[field].(float64)
	if !ok {
		return -1
	}
	return int(n)
}

// recoverGenerationsRequest is a recover-generations body for scopes with
// the mandatory reason and key.
func recoverGenerationsRequest(key string, scopes ...string) map[string]any {
	return map[string]any{"scope_ids": scopes, "reason": "live proof", "idempotency_key": key}
}

// recoverGenerationsAllScopesRequest is a recover-generations body for a
// whole-deployment rebuild with the mandatory reason and key.
func recoverGenerationsAllScopesRequest(key string) map[string]any {
	return map[string]any{"all_scopes": true, "reason": "live proof", "idempotency_key": key}
}

// recoverGenerationsLaneEnv is the ON recover-generations lane environment
// over the two role DSNs. Every lane flag is cleared first, so a flag
// another test set in this process never turns a second lane on, and the
// auth compute flag is off.
func recoverGenerationsLaneEnv(writerDSN, auditDSN string) map[string]string {
	env := map[string]string{}
	for _, op := range api.AdminMutationOps() {
		env[api.AdminMutationComputeEnvVar(op)] = ""
	}
	for k, v := range map[string]string{
		recoverGenerationsFlag:              "true",
		recoverGenerationsWriterDSNEnv:      writerDSN,
		recoverGenerationsWriterMaxConnsEnv: "",
		recoverGenerationsAuditDSNEnv:       auditDSN,
		recoverGenerationsAuditMaxConnsEnv:  "",
		"ESHU_API_AUTH_COMPUTE":             "",
		"ESHU_LOCAL_AUTH":                   "",
		"ESHU_API_ADMIN_READ_DSN":           "",
		"ESHU_API_AUTH_READ_DSN":            "",
	} {
		env[k] = v
	}
	return env
}
