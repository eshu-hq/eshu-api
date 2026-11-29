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

// TestAdminMutationReplayLive is the #331 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's replay manifest
// and a separate audit role holding only GovernanceAuditAppendGrants (each
// plus the probe rows), pools in all three plan_cache_mode values, every
// status the route answers, the ledger, events, audit rows and metrics
// each answer leaves, the denials outside both manifests, every fail-closed
// boot, a grant revoked after boot, OFF rollback, and two replicas
// replaying concurrently. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the live-postgres CI job runs it and fails on a skip.
func TestAdminMutationReplayLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the replay lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationReplay)
	if !ok {
		t.Fatal("coreserve lists no replay manifest")
	}
	t.Logf("replay manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "replay_w", slices.Concat(manifest.Grants, probeRows))
	audit := db.createLoginRole(t, "replay_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireReplayLaneServes(t, db, writer, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		if got := db.sqlStateAs(t, writer, `SELECT status, failure_class FROM fact_work_items LIMIT 1`); got != "" {
			t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
		}
		for _, stmt := range []string{
			`SELECT payload FROM fact_work_items`,
			`SELECT * FROM fact_work_items`,
			`UPDATE fact_work_items SET domain = 'x'`,
			`DELETE FROM fact_work_items`,
			`SELECT operator_note FROM fact_replay_events`,
			`UPDATE scope_generations SET status = 'active'`,
			`SELECT source_key FROM ingestion_scopes`,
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
			`SELECT work_item_id FROM fact_work_items`,
			`SELECT idempotency_key FROM admin_replay_requests`,
			`UPDATE fact_work_items SET status = 'pending'`,
		} {
			if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
				t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
			}
		}
	})

	t.Run("fail closed", func(t *testing.T) {
		requireReplayLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireReplayLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"replayed","replayed_count":0}`)
		}))
		defer core.Close()
		seed := replaySeed(t, db, "off", 0)
		env := replayLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[replayFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := replayPost(b.handler, replayPath, replayRequest("off-key", map[string]any{"work_item_ids": []string{seed.redFailed}}))
		if a.code != http.StatusOK || a.raw != `{"status":"replayed","replayed_count":0}` || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", a.code, a.raw, coreHits.Load())
		}
		if got := replayStatus(t, db, seed.redFailed); got != "failed" || replayLedger(t, db, "off-key") != "" {
			t.Fatalf("OFF touched the database: status %q, ledger %q", got, replayLedger(t, db, "off-key"))
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireReplayLaneContention(t, db, writer, audit)
	})
}

// requireReplayLaneServes boots the lane with both pools in mode and drives
// every answer of the route through the real handler chain.
func requireReplayLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, replayLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"replay"`) {
		t.Fatalf("lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 2 {
		t.Fatalf("probe passed %d times, want writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationReplay)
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

	s := replaySeed(t, db, prefix, 0)
	before := db.auditReasons(t)
	h := b.handler
	post := func(path string, body any) replayAnswer { return replayPost(h, path, body) }
	idKey := prefix + "-id"
	idBody := replayRequest(idKey, map[string]any{"work_item_ids": []string{s.redFailed}})

	if a := post(replayPath, idBody); a.code != http.StatusOK || a.count() != 1 || a.duplicate() {
		t.Fatalf("fresh replay = %d %s, want 200 replayed_count 1 duplicate false", a.code, a.raw)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = $1 AND status = 'pending' AND last_requeue_reason = 'admin_replay'`, s.redFailed); got != 1 {
		t.Fatalf("replayed row is not pending with last_requeue_reason admin_replay")
	}
	if got := replayEvents(t, db, s.redFailed); got != 1 {
		t.Fatalf("replay events = %d, want 1", got)
	}
	if got := replayLedger(t, db, idKey); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}
	for _, path := range []string{replayPath, replayV1Path} {
		if a := post(path, idBody); a.code != http.StatusOK || !a.duplicate() || a.count() != 1 {
			t.Fatalf("%s same key = %d %s, want 200 duplicate true replayed_count 1", path, a.code, a.raw)
		}
	}
	if got := replayEvents(t, db, s.redFailed); got != 1 {
		t.Fatalf("replay events after duplicates = %d, want 1", got)
	}
	reused := replayRequest(idKey, map[string]any{"work_item_ids": []string{s.redFailed}, "stage": "reducer"})
	if a := post(replayPath, reused); a.code != http.StatusConflict {
		t.Fatalf("key reused with other selectors = %d %s, want 409", a.code, a.raw)
	}

	refusals := []struct {
		name, key string
		selectors map[string]any
	}{
		{"superseded explicit id", prefix + "-stale", map[string]any{"work_item_ids": []string{s.projStale}}},
		{"unsafe explicit id", prefix + "-unsafe", map[string]any{"work_item_ids": []string{s.unsafe}}},
		{"unsafe class selector", prefix + "-class", map[string]any{"failure_class": replayUnsafeClass}},
	}
	for _, r := range refusals {
		if a := post(replayPath, replayRequest(r.key, r.selectors)); a.code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d %s, want 422", r.name, a.code, a.raw)
		}
		if got := replayLedger(t, db, r.key); got != "" {
			t.Fatalf("%s consumed its key: ledger %q", r.name, got)
		}
	}
	for name, body := range map[string]any{
		"missing reason":          map[string]any{"scope_id": s.scope, "idempotency_key": prefix + "-noreason"},
		"missing idempotency key": map[string]any{"scope_id": s.scope, "reason": "live proof"},
		"no selector":             map[string]any{"reason": "live proof", "idempotency_key": prefix + "-nosel"},
		"bad json":                `{not json`,
	} {
		if a := post(replayPath, body); a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, a.code, a.raw)
		}
	}
	if code, _ := retirePost(h, replayPath, "wrong", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := post(replayPath+"/", idBody); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	// Scope selector: only the dead-lettered projector row on the active
	// generation replays. The unsafe row is excluded, the claimed row is
	// not terminal, the replayed row is already pending, and the
	// superseded-generation row is fenced.
	if a := post(replayPath, replayRequest(prefix+"-scope", map[string]any{"scope_id": s.scope})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("scope replay = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}
	if got := replayStatus(t, db, s.projDead); got != "pending" {
		t.Fatalf("scope replay left the projector row %q, want pending", got)
	}
	if got := replayStatus(t, db, s.claimed); got != "claimed" {
		t.Fatalf("scope replay changed the claimed row to %q", got)
	}
	if got := replayEvents(t, db, s.projStale); got != 0 {
		t.Fatalf("the superseded-generation row got %d replay events, want 0", got)
	}
	if a := post(replayPath, replayRequest(prefix+"-forced", map[string]any{"work_item_ids": []string{s.unsafe}, "force": true})); a.code != http.StatusOK || a.count() != 1 {
		t.Fatalf("forced unsafe replay = %d %s, want 200 replayed_count 1", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"replay_accepted":                        3,
		"replay_idempotent_replay":               2,
		"replay_idempotency_key_reused":          1,
		"replay_refused_superseded_generation":   1,
		"replay_refused_unsafe_work_items":       1,
		"replay_refused_unsafe_class":            1,
		"replay_refused_missing_reason":          1,
		"replay_refused_missing_idempotency_key": 1,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: the no-selector and bad-JSON 400s, the 401, and the 404 stay silent", got, wantAudit)
	}
	if got := replayText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'replay_%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}

	for _, m := range []struct {
		name   string
		labels []string
		want   float64
	}{
		{"eshu_dp_reducer_requeue_total", []string{`reason="admin_replay"`}, 2},
		{"eshu_dp_superseded_generation_fence_total", []string{`failure_class="projector_replay_generation_superseded"`}, 1},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="replay"`, `result="ok"`}, 5},
		{"eshu_api_admin_mutation_lane_total", []string{`operation="replay"`, `result="rejected"`}, 9},
		{"eshu_api_db_pool_max_open_connections", []string{`pool="admin_mutation_replay"`}, 2},
	} {
		if got := replayMetric(t, h, m.name, m.labels...); got != m.want {
			t.Errorf("%s%v = %v, want %v", m.name, m.labels, got, m.want)
		}
	}
}
