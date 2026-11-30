// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// Helpers of TestAdminMutationReopenLive. The fixture SQL below seeds rows
// only; the statements the lane runs are core's own, behind the mounted
// handler. The seed shapes follow core's
// go/internal/core/admin/mutation/replay_fixture_test.go (seedWork) at the
// pinned parent.

// reopenSeedRows names the rows one reopenSeed planted.
type reopenSeedRows struct {
	scope, sourceKey, genActive, genStale string
	succWorkload                          string   // succeeded workload_materialization row on the active generation
	succSubmodule                         string   // succeeded submodule_pin row on the active generation
	succStale                             string   // succeeded workload_materialization row on the superseded generation
	claimed                               string   // claimed workload_materialization row (never reopened)
	redFailed                             string   // failed reducer row, the replay lane's target
	intents                               []string // completed repo_dependency intents, one acceptance row each
	bulk                                  []string // extra succeeded workload_materialization rows on the active generation
}

// reopenSeed plants one git scope with a source key, a superseded and an
// active generation (the scope's pinned pointer), the rows above, two
// completed repo_dependency intents each with its acceptance row, and bulk
// succeeded workload_materialization rows, all under prefix.
func reopenSeed(t *testing.T, db *retireLiveDB, prefix string, bulk int) reopenSeedRows {
	t.Helper()
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	s := reopenSeedRows{
		scope: prefix + "-scope", sourceKey: prefix + "-key", genActive: prefix + "-gen", genStale: prefix + "-gen-stale",
		succWorkload: prefix + "-succ-workload", succSubmodule: prefix + "-succ-submodule", succStale: prefix + "-succ-stale",
		claimed: prefix + "-claimed", redFailed: prefix + "-red-failed",
	}
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, s.scope, s.sourceKey, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'superseded', '{}'::jsonb)`, s.genStale, s.scope, past)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, s.genActive, s.scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, s.genActive)
	item := func(id, gen, domain, status string) {
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', $4, $5, 3, 'boom', $6, $6, '{}'::jsonb)`, id, s.scope, gen, domain, status, past)
	}
	item(s.succWorkload, s.genActive, "workload_materialization", "succeeded")
	item(s.succSubmodule, s.genActive, "submodule_pin", "succeeded")
	item(s.succStale, s.genStale, "workload_materialization", "succeeded")
	item(s.redFailed, s.genActive, "workload_materialization", "failed")
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, conflict_key, status,
    attempt_count, lease_owner, claim_until, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $1, 'claimed', 1, 'w', $4, $5, $5, '{}'::jsonb)`,
		s.claimed, s.scope, s.genActive, now.Add(time.Hour), past)
	for i := range 2 {
		id, unit, run := fmt.Sprintf("%s-intent-%d", prefix, i), fmt.Sprintf("%s-unit-%d", prefix, i), fmt.Sprintf("%s-run-%d", prefix, i)
		db.exec(t, `INSERT INTO shared_projection_intents (intent_id, projection_domain, partition_key, scope_id, acceptance_unit_id,
    repository_id, source_run_id, generation_id, payload, created_at, completed_at)
VALUES ($1, 'repo_dependency', 'p0', $2, $3, 'repo', $4, $5, '{}'::jsonb, $6, $7)`, id, s.scope, unit, run, s.genActive, past, now)
		db.exec(t, `INSERT INTO shared_projection_acceptance (scope_id, acceptance_unit_id, source_run_id, generation_id, accepted_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)`, s.scope, unit, run, s.genActive, now)
		s.intents = append(s.intents, id)
	}
	for i := range bulk {
		id := fmt.Sprintf("%s-bulk-%04d", prefix, i)
		item(id, s.genActive, "workload_materialization", "succeeded")
		s.bulk = append(s.bulk, id)
	}
	db.exec(t, `ANALYZE fact_work_items, ingestion_scopes, scope_generations, shared_projection_intents, shared_projection_acceptance`)
	return s
}

// reopenState reads one work item as "status/last_requeue_reason/reopened/attempt_count",
// where last_requeue_reason is "-" when NULL and reopened is whether
// reopened_at is set.
func reopenState(t *testing.T, db *retireLiveDB, id string) string {
	t.Helper()
	return replayText(t, db, `SELECT status || '/' || COALESCE(last_requeue_reason, '-') || '/' ||
    (reopened_at IS NOT NULL)::text || '/' || attempt_count::text FROM fact_work_items WHERE work_item_id = $1`, id)
}

// reopenOpenIntents counts the intents among ids whose completed_at is
// cleared and whose reopened_at is set.
func reopenOpenIntents(t *testing.T, db *retireLiveDB, ids []string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM shared_projection_intents
WHERE intent_id = ANY($1) AND completed_at IS NULL AND reopened_at IS NOT NULL`, ids)
}

// reopenNumber is the numeric field of the answer, or -1.
func reopenNumber(a replayAnswer, field string) int {
	n, ok := a.body[field].(float64)
	if !ok {
		return -1
	}
	return int(n)
}

// reopenRequest is a reopen body for domain and scope with a reason, key,
// and extra fields.
func reopenRequest(key, domain, scope string, extra map[string]any) map[string]any {
	out := map[string]any{"domain": domain, "scope_id": scope, "reason": "live proof", "idempotency_key": key}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// reopenLaneEnv is the ON reopen lane environment over the two role DSNs.
// Every lane flag is cleared first, so a flag another test set in this
// process never turns a second lane on, and the auth compute flag is off.
func reopenLaneEnv(writerDSN, auditDSN string) map[string]string {
	env := map[string]string{}
	for _, op := range api.AdminMutationOps() {
		env[api.AdminMutationComputeEnvVar(op)] = ""
	}
	for k, v := range map[string]string{
		reopenFlag:                "true",
		reopenWriterDSNEnv:        writerDSN,
		reopenWriterMaxConnsEnv:   "",
		replayWriterDSNEnv:        "",
		replayWriterMaxConnsEnv:   "",
		retireAuditDSNEnv:         auditDSN,
		retireAuditMaxConnsEnv:    "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_LOCAL_AUTH":         "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
	} {
		env[k] = v
	}
	return env
}
