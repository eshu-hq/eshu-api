// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// TestAdminMutationReopenLive is the #330 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's reopen manifest
// and a separate audit role holding only GovernanceAuditAppendGrants (each
// plus the probe rows), pools in all three plan_cache_mode values, every
// status the route answers, the shared admin_replay_requests ledger against
// the replay lane in both directions, the audit rows and metrics each
// answer leaves, the denials outside both manifests, every fail-closed
// boot, a grant revoked after boot, the rollover fence, OFF rollback, and
// two replicas reopening concurrently. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
func TestAdminMutationReopenLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the reopen lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationReopen)
	if !ok {
		t.Fatal("coreserve lists no reopen manifest")
	}
	replayManifest, ok := adminMutationManifest(coreserve.AdminMutationReplay)
	if !ok {
		t.Fatal("coreserve lists no replay manifest")
	}
	t.Logf("reopen manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "reopen_w", slices.Concat(manifest.Grants, probeRows))
	replayWriter := db.createLoginRole(t, "reopen_rw", slices.Concat(replayManifest.Grants, probeRows))
	audit := db.createLoginRole(t, "reopen_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireReopenLaneServes(t, db, writer, replayWriter, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireReopenLaneDenials(t, db, writer, audit)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireReopenLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireReopenLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("scope fence", func(t *testing.T) {
		requireReopenLaneFence(t, db, writer, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"reopened","reopened_total_count":0}`)
		}))
		defer core.Close()
		seed := reopenSeed(t, db, "off", 0)
		env := reopenLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[reopenFlag] = ""
		b, _ := bootRetireLane(t, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := replayPost(b.handler, reopenPath, reopenRequest("off-key", "workload_materialization", seed.scope, nil))
		if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("OFF = %d %s with core hits %d, want fail-closed 503 unconfigured / 0 core hits", a.code, a.raw, coreHits.Load())
		}
		if got := reopenState(t, db, seed.succWorkload); got != "succeeded/-/false/3" || replayLedger(t, db, "off-key") != "" {
			t.Fatalf("OFF touched the database: row %q, ledger %q", got, replayLedger(t, db, "off-key"))
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireReopenLaneContention(t, db, writer, audit)
	})
}

// requireReopenLaneDenials runs statements outside the reopen and audit
// manifests as each role directly, after a positive control, and pins the
// one residual the reopen manifest carries: UPDATE(ingested_at) on any
// ingestion_scopes row (README, Owner decisions 7).
func requireReopenLaneDenials(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	if got := db.sqlStateAs(t, writer, `SELECT scope_id, source_key, active_generation_id FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
	}
	if got := db.sqlStateAs(t, writer, `SELECT idempotency_key, created_at FROM admin_replay_requests LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading admin_replay_requests.created_at (#13087) = SQLSTATE %q", got)
	}
	if got := db.sqlStateAs(t, writer, `UPDATE ingestion_scopes SET ingested_at = '2000-01-01' WHERE scope_id = 'x'`); got != "" {
		t.Fatalf("residual: writer UPDATE(ingested_at) = SQLSTATE %q, want allowed (the fence's one UPDATE column)", got)
	}
	// Each SELECT below names a real column the manifest does not grant on a
	// granted table, so a 42501 is the column grant and not a missing column
	// (a missing column would answer 42703).
	for _, c := range [][2]string{
		{"scope_generations", "status"},
		{"scope_generations", "payload"},
		{"shared_projection_acceptance", "generation_id"},
		{"shared_projection_acceptance", "accepted_at"},
		{"admin_replay_requests", "completed_at"},
	} {
		if n := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); n != 1 {
			t.Fatalf("%s.%s is not a column in core's schema (count %d): the denial below would not prove the grant", c[0], c[1], n)
		}
	}
	for _, stmt := range []string{
		`SELECT status FROM scope_generations`,
		`SELECT payload FROM scope_generations`,
		`SELECT generation_id FROM shared_projection_acceptance`,
		`SELECT accepted_at FROM shared_projection_acceptance`,
		`SELECT completed_at FROM admin_replay_requests`,
		`UPDATE ingestion_scopes SET active_generation_id = NULL`,
		`UPDATE ingestion_scopes SET ingested_at = ingested_at`,
		`SELECT payload FROM ingestion_scopes`,
		`SELECT ingested_at FROM ingestion_scopes`,
		`DELETE FROM ingestion_scopes`,
		`SELECT payload FROM fact_work_items`,
		`SELECT * FROM fact_work_items`,
		`SELECT failure_message FROM fact_work_items`,
		`UPDATE fact_work_items SET domain = 'x'`,
		`DELETE FROM fact_work_items`,
		`SELECT payload FROM shared_projection_intents`,
		`UPDATE shared_projection_intents SET payload = '{}'::jsonb`,
		`DELETE FROM shared_projection_intents`,
		`UPDATE shared_projection_acceptance SET updated_at = now()`,
		`UPDATE scope_generations SET status = 'active'`,
		`INSERT INTO fact_replay_events (replay_event_id) VALUES ('denied')`,
		`DELETE FROM admin_replay_requests`,
		`SELECT status FROM workflow_work_items`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	for _, stmt := range []string{
		`SELECT scope_id FROM ingestion_scopes`,
		`SELECT work_item_id FROM fact_work_items`,
		`SELECT intent_id FROM shared_projection_intents`,
		`SELECT idempotency_key FROM admin_replay_requests`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

// requireReopenLaneServes boots the reopen and replay lanes with every pool
// in mode and drives every answer of the reopen route through the real
// handler chain, plus the shared-ledger 409 in both directions.
func requireReopenLaneServes(t *testing.T, db *retireLiveDB, writer, replayWriter, audit liveRole, mode, prefix string) {
	t.Helper()
	env := reopenLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode))
	env[replayFlag] = "true"
	env[replayWriterDSNEnv] = db.roleDSN(replayWriter, mode)
	b, logs := bootRetireLane(t, env)
	for _, op := range []string{"reopen", "replay"} {
		if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"`+op+`"`) {
			t.Fatalf("%s lane not wired; logs:\n%s", op, logs.String())
		}
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 3 {
		t.Fatalf("probe passed %d times, want the reopen writer, the replay writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationReopen)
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

	s := reopenSeed(t, db, prefix, 0)
	// An ambiguous selector (one scope's id is another's source key) and a
	// scope with no generation row at all.
	amb, noGen := prefix+"-amb", prefix+"-nogen"
	now := time.Now().UTC()
	for _, sc := range [][2]string{{amb, prefix + "-amb-key"}, {prefix + "-amb-twin", amb}, {noGen, noGen + "-key"}} {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', '{}'::jsonb)`, sc[0], sc[1], now)
	}
	before := db.auditReasons(t)
	h := b.handler
	post := func(path string, body any) replayAnswer { return replayPost(h, path, body) }
	key := func(n string) string { return prefix + "-" + n }
	workload := reopenRequest(key("workload"), "workload_materialization", s.sourceKey, nil)

	a := post(reopenPath, workload)
	if a.code != http.StatusOK || a.duplicate() || reopenNumber(a, "reopened_reducer_count") != 1 ||
		fmt.Sprint(a.body["reopened_reducer_ids"]) != fmt.Sprint([]any{s.succWorkload}) || a.body["generation_id"] != s.genActive {
		t.Fatalf("fresh workload reopen by source key = %d %s, want 200 with [%s] on %s", a.code, a.raw, s.succWorkload, s.genActive)
	}
	if got := reopenState(t, db, s.succWorkload); got != "pending/admin_reopen/true/0" {
		t.Fatalf("reopened row = %q, want pending/admin_reopen/true/0", got)
	}
	for id, want := range map[string]string{s.succStale: "succeeded/-/false/3", s.claimed: "claimed/-/false/1"} {
		if got := reopenState(t, db, id); got != want {
			t.Fatalf("row %s = %q, want %q untouched", id, got, want)
		}
	}
	if got := replayLedger(t, db, key("workload")); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}
	for _, path := range []string{reopenPath, reopenV1Path} {
		if a := post(path, workload); a.code != http.StatusOK || !a.duplicate() || reopenNumber(a, "reopened_total_count") != 1 {
			t.Fatalf("%s same key = %d %s, want 200 duplicate true total 1", path, a.code, a.raw)
		}
	}
	if a := post(reopenPath, reopenRequest(key("workload"), "workload_materialization", s.sourceKey, map[string]any{"limit": 5})); a.code != http.StatusConflict {
		t.Fatalf("key reused with limit 5 = %d %s, want 409", a.code, a.raw)
	}
	if a := post(reopenPath, reopenRequest(key("workload"), "workload_materialization", s.sourceKey, map[string]any{"limit": 5000})); a.code != http.StatusOK || !a.duplicate() {
		t.Fatalf("key reused with limit 5000 = %d %s, want the duplicate 200 (limit clamps to 1000)", a.code, a.raw)
	}
	if a := post(reopenPath, reopenRequest(key("submodule"), "submodule_pin", s.scope, nil)); a.code != http.StatusOK || reopenNumber(a, "reopened_reducer_count") != 1 {
		t.Fatalf("submodule_pin = %d %s, want 200 reducer count 1", a.code, a.raw)
	}
	if got := reopenState(t, db, s.succSubmodule); got != "pending/admin_reopen/true/0" {
		t.Fatalf("submodule row = %q, want pending/admin_reopen/true/0", got)
	}
	if a := post(reopenPath, reopenRequest(key("intents"), "repo_dependency", s.scope, nil)); a.code != http.StatusOK ||
		reopenNumber(a, "reopened_intent_count") != 2 || reopenNumber(a, "reopened_reducer_count") != 0 {
		t.Fatalf("repo_dependency = %d %s, want 200 intent count 2", a.code, a.raw)
	}
	if got := reopenOpenIntents(t, db, s.intents); got != 2 {
		t.Fatalf("open intents = %d, want 2 with reopened_at set", got)
	}
	if a := post(reopenPath, reopenRequest(key("again"), "workload_materialization", s.scope, nil)); a.code != http.StatusOK || reopenNumber(a, "reopened_total_count") != 0 {
		t.Fatalf("nothing left = %d %s, want 200 total 0", a.code, a.raw)
	}

	for _, r := range []struct {
		name, key, domain, scope string
		code                     int
	}{
		{"unknown scope", key("missing"), "repo_dependency", s.scope + "-missing", http.StatusNotFound},
		{"unknown domain", key("domain"), "not_reopenable", s.scope, http.StatusUnprocessableEntity},
		{"no active generation", key("nogen"), "workload_materialization", noGen, http.StatusUnprocessableEntity},
		{"ambiguous scope", key("amb"), "workload_materialization", amb, http.StatusConflict},
	} {
		if a := post(reopenPath, reopenRequest(r.key, r.domain, r.scope, nil)); a.code != r.code {
			t.Fatalf("%s = %d %s, want %d", r.name, a.code, a.raw, r.code)
		}
		if got := replayLedger(t, db, r.key); got != "" {
			t.Fatalf("%s consumed its key: ledger %q", r.name, got)
		}
	}
	for name, body := range map[string]any{
		"missing reason":          map[string]any{"domain": "submodule_pin", "scope_id": s.scope, "idempotency_key": key("noreason")},
		"missing idempotency key": map[string]any{"domain": "submodule_pin", "scope_id": s.scope, "reason": "live proof"},
		"missing scope_id":        map[string]any{"domain": "submodule_pin", "reason": "live proof", "idempotency_key": key("noscope")},
		"bad json":                `{not json`,
	} {
		if a := post(reopenPath, body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if code, _ := retirePost(h, reopenPath, "wrong", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := post(reopenPath+"/", workload); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	// The shared ledger, both directions: a key replay completed is a
	// reused key on reopen, and a key reopen completed is one on replay.
	shared := key("shared")
	if a := post(replayPath, replayRequest(shared, map[string]any{"work_item_ids": []string{s.redFailed}})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("replay on the shared ledger = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}
	if a := post(reopenPath, reopenRequest(shared, "workload_materialization", s.scope, nil)); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "idempotency_key was already used with different reopen parameters") {
		t.Fatalf("reopen with a replay-completed key = %d %s, want the reopen 409", a.code, a.raw)
	}
	if a := post(replayPath, replayRequest(key("workload"), map[string]any{"work_item_ids": []string{s.redFailed}})); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "different replay parameters") {
		t.Fatalf("replay with a reopen-completed key = %d %s, want the replay 409", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"reopen_accepted":                        4,
		"reopen_idempotent_replay":               3,
		"reopen_idempotency_key_reused":          2,
		"reopen_refused_unknown_scope":           1,
		"reopen_refused_unknown_domain":          1,
		"reopen_refused_no_active_generation":    1,
		"reopen_refused_ambiguous_scope":         1,
		"reopen_refused_missing_reason":          1,
		"reopen_refused_missing_idempotency_key": 1,
		"replay_accepted":                        1,
		"replay_idempotency_key_reused":          1,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: the missing-scope and bad-JSON 400s, the 401, and the 404 stay silent", got, wantAudit)
	}
	if got := replayText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'reopen_%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}

	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_dp_reducer_requeue_total", []string{`reason="admin_reopen"`}, 2},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="reopen"`, `result="ok"`}, 7},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="reopen"`, `result="rejected"`}, 11},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="reopen"`, `result="failed"`}, 0},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_reopen"`}, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}
