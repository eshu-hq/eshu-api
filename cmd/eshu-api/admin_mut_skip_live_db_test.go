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

// Helpers of TestAdminMutationSkipLive. The fixture SQL below seeds rows
// and builds roles only; the statements the lane runs are core's own,
// behind the mounted handler. The seed shapes follow core's skip
// skip_live_test.go and header_key_fixture_test.go at the pinned parent.

// skipSeedRows names the rows one skip seed planted.
type skipSeedRows struct {
	scope, sourceKey, genActive, genStale string
	failedRed                             string   // failed reducer row on the active generation
	pendingImage                          string   // pending container_image_identity row
	retryingPackage                       string   // retrying package_source_correlation row
	pendingWorkload                       string   // pending workload_materialization row
	claimed                               string   // claimed reducer row (never skipped)
	succeeded                             string   // succeeded reducer row (never skipped)
	deadLettered                          string   // dead_lettered reducer row (never skipped)
	staleGen                              string   // failed reducer row on a superseded generation (fenced)
	bulk                                  []string // failed reducer rows for contention
}

// skipEligible is every row a skip of the scope dead-letters. Unlike a
// replay, a skip carries no superseded-generation fence: the selector
// resolve only requires the scope to have an active generation, and the
// UPDATE takes pending, retrying and failed rows on every generation of
// the scope.
func (s skipSeedRows) skipEligible() []string {
	return []string{s.failedRed, s.pendingImage, s.retryingPackage, s.pendingWorkload, s.staleGen}
}

// skipUntouched is every seeded row a skip must leave alone.
func (s skipSeedRows) skipUntouched() []string {
	return []string{s.claimed, s.succeeded, s.deadLettered}
}

// skipSeed plants one repository scope with an active and a superseded
// generation, one row of each skip-relevant shape, and bulk failed
// reducer rows, all under prefix.
func skipSeed(t *testing.T, db *retireLiveDB, prefix string, bulk int) skipSeedRows {
	t.Helper()
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	s := skipSeedRows{
		scope: prefix + "-scope", sourceKey: prefix + "-key",
		genActive: prefix + "-gen", genStale: prefix + "-gen-stale",
		failedRed: prefix + "-red-failed", pendingImage: prefix + "-pend-image",
		retryingPackage: prefix + "-retry-package", pendingWorkload: prefix + "-pend-workload",
		claimed: prefix + "-claimed", succeeded: prefix + "-succ", deadLettered: prefix + "-dead",
		staleGen: prefix + "-stale",
	}
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, s.scope, s.sourceKey, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'superseded', '{}'::jsonb)`, s.genStale, s.scope, past)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, s.genActive, s.scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, s.genActive)
	item := func(id, gen, domain, status string, class any) {
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_class, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', $4, $5, 3, $6, 'boom', $7, $7, '{}'::jsonb)`, id, s.scope, gen, domain, status, class, past)
	}
	item(s.failedRed, s.genActive, "workload_materialization", "failed", nil)
	item(s.pendingImage, s.genActive, "container_image_identity", "pending", nil)
	item(s.retryingPackage, s.genActive, "package_source_correlation", "retrying", nil)
	item(s.pendingWorkload, s.genActive, "workload_materialization", "pending", nil)
	item(s.succeeded, s.genActive, "workload_materialization", "succeeded", nil)
	item(s.deadLettered, s.genActive, "workload_materialization", "dead_letter", "retry_exhausted")
	item(s.staleGen, s.genStale, "workload_materialization", "failed", nil)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, conflict_key, status,
    attempt_count, lease_owner, claim_until, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $1, 'claimed', 1, 'w', $4, $5, $5, '{}'::jsonb)`,
		s.claimed, s.scope, s.genActive, now.Add(time.Hour), past)
	for i := range bulk {
		id := fmt.Sprintf("%s-bulk-%04d", prefix, i)
		item(id, s.genActive, "workload_materialization", "failed", nil)
		s.bulk = append(s.bulk, id)
	}
	db.exec(t, `ANALYZE fact_work_items, ingestion_scopes, scope_generations`)
	return s
}

// skipStatus reads one work item's status.
func skipStatus(t *testing.T, db *retireLiveDB, id string) string {
	t.Helper()
	var status string
	if err := db.admin.QueryRow(db.ctx, `SELECT status FROM fact_work_items WHERE work_item_id = $1`, id).Scan(&status); err != nil {
		t.Fatalf("status of %s: %v", id, err)
	}
	return status
}

// skipLedger reads one ledger row's status, or "" when the key holds no row.
func skipLedger(t *testing.T, db *retireLiveDB, key string) string {
	t.Helper()
	return skipText(t, db, `SELECT COALESCE(max(status), '') FROM admin_replay_requests WHERE idempotency_key = $1`, key)
}

// skipLedgerCount counts ledger rows for keys.
func skipLedgerCount(t *testing.T, db *retireLiveDB, keys ...string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM admin_replay_requests WHERE idempotency_key = ANY($1)`, keys)
}

// skipText runs a superuser single-text query.
func skipText(t *testing.T, db *retireLiveDB, query string, args ...any) string {
	t.Helper()
	var s string
	if err := db.admin.QueryRow(db.ctx, query, args...).Scan(&s); err != nil {
		t.Fatalf("query %.60q: %v", query, err)
	}
	return s
}

// skipAnswer is one lane answer: the status, the raw body, and the body
// decoded as a JSON object when it is one.
type skipAnswer struct {
	code int
	raw  string
	body map[string]any
}

// count is the count of the answer, or -1.
func (a skipAnswer) count() int {
	n, ok := a.body["count"].(float64)
	if !ok {
		return -1
	}
	return int(n)
}

// duplicate reports the answer's duplicate flag.
func (a skipAnswer) duplicate() bool {
	d, _ := a.body["duplicate"].(bool)
	return d
}

// skipPost sends body (a JSON-marshalled value, or a raw string) to path
// through h with the shared key and no Idempotency-Key header.
func skipPost(h http.Handler, path string, body any) skipAnswer {
	return skipPostKeyed(h, path, body)
}

// skipPostKeyed sends body through h with the shared key and keys as the
// Idempotency-Key header values (none sends no header; two sends a
// repeated header).
func skipPostKeyed(h http.Handler, path string, body any, keys ...string) skipAnswer {
	payload, ok := body.(string)
	if !ok {
		b, _ := json.Marshal(body)
		payload = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	for _, k := range keys {
		req.Header.Add("Idempotency-Key", k)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := skipAnswer{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal([]byte(a.raw), &a.body)
	return a
}

// skipPostCorrelated is skipPostKeyed with an explicit audit correlation id.
func skipPostCorrelated(h http.Handler, path string, body any, correlationID string, keys ...string) skipAnswer {
	payload, ok := body.(string)
	if !ok {
		b, _ := json.Marshal(body)
		payload = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", correlationID)
	for _, k := range keys {
		req.Header.Add("Idempotency-Key", k)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := skipAnswer{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal([]byte(a.raw), &a.body)
	return a
}

// skipRequest is a skip body for selector with the live proof note.
func skipRequest(selector string) map[string]any {
	return map[string]any{"repository_id": selector, "operator_note": "live proof"}
}

// skipLaneEnv is the ON skip lane environment over the two role DSNs,
// with every other lane and the auth compute flag off.
func skipLaneEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		skipFlag:                  skipFlagOn,
		retireFlag:                "",
		skipWriterDSNEnv:          writerDSN,
		skipWriterMaxConnsEnv:     "",
		skipAuditDSNEnv:           auditDSN,
		skipAuditMaxConnsEnv:      "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_LOCAL_AUTH":         "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
	}
}

// skipFlagOn is the flag value the live proof boots the lane with.
const skipFlagOn = "true"
