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

	"github.com/eshu-hq/eshu-api/api"
)

// Helpers of TestAdminMutationBackfillLive. The fixture SQL seeds scopes
// only; the statements the lane runs are core's own, behind the mounted
// handler. The seed shapes follow core's
// go/internal/core/admin/mutation/header_key_fixture_test.go (plantScope)
// at the pinned parent.

// backfillSeedRows names the rows one backfillSeed planted: one scope with
// an active generation.
type backfillSeedRows struct {
	scope, sourceKey, gen string
}

// backfillSeed plants one git scope with a source key, an active generation
// and the scope's active-generation pointer, all under prefix.
func backfillSeed(t *testing.T, db *retireLiveDB, prefix string) backfillSeedRows {
	t.Helper()
	now := time.Now().UTC()
	s := backfillSeedRows{scope: prefix + "-scope", sourceKey: prefix + "-key", gen: prefix + "-scope-gen"}
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, s.scope, s.sourceKey, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, s.gen, s.scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, s.gen)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations`)
	return s
}

// backfillRows counts fact_backfill_requests rows for one scope.
func backfillRows(t *testing.T, db *retireLiveDB, scopeID string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM fact_backfill_requests WHERE scope_id = $1`, scopeID)
}

// backfillGenRows counts fact_backfill_requests rows for one generation.
func backfillGenRows(t *testing.T, db *retireLiveDB, genID string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM fact_backfill_requests WHERE generation_id = $1`, genID)
}

// backfillID reads the backfill_request_id of one lane answer, or "".
func backfillID(a replayAnswer) string {
	req, _ := a.body["backfill_request"].(map[string]any)
	id, _ := req["backfill_request_id"].(string)
	return id
}

// backfillKeyedPost sends body to path through h with the shared key and
// exactly keys as Idempotency-Key header values; nil keys omits the header
// and one empty string sends a blank value.
func backfillKeyedPost(h http.Handler, path string, keys []string, body any) replayAnswer {
	payload, ok := body.(string)
	if !ok {
		b, err := json.Marshal(body)
		if err != nil {
			panic("backfillKeyedPost: " + err.Error())
		}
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
	a := replayAnswer{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal([]byte(a.raw), &a.body)
	return a
}

// backfillPost sends body to path through h with the shared key and,
// unless key is "", the Idempotency-Key header set to key.
func backfillPost(h http.Handler, path, key string, body any) replayAnswer {
	var keys []string
	if key != "" {
		keys = []string{key}
	}
	return backfillKeyedPost(h, path, keys, body)
}

// backfillRequest is a backfill body for scope and generation with a note.
func backfillRequest(scope, gen, note string) map[string]any {
	return map[string]any{"scope_id": scope, "generation_id": gen, "operator_note": note}
}

// backfillPlantCompletedKey writes a completed ledger row the way another
// request leaves it: a fingerprint no backfill request carries.
func backfillPlantCompletedKey(t *testing.T, db *retireLiveDB, key string) {
	t.Helper()
	db.exec(t, `INSERT INTO admin_replay_requests (idempotency_key, request_fingerprint, status, created_at, completed_at)
VALUES ($1, 'another-request', 'completed', now(), now())`, key)
}

// backfillLaneEnv is the ON backfill lane environment over the two role
// DSNs. Every lane flag is cleared first, so a flag another test set in
// this process never turns a second lane on, and the auth compute flag is
// off.
func backfillLaneEnv(writerDSN, auditDSN string) map[string]string {
	env := map[string]string{}
	for _, op := range api.AdminMutationOps() {
		env[api.AdminMutationComputeEnvVar(op)] = ""
	}
	for k, v := range map[string]string{
		backfillFlag:              "true",
		backfillWriterDSNEnv:      writerDSN,
		backfillWriterMaxConnsEnv: "",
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

// backfillFailureBody is the exact 500 body core's writeMutationFailure
// answers with detail.
func backfillFailureBody(detail string) string {
	return fmt.Sprintf(`{"detail":%q,"error":"Internal Server Error"}`, detail)
}
