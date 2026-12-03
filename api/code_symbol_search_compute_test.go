// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-symbol-search flag-gated lane matrix (satellite
// eshu-hq/eshu-api#396, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve content reader and symbol-search handler on the
// scripted database, and the unconfigured fail-closed shapes. The
// scripted row names renderApp, so the reference answer is a
// non-empty lexical page — asserted here, not invented. Gate
// matrix and core answer order ride the selector the lane shares
// with core; the P-READ span proof is
// TestCodeSymbolSearchProofRead.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestCodeSymbolSearchComputeFlagParses pins the flag forms and
// that no sibling flag enables this lane.
func TestCodeSymbolSearchComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeSymbolSearchComputeEnvVar != CodeSymbolsSearchComputeEnvVar {
		t.Fatalf("flag name = %q", CodeSymbolSearchComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeSymbolSearchComputeEnabled(func(key string) string {
			if key == CodeSymbolSearchComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowTaintPathComputeEnvVar, CodeFlowCfgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeSymbolSearchComputeEnabled(only) {
			t.Errorf("%s must not enable the symbol-search lane", sibling)
		}
	}
	t.Setenv(CodeSymbolSearchComputeEnvVar, "")
	if CodeSymbolSearchComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeSymbolSearchCensus is the static half of the zero-core
// claim for the symbol-search ON lane.
func TestCodeSymbolSearchCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/symbols/search", Handler: "Server.serveCodeSymbolSearchLocal", Credential: "shared-key"},
	})
}

// TestCodeSymbolSearchOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve symbol-search
// handler in both negotiated shapes, the v1 alias, one statement
// per call (the single symbol-aware leg), and no core contact. The
// scripted row names renderApp, so the reference answer is a
// non-empty page — asserted here, not invented.
func TestCodeSymbolSearchOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeSymbolSearchScriptedHandler(t, nil, nil)
	_, production, core, counter := codeSymbolSearchServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeSymbolSearchPath, ""},
		{codeSymbolSearchPath, EnvelopeMIME},
		{"/api/v1/code/symbols/search", ""},
	} {
		want := codeSymbolSearchReferenceAnswer(t, codeSymbolSearchCanonicalBody, tc.accept, nil, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), "renderApp") {
			t.Fatalf("reference answer = %d %q, want a 200 page naming renderApp", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeSymbolSearchLane(production, tc.target, codeSymbolSearchCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want 1", tc.target, got)
		}
	}
	// Slash twin: the wave's trailing-slash spelling rides the same
	// terminal, where the library mux answers its 404 — byte for
	// byte with the directly mounted handler for the same spelling,
	// with zero statements and zero core contact.
	beforeTwin := db.queries.Load()
	wantTwin := codeSymbolSearchReferenceAnswerAt(t, codeSymbolSearchPath+"/", codeSymbolSearchCanonicalBody, "", nil, nil)
	if wantTwin.Code != http.StatusNotFound {
		t.Fatalf("slash twin reference = %d %q, want the library 404", wantTwin.Code, wantTwin.Body.String())
	}
	recTwin := serveCodeSymbolSearchLane(production, codeSymbolSearchPath+"/", codeSymbolSearchCanonicalBody, "")
	if recTwin.Code != wantTwin.Code || recTwin.Body.String() != wantTwin.Body.String() {
		t.Errorf("slash twin = %d %q\nwant %d %q", recTwin.Code, recTwin.Body.String(), wantTwin.Code, wantTwin.Body.String())
	}
	if got := db.queries.Load() - beforeTwin; got != 0 {
		t.Errorf("slash twin: statements = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "symbol search ON success")
}

// TestCodeSymbolSearchRankerIgnoredPinsParity pins the
// ranker-ignored leg of the parity posture: with
// ESHU_SEMANTIC_SEARCH_* unset the constructor fails closed to
// nil, and a threaded non-nil ranker still serves the same bytes
// as the directly mounted handler with the same deps — the symbol
// route never consults the ranker.
func TestCodeSymbolSearchRankerIgnoredPinsParity(t *testing.T) {
	t.Parallel()

	if ranker := coreserve.NewCodeHybridRankerFromEnv(func(string) string { return "" }); ranker != nil {
		t.Fatalf("NewCodeHybridRankerFromEnv with empty env = %#v, want nil (lexical parity)", ranker)
	}
	handler, _ := codeSymbolSearchScriptedHandler(t, nil, stubSymbolRanker{})
	_, production, core, counter := codeSymbolSearchServer(t, handler, nil)
	for _, accept := range []string{"", EnvelopeMIME} {
		want := codeSymbolSearchReferenceAnswer(t, codeSymbolSearchCanonicalBody, accept, nil, stubSymbolRanker{})
		rec := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: %d %q\nwant %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"hybrid"`) {
			t.Errorf("Accept %q: body carries a hybrid mark on the symbol route: %q", accept, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "symbol search ranker-ignored parity")
}

// stubSymbolRanker is a non-nil ranker the symbol route must never
// consult: it fails the test if Rerank runs.
type stubSymbolRanker struct{}

func (stubSymbolRanker) Rerank(_ context.Context, _, _ string, _ []map[string]any) ([]map[string]any, bool) {
	panic("symbol route consulted the hybrid ranker")
}

// TestCodeSymbolSearchOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeSymbolSearchOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeSymbolSearchScriptedHandler(t, nil, nil)
	srv, production, core, counter := codeSymbolSearchServer(t, handler, nil)
	srv.WithCodeSymbolSearchCompute(false)

	off := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeSymbolSearchCompute(true)
	if on := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeSymbolSearchCompute(false)
	back := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeSymbolSearchOnUnconfiguredFailsClosed pins the
// unconfigured shape: no handler answers the dest local 503, zero
// core contact. A nil pool refuses the mount (the builder returns
// no handler) instead of threading core's literal-nil content
// reader, which the search handler would dereference.
func TestCodeSymbolSearchOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeSymbolSearchServer(t, nil, nil)
	rec := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	handler, err := buildCodeSymbolSearchHandler(nil, nil)
	if err != nil {
		t.Fatalf("buildCodeSymbolSearchHandler(nil, nil) error = %v, want a refused mount without error", err)
	}
	if handler != nil {
		t.Error("buildCodeSymbolSearchHandler(nil, nil) mounted over a nil pool, want no handler")
	}
}

// TestCodeSymbolSearchOnCoreOrder pins core's answer order on the
// symbol-search ON lane against the directly mounted handler's
// bytes: the documented non-canonical-selector 400 and the missing
// symbol 400, with the selector's own statement counts.
func TestCodeSymbolSearchOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name           string
		body           string
		wantStatus     int
		wantStatements int32
	}{
		// A non-canonical selector consults the repository
		// catalog once, matches nothing, and answers core's own
		// 400 not-found (prod resolves it where the lane has no
		// graph).
		{"non-canonical selector", codeSymbolSearchNonCanonicalBody, http.StatusBadRequest, 1},
		{"missing symbol", `{"repo_id":"repository:r1"}`, http.StatusBadRequest, 0},
	} {
		handler, db := codeSymbolSearchScriptedHandler(t, nil, nil)
		_, production, core, counter := codeSymbolSearchServer(t, handler, nil)
		want := codeSymbolSearchReferenceAnswer(t, tc.body, "", nil, nil)
		if want.Code != tc.wantStatus {
			t.Fatalf("%s: reference = %d %q, want core's %d", tc.name, want.Code, want.Body.String(), tc.wantStatus)
		}
		rec := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, tc.body, "")
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's %d %q", tc.name, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if tc.name == "non-canonical selector" && !strings.Contains(rec.Body.String(), `repository selector \"r1\" did not match any indexed repository`) {
			t.Errorf("%s: body = %q, want core's selector not-found", tc.name, rec.Body.String())
		}
		if got := db.queries.Load(); got != tc.wantStatements || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want %d and 0", tc.name, got, core.hits, tc.wantStatements)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCodeSymbolSearchStoreErrorAnswersFailure pins the store-error
// shape on the ON lane: a failing pool answers core's own read
// failure (not a forward, not a panic), byte-identical to the
// directly mounted handler.
func TestCodeSymbolSearchStoreErrorAnswersFailure(t *testing.T) {
	t.Parallel()

	handler, db := codeSymbolSearchScriptedHandler(t, errors.New("symbol parity probe: content exploded"), nil)
	_, production, core, counter := codeSymbolSearchServer(t, handler, nil)
	want := codeSymbolSearchReferenceAnswer(t, codeSymbolSearchCanonicalBody, "", errors.New("symbol parity probe: content exploded"), nil)
	rec := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("store error: %d %q, want %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if db.queries.Load() == 0 || core.hits != 0 {
		t.Errorf("store error: statements %d core hits %d, want >0 and 0", db.queries.Load(), core.hits)
	}
	counter.AssertZero(t, "symbol search store error")
}

// TestCodeSymbolSearchBudgetExpiryAnswersRetryable503 pins the
// symbol-search lane's own budget message: a library that returns
// without writing after the request budget expired gets the
// retryable 503 carrying the symbol-search fixed message (not a
// sibling lane's), and files local_retryable_503. An
// already-expired parent context makes the budget expire
// deterministically.
func TestCodeSymbolSearchBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeSymbolSearchServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeSearchAuthedPost(codeSymbolSearchPath, codeSymbolSearchCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeSymbolSearchLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeSymbolSearchBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the symbol-search budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_search"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_search native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeSymbolSearchUnconfiguredMessageText pins the
// symbol-search lane's own unconfigured-503 message text (not a
// sibling lane's).
func TestCodeSymbolSearchUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeSymbolSearchServer(t, nil, nil)
	rec := serveCodeSymbolSearchLane(production, codeSymbolSearchPath, codeSymbolSearchCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code symbol-search compute is not configured") {
		t.Errorf("no handler body = %q, want the symbol-search unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeSymbolSearchDenyBranch pins the family authorizer deny on
// the symbol-search lane: the documented 403 with zero statements
// (reached only through the As seam today, as on the flow lanes).
func TestCodeSymbolSearchDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeSymbolSearchScriptedHandler(t, nil, nil)
	srv, _, core, _ := codeSymbolSearchServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeSymbolSearchLocalAs(rec, codeSearchAuthedPost(codeSymbolSearchPath, codeSymbolSearchCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeSearchFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}

// TestCodeSymbolSearchLeavesSearchUntouchedByFlag pins the leaf
// boundary: with the symbol-search flag ON, /code/search (#393, a
// different leaf) still terminates on the core forward, byte for
// byte.
func TestCodeSymbolSearchLeavesSearchUntouchedByFlag(t *testing.T) {
	t.Parallel()

	handler, db := codeSymbolSearchScriptedHandler(t, nil, nil)
	_, production, core, counter := codeSymbolSearchServer(t, handler, nil)
	rec := serveCodeSymbolSearchLane(production, "/api/v0/code/search", `{"query":"Handle","repo_id":"repository:r1"}`, "")
	if rec.Code != http.StatusOK || rec.Body.String() != core.body {
		t.Errorf("search with symbol flag ON = %d %q, want the relayed core 200 %q", rec.Code, rec.Body.String(), core.body)
	}
	if db.queries.Load() != 0 {
		t.Errorf("search: statements = %d, want 0", db.queries.Load())
	}
	if core.hits != 1 || counter.Calls() != 1 {
		t.Errorf("search: core hits %d counter %d, want 1 and 1", core.hits, counter.Calls())
	}
}
