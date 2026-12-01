// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// requireReindexLaneRepoParity drives the Tier-1 repository-scope proof
// through the real satellite build(): every catalog matcher form
// resolves its own git default-branch scope, refusals record nothing and
// leave the key unconsumed, mixed lists fail all-or-nothing, duplicates
// and order do not change the recorded rows, and a reference
// MountAdminReindex mux on a cloned seed answers the same bodies.
func requireReindexLaneRepoParity(t *testing.T, db *retireLiveDB, writer, replayWriter, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := reindexLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"), db.roleDSN(replayWriter, "auto"))
	b, _ := bootRetireLane(t, core.URL, env)
	h := b.handler
	key := func(n string) string { return "rp-" + n }

	t.Run("each matcher form resolves its scope", func(t *testing.T) {
		s := reindexSeed(t, db, "pa")
		before := db.auditReasons(t)
		for i, selector := range reindexSelectors("pa", s) {
			k := key(fmt.Sprintf("form-%d", i))
			a := reindexPostKey(h, reindexPath, "key", k, reindexRepoBody([]string{selector}))
			if a.code != http.StatusAccepted {
				t.Fatalf("selector %q = %d %s, want 202", selector, a.code, a.raw)
			}
			// The repository id is the payload repo_id whatever the
			// selector form; the scope id is the seeded git scope.
			want := reindexGitScopes(s)[i] + "@" + fmt.Sprintf("pa-rid-%c", 'a'+i)
			if got := reindexEntries(a); len(got) != 1 || got[0] != want {
				t.Fatalf("selector %q entries = %v, want [%s]", selector, got, want)
			}
		}
		if marks := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(marks) != 7 {
			t.Fatalf("watermarks = %v, want one row per git scope", marks)
		}
		if got := replayAuditDelta(before, db.auditReasons(t)); got["repository_reindex_accepted"] != 7 {
			t.Fatalf("audit delta = %v, want 7 repository_reindex_accepted", got)
		}
	})

	t.Run("refusals record nothing", func(t *testing.T) {
		s2 := reindexSeed(t, db, "pr2")
		before := db.auditReasons(t)
		marks := reindexRepoWatermarks(t, db, reindexGitScopes(s2))
		sortedAmb := []string{"pr2-rid-amb-a", "pr2-rid-amb-b"}
		slices.Sort(sortedAmb)
		for i, tc := range []struct {
			name, selector, want string
		}{
			{"non-git repository scope", s2.plainName, "not a git default-branch repository"},
			{"non-repository kind", s2.otherName, "no repository matched"},
			{"ambiguous selector", s2.ambName, "matched multiple repositories: " + strings.Join(sortedAmb, ", ")},
			{"unknown selector", "pr2-nope", "no repository matched"},
		} {
			k := key(fmt.Sprintf("refuse-%d", i))
			a := reindexPostKey(h, reindexPath, "key", k, reindexRepoBody([]string{tc.selector}))
			if a.code != http.StatusBadRequest || !strings.Contains(a.raw, tc.want) {
				t.Fatalf("%s = %d %s, want 400 with %q", tc.name, a.code, a.raw, tc.want)
			}
			if !strings.Contains(a.raw, "no reindex recorded") {
				t.Fatalf("%s = %s, want the all-or-nothing prefix", tc.name, a.raw)
			}
			if got := replayLedger(t, db, k); got != "" {
				t.Fatalf("%s consumed its key: ledger %q", tc.name, got)
			}
		}
		if got := reindexRepoWatermarks(t, db, reindexGitScopes(s2)); fmt.Sprint(got) != fmt.Sprint(marks) {
			t.Fatalf("refused requests changed watermarks from %v to %v", marks, got)
		}
		if got := replayAuditDelta(before, db.auditReasons(t)); got["repository_reindex_refused_unresolved_selectors"] != 4 {
			t.Fatalf("audit delta = %v, want 4 refused_unresolved_selectors", got)
		}
	})

	t.Run("mixed list fails all or nothing", func(t *testing.T) {
		s := reindexSeed(t, db, "pm")
		before := db.auditReasons(t)
		k := key("mixed")
		a := reindexPostKey(h, reindexPath, "key", k, reindexRepoBody([]string{"pm-rid-a", "pm-nope", s.ambName}))
		if a.code != http.StatusBadRequest {
			t.Fatalf("mixed list = %d %s, want 400", a.code, a.raw)
		}
		for _, want := range []string{
			`pm-nope\": no repository matched`,
			`matched multiple repositories: pm-rid-amb-a, pm-rid-amb-b`,
		} {
			if !strings.Contains(a.raw, want) {
				t.Fatalf("mixed list = %s, want it to name %s", a.raw, want)
			}
		}
		if got := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(got) != 0 {
			t.Fatalf("mixed list recorded the good scope: %v", got)
		}
		if got := replayLedger(t, db, k); got != "" {
			t.Fatalf("mixed list consumed its key: ledger %q", got)
		}
		if got := replayAuditDelta(before, db.auditReasons(t)); len(got) != 1 || got["repository_reindex_refused_unresolved_selectors"] != 1 {
			t.Fatalf("audit delta = %v, want exactly one refused_unresolved_selectors", got)
		}
	})

	t.Run("dedup and order do not matter", func(t *testing.T) {
		s := reindexSeed(t, db, "pd")
		byID := "pd-rid-a"
		byName := "pd-name-a"
		a := reindexPostKey(h, reindexPath, "key", key("dedup"), reindexRepoBody([]string{byName, " " + byID + " ", byID, s.byScopeID, "pd-rid-b"}))
		if a.code != http.StatusAccepted {
			t.Fatalf("dedup list = %d %s, want 202", a.code, a.raw)
		}
		want := []string{s.byRepoID + "@pd-rid-a", s.byScopeID + "@pd-rid-b"}
		if got := reindexEntries(a); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("dedup entries = %v, want scope-id sorted %v", got, want)
		}
		b := reindexPostKey(h, reindexPath, "key", key("dedup-rev"), reindexRepoBody([]string{"pd-rid-b", s.byScopeID, byID}))
		if b.code != http.StatusAccepted || fmt.Sprint(reindexEntries(b)) != fmt.Sprint(want) {
			t.Fatalf("reversed list = %d %s, want the same 202 entries %v", b.code, b.raw, want)
		}
		if got := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(got) != 2 {
			t.Fatalf("watermarks = %v, want exactly the two scopes", got)
		}
	})

	t.Run("one and one hundred selectors pass", func(t *testing.T) {
		s := reindexSeed(t, db, "pq")
		all := reindexSelectors("pq", s)
		if a := reindexPostKey(h, reindexPath, "key", key("one"), reindexRepoBody(all[:1])); a.code != http.StatusAccepted {
			t.Fatalf("one selector = %d %s, want 202", a.code, a.raw)
		}
		many := make([]string, 0, 100)
		many = append(many, all...)
		for len(many) < 100 {
			many = append(many, all[len(many)%len(all)])
		}
		if a := reindexPostKey(h, reindexPath, "key", key("hundred"), reindexRepoBody(many)); a.code != http.StatusAccepted {
			t.Fatalf("one hundred selectors = %d %s, want 202", a.code, a.raw)
		}
		if got := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(got) != 7 {
			t.Fatalf("watermarks = %v, want all seven scopes", got)
		}
	})

	t.Run("matches the reference mount", func(t *testing.T) {
		s := reindexSeed(t, db, "px")
		all := reindexSelectors("px", s)
		bodies := []any{reindexFleetBody(), reindexRepoBody(all[:3]), reindexRepoBody(all)}
		ref := referenceReindexMux(t, db, writer, audit)
		for i, body := range bodies {
			k := key(fmt.Sprintf("diff-%d", i))
			payload, _ := json.Marshal(body)
			got := reindexPostKey(h, reindexPath, "key", k+"-lane", body)
			want := reindexPostKey(ref, reindexPath, "key", k+"-ref", body)
			if got.code != want.code {
				t.Fatalf("body %d: lane = %d %s, reference = %d %s", i, got.code, got.raw, want.code, want.raw)
			}
			gotBody, wantBody := map[string]any{}, map[string]any{}
			_ = json.Unmarshal([]byte(got.raw), &gotBody)
			_ = json.Unmarshal([]byte(want.raw), &wantBody)
			delete(gotBody, "requested_at")
			delete(wantBody, "requested_at")
			if repos, ok := gotBody["repositories"].([]any); ok {
				for _, raw := range repos {
					delete(raw.(map[string]any), "requested_at")
				}
			}
			if repos, ok := wantBody["repositories"].([]any); ok {
				for _, raw := range repos {
					delete(raw.(map[string]any), "requested_at")
				}
			}
			delete(gotBody, "idempotency_key")
			delete(wantBody, "idempotency_key")
			delete(gotBody, "duplicate")
			delete(wantBody, "duplicate")
			_ = payload
			if fmt.Sprint(gotBody) != fmt.Sprint(wantBody) {
				t.Fatalf("body %d: lane = %v, reference = %v", i, gotBody, wantBody)
			}
		}
	})

	t.Run("keyed repository scope contract", func(t *testing.T) {
		s := reindexSeed(t, db, "pk")
		before := db.auditReasons(t)
		fresh := reindexPostKey(h, reindexPath, "key", key("krepo"), reindexRepoBody([]string{"pk-rid-a"}))
		if fresh.code != http.StatusAccepted || fresh.body["duplicate"] != false {
			t.Fatalf("fresh keyed = %d %s, want the 202", fresh.code, fresh.raw)
		}
		dup := reindexPostKey(h, reindexPath, "key", key("krepo"), reindexRepoBody([]string{"pk-rid-a"}))
		if dup.code != http.StatusAccepted || dup.body["duplicate"] != true ||
			fmt.Sprint(reindexEntries(dup)) != fmt.Sprint(reindexEntries(fresh)) {
			t.Fatalf("same key = %d %s, want the duplicate with the recorded entries", dup.code, dup.raw)
		}
		if a := reindexPostKey(h, reindexPath, "key", key("krepo"), reindexRepoBody([]string{"pk-rid-b"})); a.code != http.StatusConflict ||
			!strings.Contains(a.raw, "Idempotency-Key was already used with a different request") {
			t.Fatalf("reused key = %d %s, want the fingerprint 409", a.code, a.raw)
		}
		req := httptest.NewRequest(http.MethodPost, reindexPath, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer key")
		req.Header.Set("Idempotency-Key", "not ascii \xff")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Idempotency-Key must be a single value") {
			t.Fatalf("invalid header = %d %q, want the key 400", rec.Code, rec.Body.String())
		}
		unresolved := reindexPostKey(h, reindexPath, "key", key("late"), reindexRepoBody([]string{"pk-rid-a", "pk-nope"}))
		if unresolved.code != http.StatusBadRequest || replayLedger(t, db, key("late")) != "" {
			t.Fatalf("unresolved = %d %s, want the 400 with the key unconsumed", unresolved.code, unresolved.raw)
		}
		if a := reindexPostKey(h, reindexPath, "key", key("late"), reindexRepoBody([]string{"pk-rid-a"})); a.code != http.StatusAccepted {
			t.Fatalf("same key after the refusal = %d %s, want 202", a.code, a.raw)
		}
		if got := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(got, map[string]int{
			"repository_reindex_accepted": 2, "reindex_idempotent_replay": 1,
			"reindex_idempotency_key_reused": 1, "reindex_refused_invalid_idempotency_key": 1,
			"repository_reindex_refused_unresolved_selectors": 1,
		}) {
			t.Fatalf("audit delta = %v, want the keyed contract counts", got)
		}
		if marks := reindexRepoWatermarks(t, db, []string{s.byRepoID}); len(marks) != 1 {
			t.Fatalf("watermarks = %v, want the one recorded scope", marks)
		}
	})
}

// referenceReindexMux mounts core's MountAdminReindex directly over fresh
// pools for the writer and audit roles, behind the shared auth context,
// for the differential check.
func referenceReindexMux(t *testing.T, db *retireLiveDB, writer, audit liveRole) http.Handler {
	t.Helper()
	wdb, err := sql.Open("pgx", db.roleDSN(writer, "auto"))
	if err != nil {
		t.Fatalf("open reference writer pool: %v", err)
	}
	t.Cleanup(func() { _ = wdb.Close() })
	adb, err := sql.Open("pgx", db.roleDSN(audit, "auto"))
	if err != nil {
		t.Fatalf("open reference audit pool: %v", err)
	}
	t.Cleanup(func() { _ = adb.Close() })
	mux := http.NewServeMux()
	appender := coreserve.NewGovernanceAuditAppender(coreserve.NewGovernanceAuditStore(adb, nil, nil))
	if err := coreserve.MountAdminReindex(mux, coreserve.AdminMutationDeps{DB: wdb, Audit: appender}); err != nil {
		t.Fatalf("reference mount: %v", err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(coreserve.ContextWithSharedAuthContext(r.Context())))
	})
}

// requireReindexLaneRevokedAfterBoot revokes one manifest unit after a
// passing boot probe, which the probe cannot see. Each request answers
// core's 500 with no role name or password in the body, no audit row is
// written, and the lane counter and the store error log carry the
// failure.
func requireReindexLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, detail string
		wantLedger           string
		wantRetry            int
	}{
		// The catalog payload read before the claim is refused: the
		// repository request fails before any watermark, the key stays
		// unconsumed, and the fleet path still serves.
		{
			"catalog payload", `REVOKE SELECT (payload) ON ingestion_scopes FROM %s`,
			"repository reindex selector lookup failed", "", http.StatusInternalServerError,
		},
		// The fleet watermark upsert is refused after the claim.
		{
			"fleet update", `REVOKE UPDATE (reindex_request_requested_at) ON runtime_ingester_control FROM %s`,
			"reindex request failed", "in_progress", http.StatusConflict,
		},
		// The repository watermark upsert is refused after the claim.
		{
			"repository update", `REVOKE UPDATE (requested_at) ON repository_reindex_requests FROM %s`,
			"repository reindex request failed", "in_progress", http.StatusConflict,
		},
		// The reindex committed; only the ledger finalize is refused.
		{
			"ledger finalize", `REVOKE UPDATE (completed_at) ON admin_replay_requests FROM %s`,
			"reindex applied but recording its idempotency outcome failed", "in_progress", http.StatusConflict,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "reindex_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, reindexLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"), ""))
			s := reindexSeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"))
			before := db.auditReasons(t)
			mark := reindexFleetWatermark(t, db)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := s.byRepoID + "-key"
			var body any
			if tc.name == "fleet update" || tc.name == "ledger finalize" {
				body = reindexFleetBody()
			} else {
				body = reindexRepoBody(reindexSelectors("rv-"+strings.ReplaceAll(tc.name, " ", "-"), s)[:1])
			}
			a := reindexPostKey(b.handler, reindexPath, "key", key, body)
			if want := `{"detail":"` + tc.detail + `","error":"Internal Server Error"}`; a.code != http.StatusInternalServerError || a.raw != want {
				t.Fatalf("after revoke = %d %s, want core's 500 %s", a.code, a.raw, want)
			}
			if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
				t.Fatalf("500 body leaks the role: %s", a.raw)
			}
			switch tc.name {
			case "ledger finalize":
				// The mutation committed before the finalize failed.
				if got := reindexFleetWatermark(t, db); got.Before(mark) {
					t.Fatalf("fleet watermark went back from %v to %v", mark, got)
				}
			default:
				if got := reindexFleetWatermark(t, db); !got.Equal(mark) {
					t.Fatalf("fleet watermark moved from %v to %v", mark, got)
				}
			}
			if got := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(got) != 0 && tc.name != "ledger finalize" {
				t.Fatalf("repository watermarks recorded after the revoke: %v", got)
			}
			if got := replayLedger(t, db, key); got != tc.wantLedger {
				t.Fatalf("ledger = %q, want %q", got, tc.wantLedger)
			}
			if a := reindexPostKey(b.handler, reindexPath, "key", key, body); a.code != tc.wantRetry {
				t.Fatalf("retry = %d %s, want %d", a.code, a.raw, tc.wantRetry)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a failed reindex appended audit rows: %v", delta)
			}
			wantFailed := 1.0
			if tc.wantRetry == http.StatusInternalServerError {
				wantFailed = 2
			}
			if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="reindex"`, `result="failed"`); got != wantFailed {
				t.Fatalf("lane failed counter = %v, want %v", got, wantFailed)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
		})
	}
}

// requireReindexLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4). Concurrent fleet posts never
// lower the watermark; reversed overlapping repository lists record with
// zero 40P01; one key posted 8 times across both replicas applies once:
// exactly one fresh 202, and every other answer is the in-progress 409
// or the completed duplicate 200.
func requireReindexLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := reindexLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"), "")
	env[reindexWriterMaxConnsEnv] = "4"
	env[retireAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)

	s := reindexSeed(t, db, "rc")
	all := reindexSelectors("rc", s)
	mark := reindexFleetWatermark(t, db)
	var (
		mu       sync.Mutex
		requests int
		failures []string
		wg       sync.WaitGroup
	)
	start := time.Now()
	for ri, h := range replicas {
		for ci := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := 0; ; n++ {
					a := reindexPostKey(h, reindexPath, "key", fmt.Sprintf("rc-fleet-%d-%d-%d", ri, ci, n), reindexFleetBody())
					mu.Lock()
					requests++
					if a.code != http.StatusAccepted {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
						mu.Unlock()
						return
					}
					mu.Unlock()
					if n >= 4 {
						return
					}
				}
			}()
		}
	}
	rev := append([]string(nil), all...)
	slices.Reverse(rev)
	for ri, h := range replicas {
		for ci := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				lists := [][][]string{{all}, {rev}, {all[:4], rev[3:]}}
				for n, list := range lists {
					a := reindexPostKey(h, reindexPath, "key", fmt.Sprintf("rc-repo-%d-%d-%d", ri, ci, n), reindexRepoBody(list[0]))
					mu.Lock()
					requests++
					if a.code != http.StatusAccepted {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
					}
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	wall := time.Since(start)
	if len(failures) > 0 {
		t.Fatalf("%d of %d concurrent reindexes failed: %v", len(failures), requests, failures)
	}
	if got := reindexFleetWatermark(t, db); got.Before(mark) {
		t.Fatalf("fleet watermark went back from %v to %v", mark, got)
	}
	if got := reindexRepoWatermarks(t, db, reindexGitScopes(s)); len(got) != 7 {
		t.Fatalf("watermarks = %v, want all seven scopes", got)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)["reindex_accepted"] - before["reindex_accepted"]; got != 40 {
		t.Fatalf("fleet accepted audit rows = %d, want one per fleet 200 (40)", got)
	}
	t.Logf("contention: %d concurrent requests over 2 replicas x 8 clients in %s, 0 failures, 0 deadlocks",
		requests, wall.Round(time.Millisecond))

	one := reindexFleetBody()
	got := make([]reindexAnswer, 8)
	var wg2 sync.WaitGroup
	for i := range got {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			got[i] = reindexPostKey(replicas[i%2], reindexPath, "key", "rk-one", one)
		}()
	}
	wg2.Wait()
	fresh, inProgress, dup := 0, 0, 0
	for _, a := range got {
		switch {
		case a.code == http.StatusAccepted && a.body["duplicate"] == false:
			fresh++
		case a.code == http.StatusAccepted && a.body["duplicate"] == true:
			dup++
		case a.code == http.StatusConflict:
			inProgress++
		default:
			t.Fatalf("same key answer = %d %s, want a fresh 202, a duplicate 202, or the in-progress 409", a.code, a.raw)
		}
	}
	if fresh != 1 {
		t.Fatalf("same key fresh answers = %d (in progress %d, duplicate %d), want exactly 1", fresh, inProgress, dup)
	}
	t.Logf("same key x8 over 2 replicas: fresh %d, in-progress 409 %d, duplicate 200 %d", fresh, inProgress, dup)
}
