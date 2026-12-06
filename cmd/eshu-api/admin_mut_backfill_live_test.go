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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// TestAdminMutationBackfillLive is the #318 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's backfill manifest
// and a separate audit role holding only GovernanceAuditAppendGrants (each
// plus the probe rows), pools in all three plan_cache_mode values, every
// status the route answers, the shared admin_replay_requests ledger against
// the replay lane in both directions, the audit rows and metrics each
// answer leaves, the denials outside both manifests, every fail-closed
// boot, a grant revoked after boot, OFF rollback, and two replicas
// posting keyless and keyed requests concurrently. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres CI job runs it and fails on a skip.
func TestAdminMutationBackfillLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the backfill lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationBackfill)
	if !ok {
		t.Fatal("coreserve lists no backfill manifest")
	}
	replayManifest, ok := adminMutationManifest(coreserve.AdminMutationReplay)
	if !ok {
		t.Fatal("coreserve lists no replay manifest")
	}
	t.Logf("backfill manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "backfill_w", slices.Concat(manifest.Grants, probeRows))
	replayWriter := db.createLoginRole(t, "backfill_rw", slices.Concat(replayManifest.Grants, probeRows))
	audit := db.createLoginRole(t, "backfill_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireBackfillLaneServes(t, db, writer, replayWriter, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireBackfillLaneDenials(t, db, writer, audit)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireBackfillLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireBackfillLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"accepted"}`)
		}))
		defer core.Close()
		seed := backfillSeed(t, db, "off")
		env := backfillLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[backfillFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := backfillPost(b.handler, backfillPath, "", backfillRequest(seed.scope, seed.gen, "off"))
		if a.code != http.StatusOK || a.raw != `{"status":"accepted"}` || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", a.code, a.raw, coreHits.Load())
		}
		if got := backfillRows(t, db, seed.scope); got != 0 || replayLedger(t, db, "off-key") != "" {
			t.Fatalf("OFF touched the database: %d rows, ledger %q", got, replayLedger(t, db, "off-key"))
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireBackfillLaneContention(t, db, writer, audit)
	})
}

// requireBackfillLaneDenials runs statements outside the backfill and audit
// manifests as each role directly, after a positive control.
func requireBackfillLaneDenials(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	// The writer holds no SELECT on fact_backfill_requests (INSERT-only),
	// so the positive control reads its granted ledger SELECT columns.
	if got := db.sqlStateAs(t, writer, `SELECT idempotency_key, replayed_count, request_fingerprint, status, work_item_ids FROM admin_replay_requests LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
	}
	// Each SELECT below names a real column the manifest does not grant on
	// a granted table, so a 42501 is the column grant and not a missing
	// column (a missing column would answer 42703).
	for _, c := range [][2]string{
		{"fact_backfill_requests", "backfill_request_id"},
		{"fact_backfill_requests", "created_at"},
		{"admin_replay_requests", "created_at"},
		{"admin_replay_requests", "completed_at"},
	} {
		if n := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); n != 1 {
			t.Fatalf("%s.%s is not a column in core's schema (count %d): the denial below would not prove the grant", c[0], c[1], n)
		}
	}
	for _, stmt := range []string{
		`SELECT backfill_request_id FROM fact_backfill_requests`,
		`SELECT created_at FROM fact_backfill_requests`,
		`UPDATE fact_backfill_requests SET operator_note = 'denied'`,
		`DELETE FROM fact_backfill_requests`,
		`SELECT created_at FROM admin_replay_requests`,
		`SELECT completed_at FROM admin_replay_requests`,
		`DELETE FROM admin_replay_requests`,
		`SELECT scope_id FROM ingestion_scopes`,
		`SELECT generation_id FROM scope_generations`,
		`SELECT work_item_id FROM fact_work_items`,
		`INSERT INTO fact_work_items (work_item_id) VALUES ('denied')`,
		`UPDATE fact_work_items SET status = 'pending'`,
		`DELETE FROM fact_work_items`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	for _, stmt := range []string{
		`SELECT backfill_request_id FROM fact_backfill_requests`,
		`SELECT idempotency_key FROM admin_replay_requests`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

// requireBackfillLaneServes boots the backfill and replay lanes with every
// pool in mode and drives every answer of the backfill route through the
// real handler chain, plus the shared-ledger 409 in both directions.
func requireBackfillLaneServes(t *testing.T, db *retireLiveDB, writer, replayWriter, audit liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := backfillLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode))
	env[replayFlag] = "true"
	env[replayWriterDSNEnv] = db.roleDSN(replayWriter, mode)
	b, logs := bootRetireLane(t, core.URL, env)
	for _, op := range []string{"backfill", "replay"} {
		if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"`+op+`"`) {
			t.Fatalf("%s lane not wired; logs:\n%s", op, logs.String())
		}
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 3 {
		t.Fatalf("probe passed %d times, want the backfill writer, the replay writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationBackfill)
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

	s := backfillSeed(t, db, prefix)
	rs := replaySeed(t, db, prefix+"-rp", 0)
	before := db.auditReasons(t)
	h := b.handler
	key := func(n string) string { return prefix + "-" + n }
	body := backfillRequest(s.scope, s.gen, "live proof")

	// Keyless: each POST records one new row, by decision.
	ids := map[string]bool{}
	for range 2 {
		a := backfillPost(h, backfillPath, "", body)
		if a.code != http.StatusOK || backfillID(a) == "" {
			t.Fatalf("keyless backfill = %d %s, want 200 with a backfill_request_id", a.code, a.raw)
		}
		if _, keyed := a.body["idempotency_key"]; keyed {
			t.Fatalf("keyless backfill: %s, want no key fields", a.raw)
		}
		ids[backfillID(a)] = true
	}
	if len(ids) != 2 {
		t.Fatalf("two keyless backfills recorded ids %v, want two distinct (a re-run records a second row)", ids)
	}
	if got := backfillRows(t, db, s.scope); got != 2 {
		t.Fatalf("keyless rows for %s = %d, want 2", s.scope, got)
	}

	// By generation_id alone.
	if a := backfillPost(h, backfillPath, "", map[string]any{"generation_id": s.gen, "operator_note": "live proof"}); a.code != http.StatusOK || backfillID(a) == "" {
		t.Fatalf("generation-only backfill = %d %s, want 200 with a backfill_request_id", a.code, a.raw)
	} else if got := backfillGenRows(t, db, s.gen); got != 3 {
		t.Fatalf("generation rows for %s = %d, want 3 (two full plus the generation-only row)", s.gen, got)
	}

	// Keyed: first records one row, same-key retries replay it.
	a := backfillPost(h, backfillPath, key("one"), body)
	if a.code != http.StatusOK || a.duplicate() || backfillID(a) == "" || a.body["idempotency_key"] != key("one") {
		t.Fatalf("fresh keyed = %d %s, want 200 duplicate false echoing the key", a.code, a.raw)
	}
	if got := replayLedger(t, db, key("one")); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}
	for _, path := range []string{backfillPath, backfillV1Path} {
		if a := backfillPost(h, path, key("one"), body); a.code != http.StatusOK || !a.duplicate() || backfillID(a) == "" {
			t.Fatalf("%s same key = %d %s, want 200 duplicate true with the recorded row", path, a.code, a.raw)
		}
	}
	other := backfillRequest(s.scope, s.gen, "another note")
	if a := backfillPost(h, backfillPath, key("one"), other); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "Idempotency-Key was already used with a different request") {
		t.Fatalf("same key other note = %d %s, want the reused-key 409", a.code, a.raw)
	}
	foreign := key("foreign")
	backfillPlantCompletedKey(t, db, foreign)
	if a := backfillPost(h, backfillPath, foreign, body); a.code != http.StatusConflict {
		t.Fatalf("a key another request completed = %d %s, want 409", a.code, a.raw)
	}

	// Invalid headers: 400 with a deny event, no row and no ledger claim.
	long := strings.Repeat("k", 256)
	for name, keys := range map[string][]string{
		"blank":     {""},
		"repeated":  {"a", "b"},
		"256 bytes": {long},
		"non-ascii": {"kéy"},
	} {
		rowsBefore := backfillRows(t, db, s.scope)
		if a := backfillKeyedPost(h, backfillPath, keys, body); a.code != http.StatusBadRequest ||
			!strings.Contains(a.raw, "Idempotency-Key must be a single value") {
			t.Fatalf("%s header = %d %s, want 400", name, a.code, a.raw)
		}
		if got := backfillRows(t, db, s.scope); got != rowsBefore {
			t.Fatalf("%s header recorded a row: %d before, %d after", name, rowsBefore, got)
		}
	}

	// Unknown scope_id: FK 23503 maps to 404 (coreserve v0.9.5,
	// eshu-hq/eshu#11778) both keyless and keyed, and the atomic keyed
	// tx rolls back the ledger claim so no in_progress row is stranded;
	// the same key then succeeds against a valid scope.
	unknown := s.scope + "-missing"
	if a := backfillPost(h, backfillPath, "", backfillRequest(unknown, "", "live proof")); a.code != http.StatusNotFound ||
		!strings.Contains(a.raw, "no ingestion scope matches scope_id") {
		t.Fatalf("unknown scope = %d %s, want 404", a.code, a.raw)
	}
	if a := backfillPost(h, backfillPath, key("unknown"), backfillRequest(unknown, "", "live proof")); a.code != http.StatusNotFound ||
		!strings.Contains(a.raw, "no ingestion scope matches scope_id") {
		t.Fatalf("unknown scope keyed = %d %s, want 404", a.code, a.raw)
	}
	if got := replayLedger(t, db, key("unknown")); got != "" {
		t.Fatalf("unknown scope ledger = %q, want empty (rolled back atomically)", got)
	}
	if a := backfillPost(h, backfillPath, key("unknown"), body); a.code != http.StatusOK || a.duplicate() || backfillID(a) == "" {
		t.Fatalf("valid retry after 404 = %d %s, want fresh keyed 200", a.code, a.raw)
	}
	if got := replayLedger(t, db, key("unknown")); got != "completed" {
		t.Fatalf("ledger after valid retry = %q, want completed", got)
	}

	for name, reqBody := range map[string]any{
		"neither selector":       map[string]any{"operator_note": "live proof"},
		"missing selector blank": map[string]any{"scope_id": " ", "generation_id": " "},
		"bad json":               `{not json`,
	} {
		if a := backfillKeyedPost(h, backfillPath, nil, reqBody); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if code, _ := retirePost(h, backfillPath, "wrong", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := backfillPost(h, backfillPath+"/", "", body); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	// The shared ledger, both directions: a key replay completed is a
	// reused key on backfill, and a key backfill completed is one on
	// replay.
	shared := key("shared")
	if a := replayPost(h, replayPath, replayRequest(shared, map[string]any{"work_item_ids": []string{rs.redFailed}})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("replay on the shared ledger = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}
	if a := backfillPost(h, backfillPath, shared, body); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "Idempotency-Key was already used with a different request") {
		t.Fatalf("backfill with a replay-completed key = %d %s, want the reused-key 409", a.code, a.raw)
	}
	if a := replayPost(h, replayPath, replayRequest(key("one"), map[string]any{"work_item_ids": []string{rs.redFailed}})); a.code != http.StatusConflict ||
		!strings.Contains(a.raw, "different replay parameters") {
		t.Fatalf("replay with a backfill-completed key = %d %s, want the replay 409", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"backfill_accepted":                        5,
		"backfill_idempotent_replay":               2,
		"backfill_idempotency_key_reused":          3,
		"backfill_refused_invalid_idempotency_key": 4,
		"backfill_refused_unknown_scope":           2,
		"replay_accepted":                          1,
		"replay_idempotency_key_reused":            1,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: bad-JSON, missing-selector, 401 and 404 paths stay silent", got, wantAudit)
	}
	if got := replayText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'backfill_%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}

	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_api_admin_mutation_lane_total", []string{`operation="backfill"`, `result="ok"`}, 7},
		// rejected = 7 bad-request 400s (4 invalid headers, neither/blank
		// selector, bad JSON), 3 reused-key 409s, 2 unknown-scope 404s,
		// and the slash-twin 404 the lane terminal files.
		{"eshu_api_admin_mutation_lane_total", []string{`operation="backfill"`, `result="rejected"`}, 13},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="backfill"`, `result="failed"`}, 0},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_backfill"`}, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}
