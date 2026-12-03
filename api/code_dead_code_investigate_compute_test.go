// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Dead-code investigate flag-gated lane matrix (satellite
// eshu-hq/eshu-api#379, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve mount+content-reader on the scripted database, and the
// unconfigured fail-closed shapes. The scripted database answers
// every candidate-scan SELECT over content_entities with zero rows,
// so the reference handler answers exactly what core's own
// investigate handler writes for the empty corpus, pinned by byte
// parity in the lane tests (plus that analysis shape), never an
// invented body. Gate matrix and core answer order ride the shared
// investigate local core the census pins; the P-READ span proof is
// TestDeadCodeInvestigateProofRead below.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestDeadCodeInvestigateComputeFlagParses pins the flag forms and
// that no sibling flag enables this lane.
func TestDeadCodeInvestigateComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if DeadCodeInvestigateComputeEnvVar != "ESHU_API_CODE_DEAD_CODE_INVESTIGATE_COMPUTE" {
		t.Fatalf("flag name = %q", DeadCodeInvestigateComputeEnvVar)
	}
	if deadCodeInvestigateComputePath != deadCodeInvestigatePath {
		t.Fatalf("lane path = %q, want the frozen wave path %q", deadCodeInvestigateComputePath, deadCodeInvestigatePath)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := DeadCodeInvestigateComputeEnabled(func(key string) string {
			if key == DeadCodeInvestigateComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if DeadCodeInvestigateComputeEnabled(only) {
			t.Errorf("%s must not enable the dead-code investigate lane", sibling)
		}
	}
	t.Setenv(DeadCodeInvestigateComputeEnvVar, "")
	if DeadCodeInvestigateComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestDeadCodeInvestigateCensus is the static half of the zero-core
// claim for the investigate ON lane: the shared-key local handler
// reaches no core sink.
func TestDeadCodeInvestigateCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/dead-code/investigate", Handler: "Server.serveDeadCodeInvestigateLocal", Credential: "shared-key"},
	})
}

// TestDeadCodeInvestigateOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve investigate
// handler in both negotiated shapes, the v1 alias, one investigate
// page per go label, and no core contact. The scripted database
// holds no candidates, so the reference answer is the exact empty
// analysis page — asserted here, not invented.
func TestDeadCodeInvestigateOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := deadCodeInvestigateComputeScriptedHandler(t, nil)
	_, production, core, counter := deadCodeInvestigateComputeServer(t, handler, nil)
	wantStatements := deadCodeInvestigateComputeCanonicalStatements(t)
	for _, tc := range []struct {
		target, accept string
	}{
		{deadCodeInvestigatePath, ""},
		{deadCodeInvestigatePath, EnvelopeMIME},
		{"/api/v1/code/dead-code/investigate", ""},
	} {
		want := deadCodeInvestigateComputeReferenceAnswer(t, deadCodeInvestigateComputeCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"analysis":`) {
			t.Fatalf("reference answer = %d, want a 200 analysis page", want.Code)
		}
		before := db.queries.Load()
		rec := serveDeadCodeInvestigateCompute(production, tc.target, deadCodeInvestigateComputeCanonicalBody, tc.accept)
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
	counter.AssertZero(t, "dead-code investigate ON success")

	slash := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath+"/", deadCodeInvestigateComputeCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestDeadCodeInvestigateOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestDeadCodeInvestigateOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := deadCodeInvestigateComputeScriptedHandler(t, nil)
	srv, production, core, counter := deadCodeInvestigateComputeServer(t, handler, nil)
	srv.WithDeadCodeInvestigateCompute(false)

	off := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithDeadCodeInvestigateCompute(true)
	if on := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithDeadCodeInvestigateCompute(false)
	back := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 {
		t.Errorf("rollback = %d %q (core hits %d), want the OFF answer again", back.Code, back.Body.String(), core.hits)
	}
}

// TestDeadCodeInvestigateOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and a failing
// store (core's own fixed-message 500), zero core contact either
// way.
func TestDeadCodeInvestigateOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := deadCodeInvestigateComputeServer(t, nil, nil)
	rec := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	failing, _ := deadCodeInvestigateComputeScriptedHandler(t, errDeadCodeInvestigateComputeProbe)
	_, production, core, _ = deadCodeInvestigateComputeServer(t, failing, nil)
	rec = serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"dead-code investigation scan failed"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("failing store = %d %q Retry-After %q, want core's fixed-message 500", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("failing store: core hits = %d, want 0", core.hits)
	}
}

// TestDeadCodeInvestigateOnCoreOrder pins core's answer order on
// the investigate ON lane against the directly mounted handler's
// bytes: malformed JSON and a mistyped field answer core's 400s
// before any statement runs.
func TestDeadCodeInvestigateOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{"language":`},
		{"mistyped language", `{"language":123}`},
	} {
		handler, db := deadCodeInvestigateComputeScriptedHandler(t, nil)
		_, production, core, counter := deadCodeInvestigateComputeServer(t, handler, nil)
		want := deadCodeInvestigateComputeReferenceAnswer(t, tc.body, "", nil)
		rec := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestDeadCodeInvestigateBudgetExpiryAnswersRetryable503 pins the
// lane's own budget message: a library that returns without writing
// after the request budget expired gets the retryable 503 carrying
// the investigate fixed message, and files local_retryable_503. An
// already-expired parent context makes the budget expire
// deterministically.
func TestDeadCodeInvestigateBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := deadCodeInvestigateComputeServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := deadCodeInvestigateComputeRequest(deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveDeadCodeInvestigateLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != deadCodeInvestigateLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, deadCodeInvestigateLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, deadCodeInvestigateBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the investigate budget message with reason timeout", body)
	}
	if got := tel.snapshot().dispatches["code_dead_code"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_dead_code native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestDeadCodeInvestigateUnconfiguredMessageText pins the lane's
// own unconfigured-503 message text (not a sibling lane's).
func TestDeadCodeInvestigateUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := deadCodeInvestigateComputeServer(t, nil, nil)
	rec := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "dead-code investigate compute is not configured") {
		t.Errorf("no handler body = %q, want the investigate unconfigured message", rec.Body.String())
	}
}

// TestDeadCodeInvestigateDenyBranch pins the family authorizer deny
// on the investigate lane: the documented 403 with zero statements
// (reached only through the As seam today, as on the flow lanes).
func TestDeadCodeInvestigateDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := deadCodeInvestigateComputeScriptedHandler(t, nil)
	srv, _, core, _ := deadCodeInvestigateComputeServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveDeadCodeInvestigateLocalAs(rec, deadCodeInvestigateComputeRequest(deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), deadCodeFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}

// TestDeadCodeInvestigateOnCatalogDivergence pins the named catalog
// divergence: only the corpus-wide investigate shape resolves
// without a catalog (Neo4j is nil in the lane deps and the coverage
// reads need the opened pools), so a repo-scoped selector answers
// core's own coverage-read 500 and a name/slug selector answers
// core's own selector-lookup 500, where prod answers 200. Parity
// still holds because the reference runs the same handler:
// production and reference agree byte for byte on every leg with
// zero core contact. It kills a lane "fix" that resolves scoped
// selectors locally (the 500 legs would go 200) and any drift in
// core's fixed failure messages.
func TestDeadCodeInvestigateOnCatalogDivergence(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		body   string
		detail string
	}{
		{"repo-scoped id", `{"language":"go","repo_id":"repo-1"}`, `"dead-code investigation coverage read failed"`},
		{"repo-scoped canonical", `{"language":"go","repo_id":"repository:r1"}`, `"dead-code investigation coverage read failed"`},
		{"name selector", `{"language":"go","repo_id":"my-repo"}`, `"repository selector lookup failed"`},
	} {
		handler, _ := deadCodeInvestigateComputeScriptedHandler(t, nil)
		_, production, core, counter := deadCodeInvestigateComputeServer(t, handler, nil)
		want := deadCodeInvestigateComputeReferenceAnswer(t, tc.body, "", nil)
		if want.Code != http.StatusInternalServerError {
			t.Fatalf("%s: reference = %d %q, want core's 500", tc.name, want.Code, want.Body.String())
		}
		rec := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, tc.body, "")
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

// TestDeadCodeInvestigateFlagOffIdentical pins flag-OFF byte
// identity: with the flag off, the registered wave route answers
// exactly what the untouched terminated reader answers, so rollback
// is a pure flag flip with no residual lane bytes.
func TestDeadCodeInvestigateFlagOffIdentical(t *testing.T) {
	t.Parallel()

	handler, _ := deadCodeInvestigateComputeScriptedHandler(t, nil)
	srv, production, core, _ := deadCodeInvestigateComputeServer(t, handler, nil)
	srv.WithDeadCodeInvestigateCompute(false)

	for _, tc := range []struct {
		name, body, accept string
	}{
		{"canonical", deadCodeInvestigateComputeCanonicalBody, ""},
		{"envelope", deadCodeInvestigateComputeCanonicalBody, EnvelopeMIME},
		{"malformed", `{"language":`, ""},
	} {
		rec := serveDeadCodeInvestigateCompute(production, deadCodeInvestigatePath, tc.body, tc.accept)
		if rec.Code != http.StatusOK || rec.Body.String() != core.body {
			t.Errorf("%s: OFF = %d %q, want the relayed core 200 %q", tc.name, rec.Code, rec.Body.String(), core.body)
		}
	}
}
