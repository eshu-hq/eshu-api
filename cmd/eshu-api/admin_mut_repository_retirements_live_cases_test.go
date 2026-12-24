// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// requireRRLaneServes proves the L1 sufficiency leg: one scratch repo
// over writer and audit roles built from Grant.Statement only, in one
// plan_cache_mode, hands off 202 retiring with the fenced tombstone,
// seeded rows intact, the audit pair, no ledger row, and the lane and
// core metrics.
func requireRRLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, p string) {
	t.Helper()
	b, _ := bootRetireLane(t, rrLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	s := rrSeedRepo(t, db, "s1-"+p)
	before := db.auditReasons(t)
	a := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if a.code != http.StatusAccepted {
		t.Fatalf("serves/%s = %d %s, want 202", mode, a.code, a.raw)
	}
	entry := rrEntry(t, a)
	if entry["outcome"] != "retiring" || a.duplicate() {
		t.Fatalf("entry = %v duplicate=%v, want retiring non-duplicate", entry, a.duplicate())
	}
	if entry["repository_id"] != s.repo || entry["scope_id"] != s.scope {
		t.Fatalf("entry ids = %v, want %s %s", entry, s.repo, s.scope)
	}
	rrRequireFencedRetiring(t, db, s)
	delta := replayAuditDelta(before, db.auditReasons(t))
	if !replayAuditEqual(delta, map[string]int{"repository_retire_accepted": 1, "repository_retire_retiring": 1}) {
		t.Fatalf("audit delta = %v, want one accepted and one retiring", delta)
	}
	if got := rrText(t, db, `SELECT count(*) FROM governance_audit_events WHERE actor_class <> 'shared_token' AND reason_code LIKE 'repository_retire_%'`); got != "0" {
		t.Fatalf("non-shared-token audit rows = %s, want 0", got)
	}
	if n := db.count(t, `SELECT count(*) FROM admin_replay_requests WHERE idempotency_key = $1`, s.key); n != 0 {
		t.Fatalf("ledger rows for the key = %d, want 0: the tombstone is the idempotency record", n)
	}
	if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="repository_retirements"`, `result="ok"`); got < 1 {
		t.Fatalf("lane ok counter = %v, want >= 1", got)
	}
	if got := replayMetric(t, b.handler, "eshu_api_db_pool_max_open_connections", `pool="pg_admin_write"`); got != 4 {
		t.Fatalf("pool gauge = %v, want the default ceiling 4", got)
	}
	if got := replayMetric(t, b.handler, "eshu_dp_repository_retirements_total", `outcome="accepted"`); got != 1 {
		t.Fatalf("core accepted funnel = %v, want 1", got)
	}
	if got := replayMetric(t, b.handler, "eshu_dp_repository_retirements_total", `outcome="retiring"`); got != 1 {
		t.Fatalf("core retiring funnel = %v, want 1", got)
	}
	t.Logf("serves/%s: retiring %s (fenced handoff)", mode, s.repo)
}

// requireRRLaneDuplicateMatrix proves the L2 leg: the key and reason
// stay mandatory, selector resolution is all-or-nothing before any
// write, a same-key re-POST against an open fenced tombstone returns
// 202 retiring duplicate and opens nothing, a different key returns
// 409 Conflict refused and opens nothing, the wrong shared key is the
// host 401, the slash twin is the library 404, and a header key never
// substitutes for the body key.
func requireRRLaneDuplicateMatrix(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	b, _ := bootRetireLane(t, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	s := rrSeedRepo(t, db, "m1")
	first := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if first.code != http.StatusAccepted {
		t.Fatalf("setup retire = %d %s, want 202", first.code, first.raw)
	}
	firstID := rrEntry(t, first)["retirement_id"]
	for _, tc := range []struct {
		name, body string
	}{
		{"keyless", `{"repositories":["` + s.scope + `"],"reason":"live proof"}`},
		{"missing reason", `{"repositories":["` + s.scope + `"],"idempotency_key":"m1-k2"}`},
		{"empty selectors", `{"repositories":[],"reason":"live proof","idempotency_key":"m1-k3"}`},
		{"too many selectors", `{"repositories":[` + strings.Repeat(`"x",`, 25) + `"y"],"reason":"live proof","idempotency_key":"m1-k4"}`},
		{"unknown selector", `{"repositories":["ghost"],"reason":"live proof","idempotency_key":"m1-k5"}`},
		{"malformed", `{not json`},
	} {
		a := rrPost(b.handler, tc.body)
		if a.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want core's 400", tc.name, a.code, a.raw)
		}
	}
	mixed := rrSeedRepo(t, db, "m2")
	a := rrPost(b.handler, rrRequest([]string{mixed.scope, "ghost"}, "m2-key"))
	if a.code != http.StatusBadRequest || !strings.Contains(a.raw, "no repository matched") {
		t.Fatalf("mixed valid+invalid = %d %s, want 400 naming the unmatched selector", a.code, a.raw)
	}
	if n := rrTombstones(t, db, mixed.repo); n != 0 {
		t.Fatalf("all-or-nothing violated: %d tombstones for %s", n, mixed.repo)
	}
	dup := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if dup.code != http.StatusAccepted {
		t.Fatalf("same key while open/fenced = %d %s, want 202 retiring duplicate", dup.code, dup.raw)
	}
	if dupEntry := rrEntry(t, dup); dupEntry["outcome"] != "retiring" || !dup.duplicate() || dupEntry["retirement_id"] != firstID {
		t.Fatalf("same-key re-POST entry = %v duplicate=%v, want retiring duplicate id=%v", dupEntry, dup.duplicate(), firstID)
	}
	rrRequireFencedRetiring(t, db, s)
	clash := rrPost(b.handler, rrRequest([]string{s.scope}, "m1-other-key"))
	if clash.code != http.StatusConflict {
		t.Fatalf("different key while open/fenced = %d %s, want 409 Conflict", clash.code, clash.raw)
	}
	if gotDetail, _ := clash.body["detail"].(string); gotDetail != rrDetailConflict {
		t.Fatalf("different key detail = %q, want %q", gotDetail, rrDetailConflict)
	}
	if entry := rrEntry(t, clash); entry["outcome"] != "refused" {
		t.Fatalf("different key entry = %v, want refused", entry)
	}
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("different key opened a row: %d tombstones", n)
	}
	req := `{"repositories":["` + s.scope + `"],"reason":"live proof"}`
	if recCode := rrPostWithHeaderKey(b.handler, req); recCode != http.StatusBadRequest {
		t.Fatalf("header key without body key = %d, want 400: the header is not the key", recCode)
	}
	if code, _ := retirePost(b.handler, repositoryRetirementsPath, "wrong", repositoryRetirementsBody); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	slashReq := httptest.NewRequest(http.MethodPost, repositoryRetirementsPath+"/", strings.NewReader(repositoryRetirementsBody))
	slashReq.Header.Set("Authorization", "Bearer key")
	slashReq.Header.Set("Content-Type", "application/json")
	slashRec := httptest.NewRecorder()
	b.handler.ServeHTTP(slashRec, slashReq)
	if slashRec.Code != http.StatusNotFound {
		t.Fatalf("slash twin ON = %d, want the library 404", slashRec.Code)
	}
	t.Logf("duplicate matrix: keyless/missing/empty/26/unknown/malformed/mixed/same-key-202/other-key-409/header/wrong-key/slash-twin pinned")
}

// rrPostWithHeaderKey sends body with an Idempotency-Key header but no
// body key, and returns the status: the header must not satisfy the
// mandatory body key.
func rrPostWithHeaderKey(h http.Handler, body string) int {
	req := httptest.NewRequest(http.MethodPost, repositoryRetirementsPath, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Add("Idempotency-Key", "hdr-only")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}
