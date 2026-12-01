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

// TestAdminMutationDeadLetterLive is the #323 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's dead-letter
// manifest and a separate audit role holding only
// GovernanceAuditAppendGrants (each plus the probe rows), pools in all
// three plan_cache_mode values, every status the route answers, the
// optional header key against the replay lane in both directions, the audit
// rows and metrics each answer leaves, the denials outside both manifests,
// every fail-closed boot, grants revoked after boot, OFF rollback, and two
// replicas dead-lettering concurrently. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
func TestAdminMutationDeadLetterLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the dead-letter lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationDeadLetter)
	if !ok {
		t.Fatal("coreserve lists no dead_letter manifest")
	}
	replayManifest, ok := adminMutationManifest(coreserve.AdminMutationReplay)
	if !ok {
		t.Fatal("coreserve lists no replay manifest")
	}
	t.Logf("dead_letter manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "dead_letter_w", slices.Concat(manifest.Grants, probeRows))
	replayWriter := db.createLoginRole(t, "dead_letter_rw", slices.Concat(replayManifest.Grants, probeRows))
	audit := db.createLoginRole(t, "dead_letter_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireDeadLetterLaneServes(t, db, writer, replayWriter, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		if got := db.sqlStateAs(t, writer, `SELECT status, failure_class FROM fact_work_items LIMIT 1`); got != "" {
			t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
		}
		for _, stmt := range []string{
			`SELECT payload FROM fact_work_items`,
			`SELECT last_requeue_reason FROM fact_work_items`,
			`SELECT * FROM fact_work_items`,
			`UPDATE fact_work_items SET domain = 'x'`,
			`UPDATE fact_work_items SET attempt_count = 0`,
			`DELETE FROM fact_work_items`,
			`INSERT INTO fact_work_items (work_item_id) VALUES ('denied')`,
			`TRUNCATE fact_work_items`,
			`SELECT scope_id FROM ingestion_scopes`,
			`SELECT generation_id FROM scope_generations`,
			`INSERT INTO fact_replay_events (replay_event_id) VALUES ('denied')`,
			`SELECT completed_at FROM admin_replay_requests`,
			`DELETE FROM admin_replay_requests`,
			`SELECT event_id FROM governance_audit_events`,
			`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		} {
			if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
				t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
			}
		}
		for _, stmt := range []string{
			`SELECT work_item_id FROM fact_work_items`,
			`SELECT idempotency_key FROM admin_replay_requests`,
			`UPDATE fact_work_items SET status = 'pending'`,
		} {
			if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
				t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
			}
		}
		deadLetterLockDenied(t, db, writer)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireDeadLetterLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireDeadLetterLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"dead-lettered","count":0}`)
		}))
		defer core.Close()
		seed := deadLetterSeed(t, db, "off", 0)
		env := deadLetterLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[deadLetterFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := deadLetterPost(b.handler, deadLetterPath, "off-key", map[string]any{"work_item_ids": []string{seed.redFailed}})
		if a.code != http.StatusOK || a.raw != `{"status":"dead-lettered","count":0}` || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", a.code, a.raw, coreHits.Load())
		}
		if got := replayStatus(t, db, seed.redFailed); got != "failed" || replayLedger(t, db, "off-key") != "" {
			t.Fatalf("OFF touched the database: status %q, ledger %q", got, replayLedger(t, db, "off-key"))
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireDeadLetterLaneContention(t, db, writer, audit)
	})
}

// requireDeadLetterLaneServes boots the dead-letter lane (plus the replay
// lane for the shared-ledger cross-operation legs) with every pool in mode
// and drives every answer of the route through the real handler chain.
func requireDeadLetterLaneServes(t *testing.T, db *retireLiveDB, writer, replayWriter, audit liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := deadLetterLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode))
	env[replayFlag] = "true"
	env[replayWriterDSNEnv] = db.roleDSN(replayWriter, mode)
	b, logs := bootRetireLane(t, core.URL, env)
	for _, op := range []string{"dead_letter", "replay"} {
		if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"`+op+`"`) {
			t.Fatalf("%s lane not wired; logs:\n%s", op, logs.String())
		}
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 3 {
		t.Fatalf("probe passed %d times, want the dead-letter writer, the replay writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationDeadLetter)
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

	s := deadLetterSeed(t, db, prefix, 0)
	before := db.auditReasons(t)
	h := b.handler

	// Keyless scope selector: the four retry_exhausted rows move, the
	// failure_class filter is not a selector on its own, and the
	// superseded-generation row moves too — dead-letter has no fence.
	scoped := deadLetterPost(h, deadLetterPath, "", map[string]any{
		"scope_id": s.scope, "failure_class": "retry_exhausted", "operator_note": "scope note",
	})
	if scoped.code != http.StatusOK || deadLetterCount(scoped) != 4 {
		t.Fatalf("keyless scope dead-letter = %d %s, want 200 count 4", scoped.code, scoped.raw)
	}
	if _, keyed := scoped.body["idempotency_key"]; keyed {
		t.Fatalf("keyless scope dead-letter carries key fields: %s", scoped.raw)
	}
	if _, dup := scoped.body["duplicate"]; dup {
		t.Fatalf("keyless scope dead-letter carries a duplicate field: %s", scoped.raw)
	}

	// Keyed explicit ids: only the failed row moves; the claimed and
	// succeeded ids are left alone.
	const note = "live proof"
	idKey := prefix + "-id"
	idBody := map[string]any{"work_item_ids": []string{s.redFailed, s.claimed, s.succWorkload}, "stage": "reducer", "limit": 10, "operator_note": note}
	fresh := deadLetterPost(h, deadLetterPath, idKey, idBody)
	if fresh.code != http.StatusOK || deadLetterCount(fresh) != 1 || fresh.duplicate() || fresh.body["idempotency_key"] != idKey {
		t.Fatalf("fresh keyed = %d %s, want 200 count 1 with the key echoed", fresh.code, fresh.raw)
	}
	if got := replayLedger(t, db, idKey); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}
	for _, path := range []string{deadLetterPath, deadLetterV1Path} {
		dup := deadLetterPost(h, path, idKey, idBody)
		if dup.code != http.StatusOK || !dup.duplicate() || deadLetterCount(dup) != 1 || dup.body["idempotency_key"] != idKey {
			t.Fatalf("%s same key = %d %s, want 200 duplicate true with the recorded count", path, dup.code, dup.raw)
		}
		if _, ok := dup.body["items"]; ok {
			t.Fatalf("%s duplicate carries items: %s", path, dup.raw)
		}
	}
	// The duplicate run nests nothing again: the note is still single.
	if got := deadLetterRowState(t, db, s.redFailed); got != "dead_letter/operator_dead_letter/-/"+note+"/failed" {
		t.Fatalf("row after duplicates = %q, want the note nested once", got)
	}
	if a := deadLetterPost(h, deadLetterPath, idKey, map[string]any{
		"work_item_ids": []string{s.redFailed}, "operator_note": "other note",
	}); a.code != http.StatusConflict {
		t.Fatalf("key reused with another note = %d %s, want 409", a.code, a.raw)
	}

	// A second note on a dead-lettered row folds the first under
	// prior_failure; OFF/ON parity compares this nested note, not just
	// status.
	if a := deadLetterPost(h, deadLetterPath, "", map[string]any{
		"work_item_ids": []string{s.projDead}, "operator_note": "second note",
	}); a.code != http.StatusOK || deadLetterCount(a) != 1 {
		t.Fatalf("second note = %d %s, want 200 count 1", a.code, a.raw)
	}
	scopeNote := "dead_letter/retry_exhausted/-/scope note/dead_letter"
	for id, want := range map[string]string{
		s.projDead:     "dead_letter/retry_exhausted/-/second note/dead_letter",
		s.redImage:     scopeNote,
		s.redPackage:   scopeNote,
		s.projStale:    scopeNote,
		s.redFailed:    "dead_letter/operator_dead_letter/-/" + note + "/failed",
		s.unsafe:       "dead_letter/input_invalid/-/-/-",
		s.claimed:      "claimed/-/w/-/-",
		s.succWorkload: "succeeded/-/-/-/-",
	} {
		if got := deadLetterRowState(t, db, id); got != want {
			t.Fatalf("row %s = %q, want %q", id, got, want)
		}
	}

	for name, body := range map[string]any{
		"no selector":    map[string]any{"failure_class": "retry_exhausted"},
		"bad json":       `{not json`,
		"invalid header": map[string]any{"scope_id": s.scope},
	} {
		key := ""
		if name == "invalid header" {
			key = "   "
		}
		if a := deadLetterPost(h, deadLetterPath, key, body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if code, _ := retirePost(h, deadLetterPath, "wrong", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := deadLetterPost(h, deadLetterPath+"/", "", idBody); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	// The shared ledger, both directions: a key replay completed is a
	// reused key on dead-letter, and a key dead-letter completed is one on
	// replay.
	shared := prefix + "-shared"
	if a := replayPost(h, replayPath, replayRequest(shared, map[string]any{"work_item_ids": []string{s.xFailed1}})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("replay on the shared ledger = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}
	if a := deadLetterPost(h, deadLetterPath, shared, map[string]any{"work_item_ids": []string{s.xFailed1}}); a.code != http.StatusConflict {
		t.Fatalf("dead-letter with a replay-completed key = %d %s, want 409", a.code, a.raw)
	}
	other := prefix + "-other"
	if a := deadLetterPost(h, deadLetterPath, other, map[string]any{"work_item_ids": []string{s.xFailed2}, "operator_note": note}); a.code != http.StatusOK || deadLetterCount(a) != 1 {
		t.Fatalf("dead-letter on the shared ledger = %d %s, want 200 count 1", a.code, a.raw)
	}
	if a := replayPost(h, replayPath, replayRequest(other, map[string]any{"work_item_ids": []string{s.xFailed2}})); a.code != http.StatusConflict {
		t.Fatalf("replay with a dead-letter-completed key = %d %s, want 409", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"dead_letter_accepted":                        4,
		"dead_letter_idempotent_replay":               2,
		"dead_letter_idempotency_key_reused":          2,
		"dead_letter_refused_invalid_idempotency_key": 1,
		"replay_accepted":                             1,
		"replay_idempotency_key_reused":               1,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: the no-selector and bad-JSON 400s, the 401, and the 404 stay silent", got, wantAudit)
	}
	if got := replayText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'dead_letter_%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}
	// The slash twin answers the library mux's 404 through the ON lane, so
	// it files a rejected outcome (like the reopen lane's); only the host
	// 401 stays outside the lane entirely.
	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_api_admin_mutation_lane_total", []string{`operation="dead_letter"`, `result="ok"`}, 6},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="dead_letter"`, `result="rejected"`}, 6},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="dead_letter"`, `result="failed"`}, 0},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_dead_letter"`}, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}
