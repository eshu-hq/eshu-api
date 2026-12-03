// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Dead-code cross-repo flag-gated lane matrix (satellite
// eshu-hq/eshu-api#378, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve cross-repo mount+content-reader on the scripted
// database, and the unconfigured fail-closed shapes. The scripted
// database answers the candidate-scan SELECTs over
// content_entities and the boundary-evidence SELECT over
// resolved_relationships with zero rows, so the reference handler
// answers the exact empty-buckets page core's own handler writes,
// pinned by byte parity in the lane tests (plus that empty shape),
// never an invented body. A name/slug producer or consumer
// selector answers core's selector-lookup 500, pinned by parity in
// the catalog-divergence test. Gate matrix and core answer order
// ride the shared dead-code local core the census pins; the P-READ
// span proof is TestDeadCodeCrossRepoProofRead below.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestDeadCodeCrossRepoComputeFlagParses pins the flag forms and
// that no sibling flag enables this lane.
func TestDeadCodeCrossRepoComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if DeadCodeCrossRepoComputeEnvVar != "ESHU_API_CODE_DEAD_CODE_CROSS_REPO_COMPUTE" {
		t.Fatalf("flag name = %q", DeadCodeCrossRepoComputeEnvVar)
	}
	if deadCodeCrossRepoComputePath != deadCodeCrossRepoPath {
		t.Fatalf("lane path = %q, want the frozen wave path %q", deadCodeCrossRepoComputePath, deadCodeCrossRepoPath)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := DeadCodeCrossRepoComputeEnabled(func(key string) string {
			if key == DeadCodeCrossRepoComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{DeadCodeComputeEnvVar, CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if DeadCodeCrossRepoComputeEnabled(only) {
			t.Errorf("%s must not enable the cross-repo lane", sibling)
		}
	}
	t.Setenv(DeadCodeCrossRepoComputeEnvVar, "")
	if DeadCodeCrossRepoComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestDeadCodeCrossRepoCensus is the static half of the zero-core
// claim for the cross-repo ON lane: the shared-key local handler
// reaches no core sink.
func TestDeadCodeCrossRepoCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/dead-code/cross-repo", Handler: "Server.serveDeadCodeCrossRepoLocal", Credential: "shared-key"},
	})
}

// TestDeadCodeCrossRepoOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve cross-repo
// handler in both negotiated shapes, the v1 alias, the pinned
// statement count, and no core contact. The scripted database
// holds no candidates, so the reference answer is the exact
// empty-buckets page — asserted here, not invented.
func TestDeadCodeCrossRepoOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := deadCrossRepoComputeScriptedHandler(t, nil)
	_, production, core, counter := deadCrossRepoComputeServer(t, handler, nil)
	wantStatements := deadCrossRepoComputeCanonicalStatements(t)
	for _, tc := range []struct {
		target, accept string
	}{
		{deadCodeCrossRepoPath, ""},
		{deadCodeCrossRepoPath, EnvelopeMIME},
		{"/api/v1/code/dead-code/cross-repo", ""},
	} {
		want := deadCrossRepoComputeReferenceAnswer(t, deadCrossRepoComputeCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"candidate_buckets"`) {
			t.Fatalf("reference answer = %d, want a 200 cross-repo page (body %s)", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveDeadCodeCrossRepoCompute(production, tc.target, deadCrossRepoComputeCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != int32(wantStatements) {
			t.Errorf("%s: statements = %d, want %d", tc.target, got, wantStatements)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "dead-code cross-repo ON success")

	slash := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath+"/", deadCrossRepoComputeCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestDeadCodeCrossRepoOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestDeadCodeCrossRepoOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := deadCrossRepoComputeScriptedHandler(t, nil)
	srv, production, core, counter := deadCrossRepoComputeServer(t, handler, nil)
	srv.WithDeadCodeCrossRepoCompute(false)

	parityBody := `{"repo_id":"repository:r1","language":"go"}`
	off := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, parityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithDeadCodeCrossRepoCompute(true)
	if on := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, deadCrossRepoComputeCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithDeadCodeCrossRepoCompute(false)
	back := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, parityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 {
		t.Errorf("rollback = %d %q (core hits %d), want the OFF answer again", back.Code, back.Body.String(), core.hits)
	}
}

// TestDeadCodeCrossRepoOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and a failing
// store (core's own fixed-message 500), zero core contact either
// way.
func TestDeadCodeCrossRepoOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := deadCrossRepoComputeServer(t, nil, nil)
	rec := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, deadCrossRepoComputeCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	failing, _ := deadCrossRepoComputeScriptedHandler(t, errDeadCrossRepoComputeProbe)
	_, production, core, _ = deadCrossRepoComputeServer(t, failing, nil)
	want := deadCrossRepoComputeReferenceAnswer(t, deadCrossRepoComputeCanonicalBody, "", errDeadCrossRepoComputeProbe)
	if want.Code != http.StatusInternalServerError || !strings.Contains(want.Body.String(), `"cross-repo dead-code candidate scan failed"`) {
		t.Fatalf("reference failing store = %d %q, want core's fixed-message 500", want.Code, want.Body.String())
	}
	rec = serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, deadCrossRepoComputeCanonicalBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() || rec.Header().Get("Retry-After") != "" {
		t.Errorf("failing store = %d %q, want core's fixed-message 500 %q", rec.Code, rec.Body.String(), want.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("failing store: core hits = %d, want 0", core.hits)
	}
	if strings.Contains(rec.Body.String(), "cross-repo compute probe") {
		t.Errorf("failing store body leaks the injected error: %q", rec.Body.String())
	}
}

// TestDeadCodeCrossRepoOnCoreOrder pins core's answer order on the
// cross-repo ON lane against the directly mounted handler's bytes:
// malformed JSON and the missing repo_id answer core's 400s before
// any statement runs.
func TestDeadCodeCrossRepoOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{"repo_id":`},
		{"repo required", `{"language":"go"}`},
	} {
		handler, db := deadCrossRepoComputeScriptedHandler(t, nil)
		_, production, core, counter := deadCrossRepoComputeServer(t, handler, nil)
		want := deadCrossRepoComputeReferenceAnswer(t, tc.body, "", nil)
		rec := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestDeadCodeCrossRepoOnCatalogDivergence pins the named catalog
// divergence: only the canonical producer selector resolves
// without a catalog (Neo4j is nil in the lane deps), so a
// name/slug producer or consumer selector answers core's
// selector-lookup 500 where prod answers 200. Parity still holds
// because the reference runs the same handler: production and
// reference agree byte for byte on every leg with zero core
// contact. It kills a lane "fix" that resolves name selectors
// locally (the 500 legs would go 200) and any drift in core's
// fixed failure message.
func TestDeadCodeCrossRepoOnCatalogDivergence(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		body   string
		detail string
	}{
		{"name producer", `{"repo_id":"my-repo","language":"go"}`, `"repository selector lookup failed"`},
		{"name consumer", `{"repo_id":"repository:r1","consumer_repo_ids":["other-repo"],"language":"go"}`, `"repository selector lookup failed"`},
	} {
		handler, _ := deadCrossRepoComputeScriptedHandler(t, nil)
		_, production, core, counter := deadCrossRepoComputeServer(t, handler, nil)
		want := deadCrossRepoComputeReferenceAnswer(t, tc.body, "", nil)
		if want.Code != http.StatusInternalServerError {
			t.Fatalf("%s: reference = %d %q, want core's 500", tc.name, want.Code, want.Body.String())
		}
		rec := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, tc.body, "")
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 500 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.detail) {
			t.Errorf("%s: body = %q, want core's fixed message %s", tc.name, rec.Body.String(), tc.detail)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestDeadCodeCrossRepoBudgetExpiryAnswersRetryable503 pins the
// lane's own budget message through the production wrapper: a
// library that returns without writing after the request budget
// expired gets the retryable 503 carrying the cross-repo fixed
// message, and files local_retryable_503. The expired-context
// request runs through the production mux (wave terminal, flag
// switch, lane wrapper), so the wrapper — not the test — supplies
// the handler, authorizer, and fixed messages. An already-expired
// parent context makes the budget expire deterministically.
func TestDeadCodeCrossRepoBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	_, production, core, _ := deadCrossRepoComputeServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := deadCrossRepoComputeRequest(deadCodeCrossRepoPath, deadCrossRepoComputeCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != deadCodeCrossRepoLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, deadCodeCrossRepoLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, deadCodeCrossRepoBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the cross-repo budget message with reason timeout", body)
	}
	if got := tel.snapshot().dispatches["code_dead_code"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_dead_code native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestDeadCodeCrossRepoUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestDeadCodeCrossRepoUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := deadCrossRepoComputeServer(t, nil, nil)
	rec := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, deadCrossRepoComputeCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "dead-code cross-repo compute is not configured") {
		t.Errorf("no handler body = %q, want the cross-repo unconfigured message", rec.Body.String())
	}
}

// TestDeadCodeCrossRepoDenyBranch pins the family authorizer deny
// on the cross-repo lane: the documented 403 with zero statements
// (reached through the lane wrapper's As seam, as on the scan
// lane). The cross-repo non-disclosure half: the denied answer is
// byte-identical whether the store behind the lane is clean or
// failing — the deny runs zero probes either way, so no
// ungranted-consumer evidence can reach it — and the 403 names no
// ungranted consumer repository.
func TestDeadCodeCrossRepoDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := deadCrossRepoComputeScriptedHandler(t, nil)
	srv, _, core, _ := deadCrossRepoComputeServer(t, handler, nil)
	denyBody := `{"repo_id":"repository:r1","consumer_repo_ids":["` + deadCrossRepoHiddenConsumerRepo + `"],"language":"go"}`
	denyRequest := func() *http.Request {
		req := deadCrossRepoComputeRequest(deadCodeCrossRepoPath, denyBody, "")
		// Pin the correlation id so the two denied answers below
		// are comparable byte for byte.
		req.Header.Set("X-Correlation-ID", "dead-cross-repo-deny-1")
		return req
	}
	rec := httptest.NewRecorder()
	srv.serveDeadCodeCrossRepoLocalAs(rec, denyRequest(), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), deadCodeFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
	if strings.Contains(rec.Body.String(), "hidden-consumer") {
		t.Errorf("deny body names the ungranted consumer: %q", rec.Body.String())
	}

	// Probe parity: the same deny against the failing store answers
	// the identical bytes with zero new statements — the denied
	// answer cannot vary with store (probe) state.
	failing, failingDB := deadCrossRepoComputeScriptedHandler(t, errDeadCrossRepoComputeProbe)
	srv.WithDeadCodeCrossRepoHandler(failing)
	again := httptest.NewRecorder()
	srv.serveDeadCodeCrossRepoLocalAs(again, denyRequest(), false)
	if again.Code != rec.Code || again.Body.String() != rec.Body.String() {
		t.Errorf("deny probe parity: %d %q vs %d %q, want identical bytes",
			again.Code, again.Body.String(), rec.Code, rec.Body.String())
	}
	if failingDB.queries.Load() != 0 {
		t.Errorf("deny against failing store: statements %d, want 0", failingDB.queries.Load())
	}
}

// TestDeadCodeCrossRepoFlagOffIdentical pins flag-OFF byte
// identity: with the flag off, the registered wave route answers
// exactly what the untouched terminated reader answers, so
// rollback is a pure flag flip with no residual lane bytes.
func TestDeadCodeCrossRepoFlagOffIdentical(t *testing.T) {
	t.Parallel()

	handler, _ := deadCrossRepoComputeScriptedHandler(t, nil)
	srv, production, core, _ := deadCrossRepoComputeServer(t, handler, nil)
	srv.WithDeadCodeCrossRepoCompute(false)

	for _, tc := range []struct {
		name, body, accept string
	}{
		{"canonical", deadCrossRepoComputeCanonicalBody, ""},
		{"envelope", deadCrossRepoComputeCanonicalBody, EnvelopeMIME},
		{"malformed", `{"repo_id":`, ""},
	} {
		rec := serveDeadCodeCrossRepoCompute(production, deadCodeCrossRepoPath, tc.body, tc.accept)
		if rec.Code != http.StatusOK || rec.Body.String() != core.body {
			t.Errorf("%s: OFF = %d %q, want the relayed core 200 %q", tc.name, rec.Code, rec.Body.String(), core.body)
		}
	}
}

// TestDeadCodeCrossRepoWaveTerminalSelector pins the selector with
// the flag ON: the cross-repo entry takes the flag switch and
// answers locally with no core contact, while scan and investigate
// take the terminated forward here only because their flags are
// off in this test server (each has its own flag switch behind
// the untouched gate). The slash twin rides the same terminal and
// gets the library mux's 404, exactly as core's own mux answers
// it.
func TestDeadCodeCrossRepoWaveTerminalSelector(t *testing.T) {
	t.Parallel()

	handler, db := deadCrossRepoComputeScriptedHandler(t, nil)
	srv, _, core, _ := deadCrossRepoComputeServer(t, handler, nil)
	wantStatements := deadCrossRepoComputeCanonicalStatements(t)
	before := db.queries.Load()
	found := false
	for _, entry := range deadCodeWave {
		rec := httptest.NewRecorder()
		before := core.hits
		srv.deadCodeWaveTerminal(entry)(rec, deadCrossRepoComputeRequest(entry.Path, deadCrossRepoComputeCanonicalBody, ""))
		local := core.hits == before
		if entry.Path == deadCodeCrossRepoPath {
			found = true
			if !local || rec.Code != http.StatusOK {
				t.Errorf("%s: %d with core hits +%d, want the local answer", entry.Path, rec.Code, core.hits-before)
			}
			continue
		}
		if local {
			t.Errorf("%s %s: answered locally, want the core forward", entry.Method, entry.Path)
		}
	}
	if !found {
		t.Fatal("deadCodeWave no longer carries cross-repo")
	}
	// Only the cross-repo entry answers locally, so the loop runs
	// exactly one canonical call's statements; the scan and
	// investigate entries forward with zero statements.
	if got := db.queries.Load() - before; got != int32(wantStatements) {
		t.Errorf("terminal loop statements = %d, want %d", got, wantStatements)
	}
}
