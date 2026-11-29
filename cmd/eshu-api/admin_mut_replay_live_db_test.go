// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Helpers of TestAdminMutationReplayLive. The fixture SQL below seeds rows
// only; the statements the lane runs are core's own, behind the mounted
// handler. The seed shapes follow core's coreserve replay_postgres_test.go
// at the pinned parent.

// replayUnsafeClass is a failure class core refuses to replay unforced.
const replayUnsafeClass = "input_invalid"

// replaySeedRows names the rows one replaySeed planted.
type replaySeedRows struct {
	scope     string
	redFailed string   // failed reducer row on the active generation
	projDead  string   // dead-lettered projector row on the active generation
	projStale string   // dead-lettered projector row on a superseded generation
	unsafe    string   // dead-lettered reducer row with an unsafe failure class
	claimed   string   // claimed reducer row (never replayable)
	bulk      []string // dead-lettered retry_exhausted reducer rows
}

// replaySeed plants one git scope with an active and a superseded
// generation, one row of each replay-relevant shape, and bulk dead-lettered
// reducer rows, all under prefix.
func replaySeed(t *testing.T, db *retireLiveDB, prefix string, bulk int) replaySeedRows {
	t.Helper()
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	s := replaySeedRows{
		scope: prefix + "-scope", redFailed: prefix + "-red-failed", projDead: prefix + "-proj",
		projStale: prefix + "-proj-stale", unsafe: prefix + "-unsafe", claimed: prefix + "-claimed",
	}
	genActive, genStale := prefix+"-gen", prefix+"-gen-stale"
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, s.scope, prefix+"-key", now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'superseded', '{}'::jsonb)`, genStale, s.scope, past)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, genActive, s.scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, genActive)
	item := func(id, gen, stage, domain, status string, class any) {
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_class, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, $4, $5, $6, 3, $7, 'boom', $8, $8, '{}'::jsonb)`, id, s.scope, gen, stage, domain, status, class, past)
	}
	item(s.redFailed, genActive, "reducer", "workload_materialization", "failed", nil)
	item(s.projDead, genActive, "projector", "source_local", "dead_letter", "retry_exhausted")
	item(s.projStale, genStale, "projector", "source_local", "dead_letter", "retry_exhausted")
	item(s.unsafe, genActive, "reducer", "workload_materialization", "dead_letter", replayUnsafeClass)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, conflict_key, status,
    attempt_count, lease_owner, claim_until, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $1, 'claimed', 1, 'w', $4, $5, $5, '{}'::jsonb)`,
		s.claimed, s.scope, genActive, now.Add(time.Hour), past)
	for i := range bulk {
		id := fmt.Sprintf("%s-bulk-%04d", prefix, i)
		item(id, genActive, "reducer", "workload_materialization", "dead_letter", "retry_exhausted")
		s.bulk = append(s.bulk, id)
	}
	db.exec(t, `ANALYZE fact_work_items, ingestion_scopes, scope_generations`)
	return s
}

// replayStatus reads one work item's status.
func replayStatus(t *testing.T, db *retireLiveDB, id string) string {
	t.Helper()
	var status string
	if err := db.admin.QueryRow(db.ctx, `SELECT status FROM fact_work_items WHERE work_item_id = $1`, id).Scan(&status); err != nil {
		t.Fatalf("status of %s: %v", id, err)
	}
	return status
}

// replayLedger reads one ledger row's status, or "" when the key holds no row.
func replayLedger(t *testing.T, db *retireLiveDB, key string) string {
	t.Helper()
	return replayText(t, db, `SELECT COALESCE(max(status), '') FROM admin_replay_requests WHERE idempotency_key = $1`, key)
}

// replayText runs a superuser single-text query.
func replayText(t *testing.T, db *retireLiveDB, query string, args ...any) string {
	t.Helper()
	var s string
	if err := db.admin.QueryRow(db.ctx, query, args...).Scan(&s); err != nil {
		t.Fatalf("query %.60q: %v", query, err)
	}
	return s
}

// replayEvents counts fact_replay_events rows for ids.
func replayEvents(t *testing.T, db *retireLiveDB, ids ...string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM fact_replay_events WHERE work_item_id = ANY($1)`, ids)
}

// replayAnswer is one lane answer: the status, the raw body, and the body
// decoded as a JSON object when it is one.
type replayAnswer struct {
	code int
	raw  string
	body map[string]any
}

// replayPost sends body (a JSON-marshalled value, or a raw string) to path
// through h with the shared key.
func replayPost(h http.Handler, path string, body any) replayAnswer {
	payload, ok := body.(string)
	if !ok {
		b, _ := json.Marshal(body)
		payload = string(b)
	}
	code, raw := retirePost(h, path, "key", payload)
	a := replayAnswer{code: code, raw: raw}
	_ = json.Unmarshal([]byte(raw), &a.body)
	return a
}

// count is the replayed_count of the answer, or -1.
func (a replayAnswer) count() int {
	n, ok := a.body["replayed_count"].(float64)
	if !ok {
		return -1
	}
	return int(n)
}

// duplicate reports the answer's duplicate flag.
func (a replayAnswer) duplicate() bool {
	d, _ := a.body["duplicate"].(bool)
	return d
}

// replayRequest is a replay body with the given selectors, a reason, and key.
func replayRequest(key string, selectors map[string]any) map[string]any {
	out := map[string]any{"reason": "live proof", "idempotency_key": key}
	for k, v := range selectors {
		out[k] = v
	}
	return out
}

// replayLaneEnv is the ON replay lane environment over the two role DSNs,
// with every other lane and the auth compute flag off.
func replayLaneEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		replayFlag:                replayFlagOn,
		retireFlag:                "",
		replayWriterDSNEnv:        writerDSN,
		replayWriterMaxConnsEnv:   "",
		replayAuditDSNEnv:         auditDSN,
		replayAuditMaxConnsEnv:    "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_LOCAL_AUTH":         "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
	}
}

// replayFlagOn is the flag value the live proof boots the lane with.
const replayFlagOn = "true"

// replayAuditDelta is after minus before, keeping only changed reasons.
func replayAuditDelta(before, after map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range after {
		if d := v - before[k]; d != 0 {
			out[k] = d
		}
	}
	for k, v := range before {
		if _, ok := after[k]; !ok {
			out[k] = -v
		}
	}
	return out
}

// replayAuditEqual reports whether got and want hold the same counts.
func replayAuditEqual(got, want map[string]int) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

// replayMetric sums every series line of name on h's GET /metrics whose
// labels contain each of labels (for example `operation="replay"`).
func replayMetric(t *testing.T, h http.Handler, name string, labels ...string) float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", rec.Code)
	}
	var total float64
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, name+"{") {
			continue
		}
		matched := true
		for _, l := range labels {
			if !strings.Contains(line, l) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		fields := strings.Fields(line)
		v, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil {
			t.Fatalf("metric line %q: %v", line, err)
		}
		total += v
	}
	return total
}
