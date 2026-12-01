// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eshu-hq/eshu-api/api"
)

// Helpers of TestAdminMutationDeadLetterLive. The fixture SQL below seeds
// rows and builds roles only; the statements the lane runs are core's own,
// behind the mounted handler. The seed shapes follow core's
// go/internal/core/admin/mutation/replay_fixture_test.go (seedWork) at the
// pinned parent.

// deadLetterUnsafeClass is a failure class core's replay refuses unforced;
// dead-letter has no such refusal, so the unsafe row must move too.
const deadLetterUnsafeClass = "input_invalid"

// deadLetterSeedRows names the rows one deadLetterSeed planted.
type deadLetterSeedRows struct {
	scope, genActive, genStale string
	projDead                   string   // dead-lettered projector row on the active generation
	redFailed                  string   // failed reducer row on the active generation
	redImage                   string   // dead-lettered container_image_identity reducer row
	redPackage                 string   // dead-lettered package_source_correlation reducer row
	projStale                  string   // dead-lettered projector row on a superseded generation (no fence for dead-letter)
	unsafe                     string   // dead-lettered reducer row with an unsafe failure class
	succWorkload               string   // succeeded workload_materialization row (never dead-lettered)
	succSubmodule              string   // succeeded submodule_pin row (never dead-lettered)
	claimed                    string   // claimed workload_materialization row (never dead-lettered)
	xFailed1                   string   // spare failed row for the replay-then-dead-letter cross-op leg
	xFailed2                   string   // spare failed row for the dead-letter-then-replay cross-op leg
	bulk                       []string // extra failed reducer rows on the active generation
}

// deadLetterSeed plants one git scope with an active and a superseded
// generation (the scope's pinned pointer), one row of each dead-letter
// shape above, two spare failed rows for the cross-operation ledger legs,
// and bulk failed reducer rows, all under prefix.
func deadLetterSeed(t *testing.T, db *retireLiveDB, prefix string, bulk int) deadLetterSeedRows {
	t.Helper()
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	s := deadLetterSeedRows{
		scope: prefix + "-scope", genActive: prefix + "-gen", genStale: prefix + "-gen-stale",
		projDead: prefix + "-proj", redFailed: prefix + "-red-failed", redImage: prefix + "-red-image",
		redPackage: prefix + "-red-package", projStale: prefix + "-proj-stale", unsafe: prefix + "-unsafe",
		succWorkload: prefix + "-succ-workload", succSubmodule: prefix + "-succ-submodule",
		claimed: prefix + "-claimed", xFailed1: prefix + "-x1", xFailed2: prefix + "-x2",
	}
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, s.scope, prefix+"-key", now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'superseded', '{}'::jsonb)`, s.genStale, s.scope, past)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, s.genActive, s.scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, s.genActive)
	item := func(id, gen, stage, domain, status string, class any) {
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_class, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, $4, $5, $6, 3, $7, 'boom', $8, $8, '{}'::jsonb)`, id, s.scope, gen, stage, domain, status, class, past)
	}
	item(s.projDead, s.genActive, "projector", "source_local", "dead_letter", "retry_exhausted")
	item(s.redFailed, s.genActive, "reducer", "workload_materialization", "failed", nil)
	item(s.redImage, s.genActive, "reducer", "container_image_identity", "dead_letter", "retry_exhausted")
	item(s.redPackage, s.genActive, "reducer", "package_source_correlation", "dead_letter", "retry_exhausted")
	item(s.projStale, s.genStale, "projector", "source_local", "dead_letter", "retry_exhausted")
	item(s.unsafe, s.genActive, "reducer", "workload_materialization", "dead_letter", deadLetterUnsafeClass)
	item(s.succWorkload, s.genActive, "reducer", "workload_materialization", "succeeded", nil)
	item(s.succSubmodule, s.genActive, "reducer", "submodule_pin", "succeeded", nil)
	item(s.xFailed1, s.genActive, "reducer", "workload_materialization", "failed", nil)
	item(s.xFailed2, s.genActive, "reducer", "workload_materialization", "failed", nil)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, conflict_key, status,
    attempt_count, lease_owner, claim_until, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $1, 'claimed', 1, 'w', $4, $5, $5, '{}'::jsonb)`,
		s.claimed, s.scope, s.genActive, now.Add(time.Hour), past)
	for i := range bulk {
		id := fmt.Sprintf("%s-bulk-%04d", prefix, i)
		item(id, s.genActive, "reducer", "workload_materialization", "failed", "retry_exhausted")
		s.bulk = append(s.bulk, id)
	}
	db.exec(t, `ANALYZE fact_work_items, ingestion_scopes, scope_generations`)
	return s
}

// deadLetterRowState reads one work item as
// "status/failure_class/lease_owner/operator_note/prior_status", the same
// shape core's dead-letter live proof asserts.
func deadLetterRowState(t *testing.T, db *retireLiveDB, id string) string {
	t.Helper()
	return replayText(t, db, `SELECT status || '/' || COALESCE(failure_class, '-') || '/' || COALESCE(lease_owner, '-') || '/' ||
    COALESCE(failure_details::jsonb ->> 'operator_note', '-') || '/' || COALESCE(failure_details::jsonb #>> '{prior_failure,status}', '-')
FROM fact_work_items WHERE work_item_id = $1`, id)
}

// deadLetterCount is the count of a dead-letter answer, or -1. It reads
// the dead-letter "count" field; replayAnswer.count reads replay's
// "replayed_count" and does not apply here.
func deadLetterCount(a replayAnswer) int {
	n, ok := a.body["count"].(float64)
	if !ok {
		return -1
	}
	return int(n)
}

// deadLetterLockDenied fails unless LOCK TABLE fact_work_items IN EXCLUSIVE
// MODE is denied for r: no column privilege satisfies LOCK TABLE. Like
// core's requireLockDenied, it locks inside a transaction; a bare Exec
// answers 25P01 instead of the grant denial.
func deadLetterLockDenied(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	c, err := pgx.Connect(db.ctx, db.dsn(r.name, r.password, map[string]string{"sslmode": "disable"}))
	if err != nil {
		t.Fatalf("connect as %s: %v", r.name, err)
	}
	defer func() { _ = c.Close(db.ctx) }()
	tx, err := c.Begin(db.ctx)
	if err != nil {
		t.Fatalf("begin as %s: %v", r.name, err)
	}
	defer func() { _ = tx.Rollback(db.ctx) }()
	_, err = tx.Exec(db.ctx, `LOCK TABLE fact_work_items IN EXCLUSIVE MODE`)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code != sqlStateDenied {
			t.Fatalf("writer LOCK TABLE fact_work_items = SQLSTATE %q, want %s", pgErr.Code, sqlStateDenied)
		}
		return
	}
	if err != nil {
		t.Fatalf("lock as %s: %v", r.name, err)
	}
	t.Fatal("writer LOCK TABLE fact_work_items succeeded, want a 42501 denial")
}

// deadLetterPost sends body (a JSON-marshalled value, or a raw string) to
// path through h with the shared key and the Idempotency-Key header when
// key is non-empty, and decodes the answer.
func deadLetterPost(h http.Handler, path, key string, body any) replayAnswer {
	payload, ok := body.(string)
	if !ok {
		b, _ := json.Marshal(body)
		payload = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := replayAnswer{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal(rec.Body.Bytes(), &a.body)
	return a
}

// deadLetterLaneEnv is the ON dead-letter lane environment over the two
// role DSNs. Every lane flag is cleared first, so a flag another test set
// in this process never turns a second lane on, and the auth compute flag
// is off.
func deadLetterLaneEnv(writerDSN, auditDSN string) map[string]string {
	env := map[string]string{}
	for _, op := range api.AdminMutationOps() {
		env[api.AdminMutationComputeEnvVar(op)] = ""
	}
	for k, v := range map[string]string{
		deadLetterFlag:              "true",
		deadLetterWriterDSNEnv:      writerDSN,
		deadLetterWriterMaxConnsEnv: "",
		deadLetterAuditDSNEnv:       auditDSN,
		deadLetterAuditMaxConnsEnv:  "",
		"ESHU_API_AUTH_COMPUTE":     "",
		"ESHU_LOCAL_AUTH":           "",
		"ESHU_API_ADMIN_READ_DSN":   "",
		"ESHU_API_AUTH_READ_DSN":    "",
	} {
		env[k] = v
	}
	return env
}
