// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// requireRecoverGenerationsLaneServes boots the recover-generations and
// replay lanes with every pool in mode and drives every answer of the
// recover-generations route: the first run over a seeded scope plus an
// unknown scope (200 with core's exact body and the _partial audit reason),
// the same-key duplicate replay (no rebuild), the scoped/all-scopes
// fingerprint 409, the shared-ledger 409 against a replay-completed key,
// the mandatory-key and reason denials, the bad scope-selection 400, the
// unknown-only run, the host 401, and the library 404. The skipped counter
// moves only on rebuilds, and the lane and pool metrics file exactly the
// expected series.
func requireRecoverGenerationsLaneServes(t *testing.T, db *retireLiveDB, writer, replayWriter, audit liveRole, mode, prefix string) {
	t.Helper()
	env := recoverGenerationsLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode))
	env[replayFlag] = "true"
	env[replayWriterDSNEnv] = db.roleDSN(replayWriter, mode)
	b, logs := bootRetireLane(t, env)
	for _, op := range []string{"recover_generations", "replay"} {
		if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"`+op+`"`) {
			t.Fatalf("%s lane not wired; logs:\n%s", op, logs.String())
		}
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 3 {
		t.Fatalf("probe passed %d times, want the recover-generations writer, the replay writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationRecoverGenerations)
	auditDB, _ := b.adminMutation.pools.AuditDB()
	for name, pool := range map[string]*sql.DB{"writer": writerDB, "audit": auditDB} {
		var user, gotMode, path, super string
		if err := pool.QueryRowContext(db.ctx, `SELECT current_user, current_setting('plan_cache_mode'), current_setting('search_path'), current_setting('is_superuser')`).
			Scan(&user, &gotMode, &path, &super); err != nil {
			t.Fatalf("%s pool settings: %v", name, err)
		}
		if gotMode != mode || path != "public" || super != "off" {
			t.Fatalf("%s pool as %s: plan_cache_mode=%s search_path=%s superuser=%s, want %s, public, off", name, user, gotMode, path, super, mode)
		}
	}

	s := recoverGenerationsSeed(t, db, prefix)
	unknown := prefix + "-unknown-scope"
	before := db.auditReasons(t)
	h := b.handler
	post := func(path string, body any) replayAnswer { return replayPost(h, path, body) }
	key := func(n string) string { return prefix + "-" + n }

	a := post(recoverGenerationsPath, recoverGenerationsRequest(key("fresh"), s.scope, unknown))
	if a.code != http.StatusOK || a.body["status"] != "recovered" || a.duplicate() || recoverGenerationsNumber(a, "enqueued") != 1 {
		t.Fatalf("first run = %d %s, want 200 recovered, duplicate false, enqueued 1", a.code, a.raw)
	}
	for field, want := range map[string]int{
		"reducer_work_deleted": 1, "shared_intents_reopened": 2, "readiness_phases_cleared": 2,
		"generations_retired": 0, "shared_projection_acceptance_cleared": 2,
	} {
		if got := recoverGenerationsNumber(a, field); got != want {
			t.Fatalf("first run %s = %d, want %d (%s)", field, got, want, a.raw)
		}
	}
	if fmt.Sprint(a.body["scope_ids"]) != fmt.Sprint([]any{s.scope}) {
		t.Fatalf("first run scope_ids = %v, want [%s]", a.body["scope_ids"], s.scope)
	}
	if a.body["idempotency_key"] != key("fresh") {
		t.Fatalf("first run idempotency_key = %v, want %s", a.body["idempotency_key"], key("fresh"))
	}
	skipped, _ := a.body["skipped_scopes"].(map[string]any)
	if skipped == nil || skipped["total"] != float64(1) {
		t.Fatalf("first run skipped_scopes = %v, want total 1 (the unknown scope)", a.body["skipped_scopes"])
	}
	delta, _ := a.body["delta_active_scopes"].(map[string]any)
	if delta == nil || delta["total"] != float64(0) {
		t.Fatalf("first run delta_active_scopes = %v, want total 0", a.body["delta_active_scopes"])
	}
	rewritten, _ := a.body["reindex_requests_written"].(map[string]any)
	if rewritten == nil || rewritten["count"] != float64(0) {
		t.Fatalf("first run reindex_requests_written = %v, want count 0", a.body["reindex_requests_written"])
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = $1`, s.succWorkload); got != 0 {
		t.Fatalf("succeeded reducer rows after recover = %d, want 0 (deleted)", got)
	}
	if got := recoverGenerationsWorkState(t, db, s.failedWorkload); got != "failed" {
		t.Fatalf("failed reducer row status = %q, want failed (untouched)", got)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector' AND status = 'pending'`, s.scope); got != 1 {
		t.Fatalf("pending projector rows = %d, want 1", got)
	}
	if got := db.count(t, `SELECT count(*) FROM shared_projection_intents WHERE intent_id = ANY($1) AND completed_at IS NULL AND reopened_at IS NOT NULL`, s.intents); got != 2 {
		t.Fatalf("reopened intents = %d, want 2", got)
	}
	if got := db.count(t, `SELECT count(*) FROM shared_projection_acceptance WHERE scope_id = $1`, s.scope); got != 0 {
		t.Fatalf("acceptance rows = %d, want 0 (cleared)", got)
	}
	if got := db.count(t, `SELECT count(*) FROM graph_projection_phase_state WHERE scope_id = $1`, s.scope); got != 0 {
		t.Fatalf("phase rows = %d, want 0 (cleared)", got)
	}
	if got := replayLedger(t, db, key("fresh")); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}

	a2 := post(recoverGenerationsPath, recoverGenerationsRequest(key("fresh"), s.scope, unknown))
	if a2.code != http.StatusOK || !a2.duplicate() || a2.body["status"] != "recovered" || recoverGenerationsNumber(a2, "enqueued") != 1 {
		t.Fatalf("same key repeat = %d %s, want 200 duplicate true with the recorded outcome", a2.code, a2.raw)
	}
	if fmt.Sprint(a2.body["scope_ids"]) != fmt.Sprint([]any{s.scope}) {
		t.Fatalf("duplicate scope_ids = %v, want the recorded [%s]", a2.body["scope_ids"], s.scope)
	}

	if a := post(recoverGenerationsPath, recoverGenerationsAllScopesRequest(key("fresh"))); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "already used with") {
		t.Fatalf("key reused for all_scopes = %d %s, want the fingerprint 409", a.code, a.raw)
	}

	shared := key("shared")
	if a := post(replayPath, replayRequest(shared, map[string]any{"work_item_ids": []string{s.failedWorkload}})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("replay on the shared ledger = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}
	if a := post(recoverGenerationsPath, recoverGenerationsRequest(shared, s.scope)); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "already used with") {
		t.Fatalf("recover with a replay-completed key = %d %s, want the shared-ledger 409", a.code, a.raw)
	}

	for name, body := range map[string]any{
		"missing key":    map[string]any{"scope_ids": []string{s.scope}, "reason": "live proof"},
		"missing reason": map[string]any{"scope_ids": []string{s.scope}, "idempotency_key": key("noreason")},
	} {
		if a := post(recoverGenerationsPath, body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if a := post(recoverGenerationsPath, map[string]any{"scope_ids": []string{s.scope}, "all_scopes": true, "reason": "live proof", "idempotency_key": key("both")}); a.code != http.StatusBadRequest {
		t.Fatalf("all_scopes with scope_ids = %d %s, want 400", a.code, a.raw)
	}
	for name, body := range map[string]any{
		"bad json":   `{not json`,
		"no body":    `{}`,
		"empty list": `{"scope_ids":[]}`,
		"null list":  `{"scope_ids":null}`,
		"bad type":   `{"scope_ids":"x"}`,
	} {
		if a := post(recoverGenerationsPath, body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}

	onlyUnknown := key("unknown-only")
	a3 := post(recoverGenerationsPath, recoverGenerationsRequest(onlyUnknown, unknown+"-2"))
	if a3.code != http.StatusOK || recoverGenerationsNumber(a3, "enqueued") != 0 {
		t.Fatalf("unknown-only run = %d %s, want 200 with enqueued 0", a3.code, a3.raw)
	}
	skipped3, _ := a3.body["skipped_scopes"].(map[string]any)
	if skipped3 == nil || skipped3["total"] != float64(1) {
		t.Fatalf("unknown-only skipped_scopes = %v, want total 1", a3.body["skipped_scopes"])
	}
	if code, _ := retirePost(h, recoverGenerationsPath, "wrong", recoverGenerationsBody); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := post(recoverGenerationsPath+"/", recoverGenerationsRequest(key("slash"), s.scope)); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"recover_generations_accepted_partial":                2,
		"recover_generations_idempotent_replay":               1,
		"recover_generations_idempotency_key_reused":          2,
		"recover_generations_refused_missing_reason":          1,
		"recover_generations_refused_missing_idempotency_key": 1,
		"replay_accepted": 1,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: the bad-selection and bad-JSON 400s, the 401, and the 404 stay silent", got, wantAudit)
	}
	if got := replayText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'recover\_generations%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}

	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_api_admin_mutation_lane_total", []string{`operation="recover_generations"`, `result="ok"`}, 3},
		// The eight validation 400s, the two fingerprint 409s, and the
		// host 401 file rejected; the slash-twin 404 never enters the
		// lane, so it files no lane series.
		{"eshu_api_admin_mutation_lane_total", []string{`operation="recover_generations"`, `result="rejected"`}, 11},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="recover_generations"`, `result="failed"`}, 0},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_recover_generations"`}, 2},
		{"eshu_dp_recovery_scopes_skipped_total", nil, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}

// requireRecoverGenerationsLaneDenials runs statements outside the
// recover-generations and audit manifests as each role directly, after a
// positive control. Each denied column is confirmed to exist in
// information_schema first, so a 42501 is the column grant and not a
// missing column (a missing column would answer 42703).
func requireRecoverGenerationsLaneDenials(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	if got := db.sqlStateAs(t, writer, `SELECT scope_id, active_generation_id, status FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
	}
	if got := db.sqlStateAs(t, writer, `SELECT idempotency_key, created_at FROM admin_replay_requests LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading admin_replay_requests.created_at (#13087) = SQLSTATE %q", got)
	}
	for _, c := range [][2]string{
		{"ingestion_scopes", "source_key"},
		{"fact_work_items", "payload"},
		{"admin_replay_requests", "completed_at"},
		{"governance_audit_events", "event_id"},
	} {
		if n := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); n != 1 {
			t.Fatalf("%s.%s is not a column in core's schema (count %d): the denial below would not prove the grant", c[0], c[1], n)
		}
	}
	for _, stmt := range []string{
		`DELETE FROM ingestion_scopes WHERE scope_id = 'x'`,
		`UPDATE ingestion_scopes SET active_generation_id = 'x' WHERE scope_id = 'x'`,
		`SELECT source_key FROM ingestion_scopes LIMIT 1`,
		`SELECT payload FROM fact_work_items LIMIT 1`,
		`DELETE FROM shared_projection_intents`,
		`UPDATE shared_projection_intents SET payload = '{}'::jsonb`,
		`SELECT completed_at FROM admin_replay_requests`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		`SELECT status FROM workflow_work_items`,
		`DELETE FROM admin_replay_requests`,
		`INSERT INTO fact_replay_events (replay_event_id) VALUES ('denied')`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	for _, stmt := range []string{
		`SELECT scope_id FROM ingestion_scopes`,
		`SELECT work_item_id FROM fact_work_items`,
		`SELECT idempotency_key FROM admin_replay_requests`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}
