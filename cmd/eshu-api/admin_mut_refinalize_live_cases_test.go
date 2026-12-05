// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// requireRefinalizeLaneServes boots the lane over the writer role in one
// plan_cache_mode and drives every status the route answers: the first run
// over a seeded scope plus an unknown scope (200 with core's exact body
// keys), the convergent second run (same end state, guarded counters
// zeroed), the unknown-only run, the 400s, the host 401, and the library
// 404. It pins that no governance audit row and no admin_replay_requests
// row appears, and that the lane and pool metrics file exactly the
// expected series.
func requireRefinalizeLaneServes(t *testing.T, db *retireLiveDB, writer liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := refinalizeLaneEnv(db.roleDSN(writer, mode))
	b, logs := bootRetireLane(t, core.URL, env)
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"refinalize"`) {
		t.Fatalf("refinalize lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 1 {
		t.Fatalf("probe passed %d times, want only the refinalize writer (no audit pool); logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationRefinalize)
	var gotMode, path, super string
	if err := writerDB.QueryRowContext(db.ctx, `SELECT current_setting('plan_cache_mode'), current_setting('search_path'), current_setting('is_superuser')`).
		Scan(&gotMode, &path, &super); err != nil {
		t.Fatalf("writer pool settings: %v", err)
	}
	if gotMode != mode || path != "public" || super != "off" {
		t.Fatalf("writer pool: plan_cache_mode=%s search_path=%s superuser=%s, want %s, public, off", gotMode, path, super, mode)
	}

	s := refinalizeSeed(t, db, prefix)
	unknown := prefix + "-unknown-scope"
	before := db.auditReasons(t)
	h := b.handler

	a := replayPost(h, refinalizePath, refinalizeRequest(s.scope, unknown))
	if a.code != http.StatusOK || a.body["status"] != "accepted" {
		t.Fatalf("first run = %d %s, want 200 accepted", a.code, a.raw)
	}
	for field, want := range map[string]int{
		"enqueued": 1, "reducer_work_deleted": 1, "shared_intents_reopened": 2,
		"readiness_phases_cleared": 2, "generations_retired": 0, "shared_projection_acceptance_cleared": 2,
	} {
		if got := refinalizeNumber(a, field); got != want {
			t.Fatalf("first run %s = %d, want %d (%s)", field, got, want, a.raw)
		}
	}
	if fmt.Sprint(a.body["scope_ids"]) != fmt.Sprint([]any{s.scope}) {
		t.Fatalf("first run scope_ids = %v, want [%s]", a.body["scope_ids"], s.scope)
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
		t.Fatalf("succeeded reducer rows after refinalize = %d, want 0 (deleted)", got)
	}
	if got := refinalizeWorkState(t, db, s.failedWorkload); got != "failed" {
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

	// The projector row has been claimed four times. From the v0.8.2
	// parent the re-enqueue keeps attempt_count, the projector claim
	// fence (eshu-hq/eshu#11185), and records it in
	// replay_attempt_baseline; v0.8.1 reset it to 0.
	db.exec(t, `UPDATE fact_work_items SET attempt_count = 4 WHERE scope_id = $1 AND stage = 'projector'`, s.scope)
	a2 := replayPost(h, refinalizePath, refinalizeRequest(s.scope))
	if a2.code != http.StatusOK || a2.body["status"] != "accepted" {
		t.Fatalf("second run = %d %s, want 200 accepted", a2.code, a2.raw)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector'
    AND attempt_count = 4 AND replay_attempt_baseline = 4`, s.scope); got != 1 {
		t.Fatalf("projector rows keeping attempt_count 4 as the baseline after the second run = %d, want 1", got)
	}
	if got := refinalizeNumber(a2, "enqueued"); got != 1 {
		t.Fatalf("second run enqueued = %d, want 1 (the upsert re-fires)", got)
	}
	for field, want := range map[string]int{
		"reducer_work_deleted": 0, "shared_intents_reopened": 0, "readiness_phases_cleared": 0,
		"generations_retired": 0, "shared_projection_acceptance_cleared": 0,
	} {
		if got := refinalizeNumber(a2, field); got != want {
			t.Fatalf("second run %s = %d, want %d (convergent: %s)", field, got, want, a2.raw)
		}
	}
	skipped2, _ := a2.body["skipped_scopes"].(map[string]any)
	if skipped2 == nil || skipped2["total"] != float64(0) {
		t.Fatalf("second run skipped_scopes = %v, want total 0", a2.body["skipped_scopes"])
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector' AND status = 'pending'`, s.scope); got != 1 {
		t.Fatalf("pending projector rows after the second run = %d, want still 1", got)
	}

	a3 := replayPost(h, refinalizePath, refinalizeRequest("nope-"+prefix))
	if a3.code != http.StatusOK || refinalizeNumber(a3, "enqueued") != 0 {
		t.Fatalf("unknown-only run = %d %s, want 200 with enqueued 0", a3.code, a3.raw)
	}
	skipped3, _ := a3.body["skipped_scopes"].(map[string]any)
	if skipped3 == nil || skipped3["total"] != float64(1) {
		t.Fatalf("unknown-only skipped_scopes = %v, want total 1", a3.body["skipped_scopes"])
	}

	for name, body := range map[string]any{
		"bad json":   `{not json`,
		"no body":    `{}`,
		"empty list": `{"scope_ids":[]}`,
		"null list":  `{"scope_ids":null}`,
		"bad type":   `{"scope_ids":"x"}`,
	} {
		if a := replayPost(h, refinalizePath, body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if code, _ := retirePost(h, refinalizePath, "wrong", refinalizeBody); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := replayPost(h, refinalizePath+"/", refinalizeBody); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	if got := db.count(t, `SELECT count(*) FROM admin_replay_requests`); got != 0 {
		t.Fatalf("admin_replay_requests rows = %d, want 0 (refinalize is keyless)", got)
	}
	if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
		t.Fatalf("governance audit delta = %v, want none (refinalize does not audit)", delta)
	}

	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_api_admin_mutation_lane_total", []string{`operation="refinalize"`, `result="ok"`}, 3},
		// The five 400s and the host 401 file rejected; the slash-twin 404
		// never enters the lane, so it files no lane series.
		{"eshu_api_admin_mutation_lane_total", []string{`operation="refinalize"`, `result="rejected"`}, 6},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="refinalize"`, `result="failed"`}, 0},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_refinalize"`}, 2},
		{"eshu_dp_recovery_scopes_skipped_total", nil, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}

// requireRefinalizeLaneDenials runs statements outside the refinalize
// manifest as the writer role directly, after a positive control. Each
// denied column is confirmed to exist in information_schema first, so a
// 42501 is the column grant and not a missing column (a missing column
// would answer 42703).
func requireRefinalizeLaneDenials(t *testing.T, db *retireLiveDB, writer liveRole) {
	t.Helper()
	if got := db.sqlStateAs(t, writer, `SELECT scope_id, active_generation_id, status FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
	}
	for _, c := range [][2]string{
		{"ingestion_scopes", "active_generation_id"},
		{"ingestion_scopes", "ingested_at"},
		{"fact_work_items", "payload"},
		{"scope_generations", "trigger_kind"},
		{"shared_projection_intents", "payload"},
		{"governance_audit_events", "event_id"},
	} {
		if n := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); n != 1 {
			t.Fatalf("column %s.%s is not in information_schema: the denial below would prove nothing", c[0], c[1])
		}
	}
	for _, q := range []string{
		`DELETE FROM ingestion_scopes WHERE scope_id = 'x'`,
		`UPDATE ingestion_scopes SET active_generation_id = 'x' WHERE scope_id = 'x'`,
		`SELECT payload FROM fact_work_items LIMIT 1`,
		`SELECT trigger_kind FROM scope_generations LIMIT 1`,
		`SELECT payload FROM shared_projection_intents LIMIT 1`,
		`SELECT event_id FROM governance_audit_events LIMIT 1`,
	} {
		if got := db.sqlStateAs(t, writer, q); got != "42501" {
			t.Fatalf("denied statement %.60q = SQLSTATE %q, want 42501", q, got)
		}
	}
}

// requireRefinalizeLaneFailsClosed boots the lane with one piece wrong at
// a time. Every case keeps the lane off the database: a local 503 (or, for
// a shared login, a refused boot), no row changed, no ledger row, no audit
// row, and the missing piece in the boot log.
func requireRefinalizeLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "refinalize_short", slices.Concat(
		slices.DeleteFunc(slices.Clone(grants), func(g coreserve.AdminMutationGrant) bool {
			return g.Table == "fact_work_items" && g.Privilege == coreserve.AdminMutationPrivilegeDelete
		}), probeRows))
	cases := []struct {
		name, writerDSN, wantLog string
	}{
		{
			"fence unit revoked", db.roleDSN(short, "auto"),
			"schema probe for the refinalize writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}),
			"schema probe for the refinalize writer role: failed (reason=connect_superuser)",
		},
		{"writer dsn absent", "", "writer pool (" + refinalizeWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := refinalizeSeed(t, db, fmt.Sprintf("rf%d", i))
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, refinalizeLaneEnv(tc.writerDSN))
			a := replayPost(b.handler, refinalizePath, refinalizeRequest(seed.scope))
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := refinalizeWorkState(t, db, seed.succWorkload); got != "succeeded" {
				t.Fatalf("a fail-closed boot moved the succeeded row to %q", got)
			}
			if got := db.count(t, `SELECT count(*) FROM admin_replay_requests`); got != 0 {
				t.Fatalf("a fail-closed boot wrote %d ledger rows, want 0", got)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a fail-closed boot appended audit rows: %v", delta)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		same := db.roleDSN(writer, "auto")
		env := refinalizeLaneEnv(same)
		env[retireAuditDSNEnv] = same
		env[retireAuditMaxConnsEnv] = ""
		if _, _, err := tryBootRetireLane(t, core.URL, env); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireRefinalizeLaneRevokedAfterBoot revokes the fence unit after a
// passing boot probe, which the probe cannot see. Each request answers
// core's 500 with no role name, password, or SQL in the body, no audit or
// ledger row is written, the transaction rolls back, and the lane counter
// and the store error log carry the failure.
func requireRefinalizeLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, writer liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, refinalizeLaneEnv(db.roleDSN(writer, "auto")))
	h := b.handler
	failedBefore := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="refinalize"`, `result="failed"`)
	s := refinalizeSeed(t, db, "rv")
	before := db.auditReasons(t)
	db.exec(t, fmt.Sprintf(`REVOKE DELETE ON fact_work_items FROM %s`, writer.name))
	t.Cleanup(func() {
		db.exec(t, fmt.Sprintf(`GRANT DELETE ON fact_work_items TO %s`, writer.name))
	})
	a := replayPost(h, refinalizePath, refinalizeRequest(s.scope))
	if a.code != http.StatusInternalServerError || a.raw != `{"detail":"refinalize failed","error":"Internal Server Error"}` {
		t.Fatalf("revoked grant = %d %s, want core's exact 500", a.code, a.raw)
	}
	if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
		t.Fatalf("the 500 body leaks the role identity: %s", a.raw)
	}
	if got := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="refinalize"`, `result="failed"`); got != failedBefore+1 {
		t.Fatalf("failed lane requests = %v, want %v", got, failedBefore+1)
	}
	if !strings.Contains(logs.String(), "42501") {
		t.Fatalf("boot log lacks the 42501 SQLSTATE; logs:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), writer.password) {
		t.Fatal("the log carries the role password")
	}
	if got := refinalizeWorkState(t, db, s.succWorkload); got != "succeeded" {
		t.Fatalf("the aborted run moved the succeeded row to %q: the transaction did not roll back", got)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector'`, s.scope); got != 0 {
		t.Fatalf("the aborted run left %d projector rows: the transaction did not roll back", got)
	}
	if got := db.count(t, `SELECT count(*) FROM admin_replay_requests`); got != 0 {
		t.Fatalf("the aborted run wrote %d ledger rows, want 0", got)
	}
	if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
		t.Fatalf("the aborted run appended audit rows: %v", delta)
	}
	if a := replayPost(h, refinalizePath, refinalizeRequest(s.scope)); a.code != http.StatusInternalServerError {
		t.Fatalf("retry = %d %s, want the same 500 (no ledger strands the retry)", a.code, a.raw)
	}
}
