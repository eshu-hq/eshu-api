// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-search flag-gated lane matrix (satellite
// eshu-hq/eshu-api#393, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve content reader and search handler on the scripted
// database, and the unconfigured fail-closed shapes. The scripted
// rows carry HandleOrder, so the reference answer is a non-empty
// lexical page — asserted here, not invented. Gate matrix and core
// answer order ride the selector the lane shares with core; the
// P-READ span proof is TestCodeSearchProofRead.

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

// TestCodeSearchComputeFlagParses pins the flag forms and that no
// sibling flag enables this lane.
func TestCodeSearchComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeSearchComputeEnvVar != "ESHU_API_CODE_SEARCH_COMPUTE" {
		t.Fatalf("flag name = %q", CodeSearchComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeSearchComputeEnabled(func(key string) string {
			if key == CodeSearchComputeEnvVar {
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
		if CodeSearchComputeEnabled(only) {
			t.Errorf("%s must not enable the search lane", sibling)
		}
	}
	t.Setenv(CodeSearchComputeEnvVar, "")
	if CodeSearchComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeSearchCensus is the static half of the zero-core claim
// for the search ON lane.
func TestCodeSearchCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/search", Handler: "Server.serveCodeSearchLocal", Credential: "shared-key"},
	})
}

// TestCodeSearchOnServesLocally pins the ON success path: byte
// parity with the directly mounted coreserve search handler in both
// negotiated shapes, the v1 alias, two statements per call (the
// name+source path), and no core contact. The scripted rows carry
// HandleOrder, so the reference answer is a non-empty lexical page
// — asserted here, not invented.
func TestCodeSearchOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeSearchScriptedHandler(t, nil, nil)
	_, production, core, counter := codeSearchServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeSearchPath, ""},
		{codeSearchPath, EnvelopeMIME},
		{"/api/v1/code/search", ""},
	} {
		want := codeSearchReferenceAnswer(t, codeSearchCanonicalBody, tc.accept, nil, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), "HandleOrder") {
			t.Fatalf("reference answer = %d %q, want a 200 page naming HandleOrder", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeSearchLane(production, tc.target, codeSearchCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 2 {
			t.Errorf("%s: statements = %d, want 2", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "search ON success")

	slash := serveCodeSearchLane(production, codeSearchPath+"/", codeSearchCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeSearchRankerNilServesLexicalOrder pins the ranker-nil
// leg of the parity posture: with ESHU_SEMANTIC_SEARCH_* unset the
// constructor fails closed to nil, and the lane serves the lexical
// content order — no hybrid backend mark — byte-identical to the
// directly mounted nil-ranker handler.
func TestCodeSearchRankerNilServesLexicalOrder(t *testing.T) {
	t.Parallel()

	if ranker := coreserve.NewCodeHybridRankerFromEnv(func(string) string { return "" }); ranker != nil {
		t.Fatalf("NewCodeHybridRankerFromEnv with empty env = %#v, want nil (lexical parity)", ranker)
	}
	handler, _ := codeSearchScriptedHandler(t, nil, nil)
	_, production, core, counter := codeSearchServer(t, handler, nil)
	for _, accept := range []string{"", EnvelopeMIME} {
		want := codeSearchReferenceAnswer(t, codeSearchCanonicalBody, accept, nil, nil)
		rec := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: %d %q\nwant %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"hybrid"`) {
			t.Errorf("Accept %q: body carries a hybrid mark on the nil-ranker leg: %q", accept, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"search_backend"`) {
			t.Errorf("Accept %q: body carries a search_backend mark on the nil-ranker leg: %q", accept, rec.Body.String())
		}
		// Lexical offset order (relative_path, start_line): the
		// orders/handle.go row precedes ui/render.go, exactly as
		// core serves it when the ranker is unset.
		if before, after := strings.Index(rec.Body.String(), "HandleOrder"), strings.Index(rec.Body.String(), "renderApp"); before < 0 || after < 0 || before > after {
			t.Errorf("Accept %q: body = %q, want the lexical offset order", accept, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "search nil-ranker lexical order")
}

// TestCodeSearchOffRollbackRelaysByteForByte pins the OFF lane
// and the exact rollback: flag off relays core bytes, ON answers
// locally, off again restores the same bytes.
func TestCodeSearchOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeSearchScriptedHandler(t, nil, nil)
	srv, production, core, counter := codeSearchServer(t, handler, nil)
	srv.WithCodeSearchCompute(false)

	off := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeSearchCompute(true)
	if on := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeSearchCompute(false)
	back := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 2 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeSearchOnUnconfiguredFailsClosed pins the unconfigured
// shape: no handler answers the dest local 503, zero core contact.
// A nil pool refuses the mount (the builder returns no handler)
// instead of threading core's literal-nil content reader, which
// the search handler would dereference.
func TestCodeSearchOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeSearchServer(t, nil, nil)
	rec := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	handler, err := buildCodeSearchHandler(nil, nil)
	if err != nil {
		t.Fatalf("buildCodeSearchHandler(nil, nil) error = %v, want a refused mount without error", err)
	}
	if handler != nil {
		t.Error("buildCodeSearchHandler(nil, nil) mounted over a nil pool, want no handler")
	}
}

// TestCodeSearchOnCoreOrder pins core's answer order on the search
// ON lane against the directly mounted handler's bytes: the
// documented non-canonical-selector 400 and the short global-query
// 400, both without touching the store.
func TestCodeSearchOnCoreOrder(t *testing.T) {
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
		{"non-canonical selector", codeSearchNonCanonicalBody, http.StatusBadRequest, 1},
		{"short global query", `{"query":"re"}`, http.StatusBadRequest, 0},
	} {
		handler, db := codeSearchScriptedHandler(t, nil, nil)
		_, production, core, counter := codeSearchServer(t, handler, nil)
		want := codeSearchReferenceAnswer(t, tc.body, "", nil, nil)
		if want.Code != tc.wantStatus {
			t.Fatalf("%s: reference = %d %q, want core's %d", tc.name, want.Code, want.Body.String(), tc.wantStatus)
		}
		rec := serveCodeSearchLane(production, codeSearchPath, tc.body, "")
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

// TestCodeSearchStoreErrorAnswersFailure pins the store-error
// shape on the ON lane: a failing pool answers core's own read
// failure (not a forward, not a panic), byte-identical to the
// directly mounted handler.
func TestCodeSearchStoreErrorAnswersFailure(t *testing.T) {
	t.Parallel()

	handler, db := codeSearchScriptedHandler(t, errors.New("search parity probe: content exploded"), nil)
	_, production, core, counter := codeSearchServer(t, handler, nil)
	want := codeSearchReferenceAnswer(t, codeSearchCanonicalBody, "", errors.New("search parity probe: content exploded"), nil)
	rec := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("store error: %d %q, want %d %q", rec.Code, rec.Body.String(), want.Code, rec.Body.String())
	}
	if db.queries.Load() == 0 || core.hits != 0 {
		t.Errorf("store error: statements %d core hits %d, want >0 and 0", db.queries.Load(), core.hits)
	}
	counter.AssertZero(t, "search store error")
}

// TestCodeSearchBudgetExpiryAnswersRetryable503 pins the search
// lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the search fixed message (not a sibling lane's), and
// files local_retryable_503. An already-expired parent context
// makes the budget expire deterministically.
func TestCodeSearchBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeSearchServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeSearchAuthedPost(codeSearchPath, codeSearchCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeSearchLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeSearchBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the search budget message with reason timeout", body)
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

// TestCodeSearchUnconfiguredMessageText pins the search lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeSearchUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeSearchServer(t, nil, nil)
	rec := serveCodeSearchLane(production, codeSearchPath, codeSearchCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code search compute is not configured") {
		t.Errorf("no handler body = %q, want the search unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeSearchDenyBranch pins the family authorizer deny on the
// search lane: the documented 403 with zero statements (reached
// only through the As seam today, as on the flow lanes).
func TestCodeSearchDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeSearchScriptedHandler(t, nil, nil)
	srv, _, core, _ := codeSearchServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeSearchLocalAs(rec, codeSearchAuthedPost(codeSearchPath, codeSearchCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeSearchFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}

// TestCodeSearchSymbolsUntouchedByFlag pins the leaf boundary:
// with the search flag ON, /code/symbols/search (#396) still
// terminates on the core forward, byte for byte.
func TestCodeSearchSymbolsUntouchedByFlag(t *testing.T) {
	t.Parallel()

	handler, db := codeSearchScriptedHandler(t, nil, nil)
	_, production, core, counter := codeSearchServer(t, handler, nil)
	rec := serveCodeSearchLane(production, "/api/v0/code/symbols/search", `{"symbol":"Render"}`, "")
	if rec.Code != http.StatusOK || rec.Body.String() != core.body {
		t.Errorf("symbols with search flag ON = %d %q, want the relayed core 200 %q", rec.Code, rec.Body.String(), core.body)
	}
	if db.queries.Load() != 0 {
		t.Errorf("symbols: statements = %d, want 0", db.queries.Load())
	}
	if core.hits != 1 || counter.Calls() != 1 {
		t.Errorf("symbols: core hits %d counter %d, want 1 and 1", core.hits, counter.Calls())
	}
}
