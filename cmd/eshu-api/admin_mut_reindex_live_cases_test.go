// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// requireReindexLaneServes boots the reindex and replay lanes with every
// pool in mode and drives every answer of the reindex route through the
// real handler chain, plus the shared-ledger 409 in both directions.
func requireReindexLaneServes(t *testing.T, db *retireLiveDB, writer, replayWriter, audit liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := reindexLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode), db.roleDSN(replayWriter, mode))
	b, logs := bootRetireLane(t, core.URL, env)
	for _, op := range []string{"reindex", "replay"} {
		if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"`+op+`"`) {
			t.Fatalf("%s lane not wired; logs:\n%s", op, logs.String())
		}
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 3 {
		t.Fatalf("probe passed %d times, want the reindex writer, the replay writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationReindex)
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

	s := reindexSeed(t, db, prefix)
	selectors := reindexSelectors(prefix, s)
	before := db.auditReasons(t)
	h := b.handler
	key := func(n string) string { return prefix + "-" + n }

	a := reindexPostKey(h, reindexPath, "key", key("fleet"), reindexFleetBody())
	if a.code != http.StatusAccepted || a.body["status"] != "accepted" || a.body["ingester"] != "repository" ||
		a.body["scope"] != "workspace" || a.body["force"] != true || a.body["duplicate"] != false ||
		a.body["idempotency_key"] != key("fleet") {
		t.Fatalf("fresh fleet = %d %s, want the keyed 202 with the fleet body", a.code, a.raw)
	}
	first, err := time.Parse(time.RFC3339Nano, fmt.Sprint(a.body["requested_at"]))
	if err != nil {
		t.Fatalf("fleet requested_at %v: %v", a.body["requested_at"], err)
	}
	if got := reindexFleetWatermark(t, db); !got.Equal(first) {
		t.Fatalf("stored fleet watermark %v, want the answered %v", got, first)
	}
	if a := reindexPost(h, reindexPath, reindexFleetBody()); a.code != http.StatusAccepted {
		t.Fatalf("keyless fleet = %d %s, want 202", a.code, a.raw)
	}
	stored := reindexFleetWatermark(t, db)
	if stored.Before(first) {
		t.Fatalf("fleet watermark went back from %v to %v", first, stored)
	}
	if a := reindexPostKey(h, reindexPath, "key", key("fleet"), reindexFleetBody()); a.code != http.StatusAccepted || a.body["duplicate"] != true {
		t.Fatalf("same fleet key = %d %s, want the duplicate 202", a.code, a.raw)
	}
	if dup, err := time.Parse(time.RFC3339Nano, fmt.Sprint(a.body["requested_at"])); err != nil || !dup.Equal(first) {
		t.Fatalf("duplicate answered requested_at %v, want the recorded %v", a.body["requested_at"], first)
	}
	if got := reindexFleetWatermark(t, db); !got.Equal(stored) {
		t.Fatalf("a duplicate fleet moved the watermark from %v to %v", stored, got)
	}
	if a := reindexPostKey(h, reindexPath, "key", key("fleet"), reindexRepoBody(selectors[:1])); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "Idempotency-Key was already used with a different request") {
		t.Fatalf("fleet key with a repository body = %d %s, want the reindex 409", a.code, a.raw)
	}

	r := reindexPostKey(h, reindexPath, "key", key("repo"), reindexRepoBody(selectors[:1]))
	if r.code != http.StatusAccepted || r.body["duplicate"] != false {
		t.Fatalf("fresh repository = %d %s, want the keyed 202", r.code, r.raw)
	}
	if got, want := reindexEntries(r), []string{s.byRepoID + "@" + prefix + "-rid-a"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("repository entries = %v, want %v", got, want)
	}
	if marks := reindexRepoWatermarks(t, db, []string{s.byRepoID}); len(marks) != 1 {
		t.Fatalf("repository watermarks = %v, want the one recorded row", marks)
	}
	dupRepo := reindexPostKey(h, reindexPath, "key", key("repo"), reindexRepoBody(selectors[:1]))
	if dupRepo.code != http.StatusAccepted || dupRepo.body["duplicate"] != true {
		t.Fatalf("same repository key = %d %s, want the duplicate 202", dupRepo.code, dupRepo.raw)
	}
	if got, want := reindexEntries(dupRepo), reindexEntries(r); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("repository duplicate = %v, want the recorded %v", got, want)
	}

	for _, path := range []string{reindexPath, reindexV1Path} {
		if a := reindexPostKey(h, path, "key", key("fleet"), reindexFleetBody()); a.code != http.StatusAccepted || a.body["duplicate"] != true {
			t.Fatalf("%s same fleet key = %d %s, want the duplicate 202", path, a.code, a.raw)
		}
	}

	for name, body := range map[string]any{
		"bad json":                `{not json`,
		"unknown field":           `{"scope":"workspace","path":"/src/app"}`,
		"trailing data":           `{}{}`,
		"force false":             `{"force":false}`,
		"bad ingester":            `{"ingester":"terraform"}`,
		"bad scope":               `{"scope":"tenant"}`,
		"repositories with fleet": `{"scope":"workspace","repositories":["s1"]}`,
		"no repositories":         `{"scope":"repository"}`,
		"empty repositories":      `{"scope":"repository","repositories":[]}`,
		"blank selector":          `{"scope":"repository","repositories":["s1","  "]}`,
		"unknown selector":        `{"scope":"repository","repositories":["` + prefix + `-nope"]}`,
		"ambiguous selector":      `{"scope":"repository","repositories":["` + s.ambName + `"]}`,
		"non-git scope":           `{"scope":"repository","repositories":["` + s.plainName + `"]}`,
	} {
		if a := reindexPostKey(h, reindexPath, "key", key("bad"), body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if got := replayLedger(t, db, key("bad")); got != "" {
		t.Fatalf("a refused request consumed its key: ledger %q", got)
	}
	if got := reindexFleetWatermark(t, db); !got.Equal(stored) {
		t.Fatalf("a refused request moved the fleet watermark from %v to %v", stored, got)
	}
	if code, _ := retirePost(h, reindexPath, "wrong", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := reindexPost(h, reindexPath+"/", reindexFleetBody()); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	// The shared ledger, both directions: a key replay completed is a
	// reused key on reindex, and a key reindex completed is one on replay.
	rs := replaySeed(t, db, prefix+"-rp", 0)
	if a := replayPost(h, replayPath, replayRequest(key("shared"), map[string]any{"work_item_ids": []string{rs.projDead}})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("replay on the shared ledger = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}
	if a := reindexPostKey(h, reindexPath, "key", key("shared"), reindexFleetBody()); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "Idempotency-Key was already used with a different request") {
		t.Fatalf("reindex with a replay-completed key = %d %s, want the reindex 409", a.code, a.raw)
	}
	if a := replayPost(h, replayPath, replayRequest(key("fleet"), map[string]any{"work_item_ids": []string{rs.projDead}})); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "different replay parameters") {
		t.Fatalf("replay with a reindex-completed key = %d %s, want the replay 409", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"reindex_accepted":                                2,
		"repository_reindex_accepted":                     1,
		"reindex_idempotent_replay":                       4,
		"reindex_idempotency_key_reused":                  2,
		"repository_reindex_refused_unresolved_selectors": 3,
		"replay_accepted":                                 1,
		"replay_idempotency_key_reused":                   1,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: the decode 400s, the 401, and the 404 stay silent", got, wantAudit)
	}
	if got := replayText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'reindex_%' OR reason_code LIKE 'repository_reindex_%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}

	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_api_admin_mutation_lane_total", []string{`operation="reindex"`, `result="ok"`}, 7},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="reindex"`, `result="rejected"`}, 16},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="reindex"`, `result="failed"`}, 0},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_reindex"`}, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}

// requireReindexLaneDenials runs statements outside the reindex and
// audit manifests as each role directly, after a positive control, and
// pins the one residual the reindex manifest carries: SELECT(payload) on
// any ingestion_scopes row (README, Owner decisions 7).
func requireReindexLaneDenials(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	if got := db.sqlStateAs(t, writer, `SELECT scope_id, scope_kind FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
	}
	if got := db.sqlStateAs(t, writer, `SELECT payload FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("residual: writer reading payload = SQLSTATE %q, want allowed (the catalog matcher reads the whole payload)", got)
	}
	// Each SELECT below names a real column the manifest does not grant on a
	// granted table, so a 42501 is the column grant and not a missing column
	// (a missing column would answer 42703).
	for _, c := range [][2]string{
		{"runtime_ingester_control", "scan_request_status"},
		{"runtime_ingester_control", "reindex_request_status"},
		{"runtime_ingester_control", "scan_request_requested_at"},
		{"repository_reindex_requests", "scope_id"},
		{"admin_replay_requests", "created_at"},
		{"admin_replay_requests", "completed_at"},
	} {
		if n := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); n != 1 {
			t.Fatalf("%s.%s is not a column in core's schema (count %d): the denial below would not prove the grant", c[0], c[1], n)
		}
	}
	for _, stmt := range []string{
		`SELECT scan_request_status FROM runtime_ingester_control`,
		`SELECT reindex_request_status FROM runtime_ingester_control`,
		`UPDATE runtime_ingester_control SET scan_request_status = 'pending'`,
		`DELETE FROM runtime_ingester_control`,
		`SELECT source_key FROM ingestion_scopes`,
		`SELECT ingested_at FROM ingestion_scopes`,
		`UPDATE ingestion_scopes SET payload = '{}'::jsonb`,
		`DELETE FROM ingestion_scopes`,
		`SELECT work_item_id FROM fact_work_items`,
		`UPDATE repository_reindex_requests SET scope_id = 'denied'`,
		`DELETE FROM repository_reindex_requests`,
		`SELECT completed_at FROM admin_replay_requests`,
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
		`SELECT idempotency_key FROM admin_replay_requests`,
		`SELECT scope_id FROM repository_reindex_requests`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

// requireReindexLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, no ledger
// row, no audit row, and the missing piece in the boot log.
func requireReindexLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "reindex_short",
		slices.Concat(withoutColumn(grants, "ingestion_scopes", coreserve.AdminMutationPrivilegeSelect, "payload"), probeRows))
	noProbe := db.createLoginRole(t, "reindex_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"catalog unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the reindex writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the reindex writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + retireAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + reindexWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			s := reindexSeed(t, db, fmt.Sprintf("rf%d", i))
			before := db.auditReasons(t)
			mark := reindexFleetWatermark(t, db)
			b, logs := bootRetireLane(t, core.URL, reindexLaneEnv(tc.writerDSN, tc.auditDSN, ""))
			key := fmt.Sprintf("rf%d-key", i)
			a := reindexPostKey(b.handler, reindexPath, "key", key, reindexFleetBody())
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := reindexFleetWatermark(t, db); !got.Equal(mark) {
				t.Fatalf("a fail-closed boot moved the fleet watermark from %v to %v", mark, got)
			}
			if got := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(got) != 0 {
				t.Fatalf("a fail-closed boot recorded repository watermarks: %v", got)
			}
			if got := replayLedger(t, db, key); got != "" {
				t.Fatalf("a fail-closed boot claimed the key: ledger %q", got)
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
		if _, _, err := tryBootRetireLane(t, core.URL, reindexLaneEnv(same, same, "")); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}
