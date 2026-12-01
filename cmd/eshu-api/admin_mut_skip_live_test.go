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

// TestAdminMutationSkipLive is the #334 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's skip manifest
// and a separate audit role holding only GovernanceAuditAppendGrants (each
// plus the probe rows), pools in all three plan_cache_mode values, every
// status the route answers, the ledger, events, audit rows and metrics
// each answer leaves, the denials outside both manifests, every fail-closed
// boot, a grant revoked after boot, OFF rollback, and two replicas
// skipping concurrently. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the live-postgres CI job runs it and fails on a skip.
func TestAdminMutationSkipLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the skip lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationSkip)
	if !ok {
		t.Fatal("coreserve lists no skip manifest")
	}
	t.Logf("skip manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "skip_w", slices.Concat(manifest.Grants, probeRows))
	audit := db.createLoginRole(t, "skip_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireSkipLaneServes(t, db, writer, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		if got := db.sqlStateAs(t, writer, `SELECT scope_id FROM ingestion_scopes LIMIT 1`); got != "" {
			t.Fatalf("positive control: writer reading a granted column = SQLSTATE %q", got)
		}
		for _, stmt := range []string{
			`SELECT payload FROM fact_work_items`,
			`SELECT admission_wait_attempts FROM fact_work_items`,
			`SELECT * FROM fact_work_items`,
			`UPDATE fact_work_items SET domain = 'x'`,
			`DELETE FROM fact_work_items`,
			`SELECT payload FROM ingestion_scopes`,
			`UPDATE scope_generations SET status = 'active'`,
			`SELECT status FROM scope_generations`,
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
	})

	t.Run("fail closed", func(t *testing.T) {
		requireSkipLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireSkipLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"skipped","skipped_count":0}`)
		}))
		defer core.Close()
		seed := skipSeed(t, db, "off", 0)
		env := skipLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[skipFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		if a := skipPost(b.handler, skipPath, skipRequest(seed.scope)); a.code != http.StatusOK || a.raw != `{"status":"skipped","skipped_count":0}` || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", a.code, a.raw, coreHits.Load())
		}
		if got := skipStatus(t, db, seed.failedRed); got != "failed" || skipLedgerCount(t, db, "off-key") != 0 {
			t.Fatalf("OFF touched the database: status %q", got)
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireSkipLaneContention(t, db, writer, audit)
	})
}

// requireSkipLaneServes boots the lane with both pools in mode and drives
// every answer of the route through the real handler chain.
func requireSkipLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, skipLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"skip"`) {
		t.Fatalf("lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 2 {
		t.Fatalf("probe passed %d times, want writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationSkip)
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

	s := skipSeed(t, db, prefix, 0)
	before := db.auditReasons(t)
	h := b.handler
	post := func(path string, body any) skipAnswer { return skipPost(h, path, body) }

	// Keyless skip by scope id: five rows dead-lettered, no key fields,
	// and the shared ledger stays silent (the silent-ledger ban: keyless
	// writes no ledger row, so the count is unchanged).
	ledgerBefore := db.count(t, `SELECT count(*) FROM admin_replay_requests`)
	if a := post(skipPath, skipRequest(s.scope)); a.code != http.StatusOK || a.count() != len(s.skipEligible()) {
		t.Fatalf("keyless skip = %d %s, want 200 count %d", a.code, a.raw, len(s.skipEligible()))
	} else if _, keyed := a.body["idempotency_key"]; keyed {
		t.Fatalf("keyless skip answers key fields: %s", a.raw)
	}
	if n := db.count(t, `SELECT count(*) FROM admin_replay_requests`); n != ledgerBefore {
		t.Fatalf("keyless skip moved the ledger from %d to %d rows, want no keyless row", ledgerBefore, n)
	}
	// Keyless is state-convergent: a re-run touches only rows still
	// pending, retrying or failed, so the second run skips nothing.
	if a := post(skipPath, skipRequest(s.scope)); a.code != http.StatusOK || a.count() != 0 {
		t.Fatalf("keyless re-run = %d %s, want 200 count 0", a.code, a.raw)
	}
	for _, id := range s.skipEligible() {
		if got := skipStatus(t, db, id); got != "dead_letter" {
			t.Fatalf("skipped row %s = %q, want dead_letter", id, got)
		}
	}
	for _, id := range s.skipUntouched() {
		want := map[string]string{s.claimed: "claimed", s.succeeded: "succeeded", s.deadLettered: "dead_letter"}[id]
		if got := skipStatus(t, db, id); got != want {
			t.Fatalf("untouched row %s = %q, want %q", id, got, want)
		}
	}
	// The selector also resolves by source key.
	if a := post(skipPath, skipRequest(s.sourceKey)); a.code != http.StatusOK || a.count() != 0 {
		t.Fatalf("skip by source key = %d %s, want 200 count 0 (already dead-lettered)", a.code, a.raw)
	}

	// Keyed path on a fresh scope: one execution, then replays.
	k := skipSeed(t, db, prefix+"k", 0)
	key := prefix + "-id"
	if a := skipPostKeyed(h, skipPath, skipRequest(k.scope), key); a.code != http.StatusOK || a.count() != len(k.skipEligible()) || a.duplicate() || a.body["idempotency_key"] != key {
		t.Fatalf("fresh keyed skip = %d %s, want 200 count %d duplicate false echoing the key", a.code, a.raw, len(k.skipEligible()))
	}
	if got := skipLedger(t, db, key); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}
	for _, path := range []string{skipPath, skipV1Path} {
		if a := skipPostKeyed(h, path, skipRequest(k.scope), key); a.code != http.StatusOK || !a.duplicate() || a.count() != len(k.skipEligible()) || a.body["idempotency_key"] != key {
			t.Fatalf("%s same key = %d %s, want 200 duplicate count %d", path, a.code, a.raw, len(k.skipEligible()))
		}
	}
	other := skipRequest(k.scope)
	other["operator_note"] = "another note"
	if a := skipPostKeyed(h, skipPath, other, key); a.code != http.StatusConflict {
		t.Fatalf("key reused with another request = %d %s, want 409", a.code, a.raw)
	}
	for _, keys := range [][]string{{"two words"}, {""}, {"k1", "k1"}} {
		if a := skipPostKeyed(h, skipPath, skipRequest(k.scope), keys...); a.code != http.StatusBadRequest {
			t.Fatalf("invalid header %q = %d %s, want 400", keys, a.code, a.raw)
		}
	}
	if code, _ := retirePost(h, skipPath, "wrong", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	if a := post(skipPath+"/", skipRequest(k.scope)); a.code != http.StatusNotFound {
		t.Fatalf("slash twin = %d %s, want the library mux 404", a.code, a.raw)
	}

	// Unknown and generation-less selectors skip nothing in both lanes;
	// the keyed ones still claim and complete their key. An ambiguous
	// selector is refused before the claim, so its key stays unconsumed.
	u := prefix + "-u"
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, now(), now(), 'active', '{}'::jsonb)`, u+"-nogen", u+"-nogen-source")
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, now(), now(), 'active', '{}'::jsonb)`, u+"-a1", u+"-amb-source")
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'git', $2, 'git', $2, now(), now(), 'active', '{}'::jsonb)`, u+"-a2", u+"-a1")
	ledgerUnknownBefore := db.count(t, `SELECT count(*) FROM admin_replay_requests`)
	for _, tc := range []struct{ what, selector, key string }{
		{"unknown keyless", u + "-nope", ""},
		{"unknown keyed", u + "-nope", u + "-nope-key"},
		{"generation-less keyed", u + "-nogen", u + "-nogen-key"},
	} {
		var a skipAnswer
		if tc.key == "" {
			a = post(skipPath, skipRequest(tc.selector))
		} else {
			a = skipPostKeyed(h, skipPath, skipRequest(tc.selector), tc.key)
		}
		if a.code != http.StatusOK || a.count() != 0 {
			t.Fatalf("%s = %d %s, want 200 count 0", tc.what, a.code, a.raw)
		}
		if tc.key == "" {
			if n := db.count(t, `SELECT count(*) FROM admin_replay_requests`); n != ledgerUnknownBefore {
				t.Fatalf("%s moved the ledger from %d to %d rows, want no keyless row", tc.what, ledgerUnknownBefore, n)
			}
		} else if got := skipLedger(t, db, tc.key); got != "completed" {
			t.Fatalf("%s ledger = %q, want completed", tc.what, got)
		}
	}
	if a := skipPostKeyed(h, skipPath, skipRequest(u+"-a1"), u+"-amb-key"); a.code != http.StatusConflict {
		t.Fatalf("ambiguous keyed = %d %s, want 409", a.code, a.raw)
	}
	if n := skipLedgerCount(t, db, u+"-amb-key"); n != 0 {
		t.Fatalf("ambiguous selector consumed its key: %d ledger rows", n)
	}
	if a := post(skipPath, skipRequest(u+"-a1")); a.code != http.StatusConflict {
		t.Fatalf("ambiguous keyless = %d %s, want 409", a.code, a.raw)
	}

	wantAudit := map[string]int{
		"skip_accepted":                        7,
		"skip_idempotent_replay":               2,
		"skip_idempotency_key_reused":          1,
		"skip_refused_invalid_idempotency_key": 3,
		"skip_refused_ambiguous_scope":         2,
	}
	if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, wantAudit) {
		t.Errorf("audit delta = %v, want %v: the 401 and 404 stay silent", got, wantAudit)
	}
	if got := skipText(t, db, `SELECT string_agg(DISTINCT actor_class, ',') FROM governance_audit_events WHERE reason_code LIKE 'skip_%'`); got != "shared_token" {
		t.Errorf("audit actor classes = %q, want shared_token (the forwarded calls' actor)", got)
	}
	if got := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="skip"`, `result="ok"`); got != 9 {
		t.Errorf("lane ok counter = %v, want the 9 accepted skips", got)
	}
	if got := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="skip"`, `result="rejected"`); got != 7 {
		t.Errorf("lane rejected counter = %v, want the 3 invalid-key 400s, the reused-key 409, the 2 ambiguous 409s and the slash-twin 404", got)
	}
	if got := replayMetric(t, h, "eshu_api_db_pool_max_open_connections", `pool="admin_mutation_skip"`); got != 2 {
		t.Errorf("skip pool max_open = %v, want 2", got)
	}
}
