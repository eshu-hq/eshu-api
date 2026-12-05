// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

var codeownersSpellings = []string{
	codeownersTarget,
	codeownersTarget + "/",
	"/api/v1/codeowners/ownership",
	"/api/v1/codeowners/ownership/",
}

// TestZeroCore_CodeownersClaim is the static zero-core proof for #205:
// Server.serveCodeownersOwnershipLocal's call graph reaches zero core
// sinks.
func TestZeroCore_CodeownersClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/codeowners/ownership", Handler: "Server.serveCodeownersOwnershipLocal", Credential: "shared-key"},
	})
}

// TestCodeownersComputeEnabledParsing pins the flag env parser.
func TestCodeownersComputeEnabledParsing(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"yes":    false,
		"1":      true,
		"true":   true,
		" TRUE ": true,
		" 1 ":    true,
	} {
		got := CodeownersComputeEnabled(func(k string) string {
			if k == CodeownersComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("CodeownersComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
}

// TestCodeownersOnUsesNoCoreAndEmitsBothStoreSpans is the 4-layer
// runtime zero-core proof:
//  1. http.DefaultTransport tripwire stays at 0
//  2. stubCore and CoreCallCounter stay at 0
//  3. Both PG ("codeowners read") and Neo4j (graphread.ImpactSpanName)
//     store spans plus the library span (query.codeowners_ownership)
//     fire locally
//  4. Positive control: flag OFF hits core exactly once.
//
// Not parallel: swaps http.DefaultTransport.
func TestCodeownersOnUsesNoCoreAndEmitsBothStoreSpans(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })
	spans := installPackageRegistryLibrarySpans()

	for _, spelling := range codeownersSpellings {
		for _, q := range []string{"?repository_id=repo-a", "?repository_id=repo-b"} {
			target := spelling + q
			pg := newCodeownersFakePG()
			graph := newCodeownersFakeGraph()
			h := newCodeownersHarness(t, codeownersLibraryOver(t, codeownersPGDB(t, pg), graph), true, true)

			recorder := &storespans.RecordingStoreSpans{}
			req := authedRequest(http.MethodGet, target)
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
			req, traceID, endScope := spans.withRequestScope(req)
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, req)
			endScope()

			if strings.HasSuffix(spelling, "/") {
				if rec.Code != http.StatusNotFound {
					t.Errorf("%s: status = %d %q, want library 404", target, rec.Code, rec.Body.String())
				}
			} else {
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: status = %d %q, want local 200", target, rec.Code, rec.Body.String())
				}
				libNames := strings.Join(spans.spanNamesFor(traceID), ",")
				if !strings.Contains(libNames, "query.codeowners_ownership") {
					t.Errorf("%s: library spans %q lack query.codeowners_ownership", target, libNames)
				}
				var sawPG, sawNeo bool
				for _, sp := range recorder.Snapshot() {
					if sp.System == storespans.StoreSystemPostgreSQL && sp.Name == codeownersread.ReadSpanName && sp.Operation == storespans.StoreOpRead {
						sawPG = true
					}
					if sp.System == storespans.StoreSystemNeo4j && sp.Name == graphread.ImpactSpanName && sp.Operation == storespans.StoreOpRead {
						sawNeo = true
					}
				}
				if !sawPG || !sawNeo {
					t.Errorf("%s: store spans sawPG=%v sawNeo=%v (spans=%+v), want both", target, sawPG, sawNeo, recorder.Snapshot())
				}
				if len(pg.repoReads()) != 1 {
					t.Errorf("%s: pg reads = %v, want 1", target, pg.repoReads())
				}
			}
			if tripwire.calls.Load() != 0 {
				t.Fatalf("%s: DefaultTransport calls = %d, want 0", target, tripwire.calls.Load())
			}
			if h.core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", target, h.core.hits)
			}
			h.counter.AssertZero(t, "codeowners zero-core "+target)
		}
	}

	// Positive control: restore DefaultTransport and verify flag OFF forwards to stub core.
	http.DefaultTransport = original
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	offHandler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	rec := serveCodeownersReq(offHandler, codeownersQuery("repository_id=repo-a"), "")
	if rec.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("positive control flag OFF = %d hits=%d, want 200 and 1 core hit", rec.Code, core.hits)
	}
}

// TestCodeownersCypherCorpusScansClean captures all 5 rendered Cypher
// statements emitted by the real pinned library mux (C1 initial
// OwnershipCyphers, C2-C4 cursor OwnershipCyphers, and C5
// LastMatchOwnerCypher) and proves graphread.WriteFindings returns
// zero findings on every one.
func TestCodeownersCypherCorpusScansClean(t *testing.T) {
	t.Parallel()
	graph := newCodeownersFakeGraph()
	pg := newCodeownersFakePG()
	library := codeownersLibraryOver(t, codeownersPGDB(t, pg), graph)

	// 1) Initial page + manifest hit (C1).
	if rec := serveCodeownersReq(library, codeownersQuery("repository_id=repo-a&limit=1"), ""); rec.Code != http.StatusOK {
		t.Fatalf("C1 = %d %s", rec.Code, rec.Body.String())
	}
	// 2) Cursor page + CODEOWNERS fallback (C2, C3, C4, and C5).
	if rec := serveCodeownersReq(library, codeownersQuery("repository_id=repo-b&limit=1&after_order_index=0&after_pattern=*&after_ref=@org/base"), ""); rec.Code != http.StatusOK {
		t.Fatalf("C2-C5 = %d %s", rec.Code, rec.Body.String())
	}

	stmts := graph.statements()
	if len(stmts) != 5 {
		t.Fatalf("captured %d Cypher statements, want 5 (C1 initial + C2..C4 cursor + C5 last-match)", len(stmts))
	}
	var sawInitial, sawGT, sawPat, sawRef, sawLastMatch bool
	for i, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("stmt[%d] failed write-token scan: findings=%v\n%s", i, findings, stmt)
		}
		switch {
		case strings.Contains(stmt, "ORDER BY rel.order_index DESC"):
			sawLastMatch = true
		case strings.Contains(stmt, "team.ref > $after_ref"):
			sawRef = true
		case strings.Contains(stmt, "rel.pattern > $after_pattern"):
			sawPat = true
		case strings.Contains(stmt, "rel.order_index > $after_order_index"):
			sawGT = true
		case strings.Contains(stmt, "DECLARES_CODEOWNER"):
			sawInitial = true
		}
	}
	if !sawInitial || !sawGT || !sawPat || !sawRef || !sawLastMatch {
		t.Fatalf("corpus coverage incomplete: initial=%v gt=%v pat=%v ref=%v lastMatch=%v",
			sawInitial, sawGT, sawPat, sawRef, sawLastMatch)
	}
}

// TestCodeownersFailClosedReadiness proves the mandatory dual-store
// gate (s.core != nil && library != nil && graphReady && dbReady)
// answers dest local 503 (no Retry-After, zero core hits) and never
// leaks the boxed-nil ServiceCatalogCorrelationStore 500 trap.
func TestCodeownersFailClosedReadiness(t *testing.T) {
	t.Parallel()
	// First pin the boxed-nil premise directly on a poolless library mux:
	// with DB == nil, pinned serve_router.go wraps nil reader in a
	// non-nil interface, causing CodeownersOwnershipHandler to answer 500.
	t.Run("boxed-nil DB premise is 500 without dest gate", func(t *testing.T) {
		t.Parallel()
		var nilDB *sql.DB
		poolless := codeownersLibraryOver(t, nilDB, newCodeownersFakeGraph())
		rec := serveCodeownersReq(poolless, codeownersQuery("repository_id=repo-a"), "")
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("poolless library = %d %q, want 500 (proves dbReady gate is mandatory)", rec.Code, rec.Body.String())
		}
	})

	for _, tc := range []struct {
		name       string
		setup      func(*testing.T) (*codeownersHarness, *codeownersCountingMux)
		wantErrSub string
	}{
		{
			name: "db unready",
			setup: func(t *testing.T) (*codeownersHarness, *codeownersCountingMux) {
				lib := &codeownersCountingMux{Handler: codeownersLibraryOver(t, nil, newCodeownersFakeGraph())}
				return newCodeownersHarness(t, lib, true, false), lib
			},
			wantErrSub: "codeowners compute is not configured",
		},
		{
			name: "graph unready",
			setup: func(t *testing.T) (*codeownersHarness, *codeownersCountingMux) {
				lib := &codeownersCountingMux{Handler: codeownersLibraryOver(t, codeownersPGDB(t, newCodeownersFakePG()), newCodeownersFakeGraph())}
				return newCodeownersHarness(t, lib, false, true), lib
			},
			wantErrSub: "codeowners compute is not configured",
		},
		{
			name: "library nil",
			setup: func(t *testing.T) (*codeownersHarness, *codeownersCountingMux) {
				return newCodeownersHarness(t, nil, true, true), nil
			},
			wantErrSub: "codeowners compute is not configured",
		},
		{
			name: "core origin nil",
			setup: func(t *testing.T) (*codeownersHarness, *codeownersCountingMux) {
				lib := &codeownersCountingMux{Handler: codeownersLibraryOver(t, codeownersPGDB(t, newCodeownersFakePG()), newCodeownersFakeGraph())}
				tel := NewTelemetry(nil)
				srv := NewServer("", skeletonTestKey).
					WithTelemetry(tel).
					WithCodeownersCompute(true).
					WithCodeownersLibrary(lib).
					WithCodeownersGraphReady(true).
					WithCodeownersDBReady(true)
				return &codeownersHarness{
					srv:     srv,
					handler: srv.Handler(DefaultV0Sunset),
					core:    &stubCore{},
					counter: &CoreCallCounter{},
					tel:     tel,
				}, lib
			},
			wantErrSub: "core origin is not configured",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, lib := tc.setup(t)
			for _, spelling := range codeownersSpellings {
				rec := serveCodeownersReq(h.handler, spelling+"?repository_id=repo-a", "")
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s: status = %d %q, want 503", spelling, rec.Code, rec.Body.String())
				}
				if rec.Header().Get("Retry-After") != "" {
					t.Errorf("%s: Retry-After = %q, want empty on permanent local 503", spelling, rec.Header().Get("Retry-After"))
				}
				if !strings.Contains(rec.Body.String(), tc.wantErrSub) {
					t.Errorf("%s: body = %q, want %q", spelling, rec.Body.String(), tc.wantErrSub)
				}
			}
			if lib != nil && lib.calls.Load() != 0 {
				t.Errorf("library calls = %d, want 0", lib.calls.Load())
			}
			if h.core.hits != 0 {
				t.Errorf("core hits = %d, want 0", h.core.hits)
			}
			if got := h.tel.snapshot().dispatches["codeowners"][viaNative][outcomeLocal503]; got != uint64(len(codeownersSpellings)) {
				t.Errorf("local_503 = %d, want %d", got, len(codeownersSpellings))
			}
			h.counter.AssertZero(t, "codeowners "+tc.name)
		})
	}
}

// TestCodeownersAuthMatrixAndTelemetry pins the full auth matrix behind
// untouched w8bNarrowReadGate (foreign Bearer & session cookie ->
// explicit relay viaRelay; unauth, junk cookie, empty server apiKey ->
// local 401 with 0 core / 0 library hits) and authorizer/dispatch
// telemetry on both allow and deny branches.
func TestCodeownersAuthMatrixAndTelemetry(t *testing.T) {
	t.Parallel()
	for _, spelling := range codeownersSpellings {
		target := spelling + "?repository_id=repo-a"
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			lib := &codeownersCountingMux{Handler: codeownersLibraryOver(t, codeownersPGDB(t, newCodeownersFakePG()), newCodeownersFakeGraph())}
			h := newCodeownersHarness(t, lib, true, true)

			// Foreign Bearer -> relay
			reqForeign := httptest.NewRequest(http.MethodGet, target, nil)
			reqForeign.Header.Set("Authorization", "Bearer foreign-scoped-token")
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, reqForeign)
			if rec.Code != http.StatusOK || h.core.hits != 1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("foreign bearer = %d %q hits=%d, want relay 200", rec.Code, rec.Body.String(), h.core.hits)
			}

			// Session cookie -> relay
			reqSession := httptest.NewRequest(http.MethodGet, target, nil)
			reqSession.Header.Set("Cookie", "eshu_session=tok123")
			rec = httptest.NewRecorder()
			h.handler.ServeHTTP(rec, reqSession)
			if rec.Code != http.StatusOK || h.core.hits != 2 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("session cookie = %d %q hits=%d, want relay 200", rec.Code, rec.Body.String(), h.core.hits)
			}

			// Unauthenticated -> local 401
			rec = httptest.NewRecorder()
			h.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
			if rec.Code != http.StatusUnauthorized || h.core.hits != 2 {
				t.Errorf("unauth = %d hits=%d, want 401 and no core contact", rec.Code, h.core.hits)
			}

			// Junk cookie -> local 401
			reqJunk := httptest.NewRequest(http.MethodGet, target, nil)
			reqJunk.Header.Set("Cookie", "theme=dark")
			rec = httptest.NewRecorder()
			h.handler.ServeHTTP(rec, reqJunk)
			if rec.Code != http.StatusUnauthorized || h.core.hits != 2 {
				t.Errorf("junk cookie = %d hits=%d, want 401 and no core contact", rec.Code, h.core.hits)
			}

			if lib.calls.Load() != 0 {
				t.Errorf("library calls = %d, want 0 for non-shared-key classes", lib.calls.Load())
			}
			snap := h.tel.snapshot()
			if got := snap.dispatches["codeowners"][viaRelay][outcomeCoreOK]; got != 2 {
				t.Errorf("relay dispatches = %d, want 2", got)
			}
		})
	}

	// Empty server apiKey -> local 401, zero core, zero library.
	t.Run("empty server apiKey", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		lib := &codeownersCountingMux{Handler: &countingLibrary{body: `{"local":true}`}}
		handler := NewServer(upstream.URL, "").
			WithCodeownersCompute(true).
			WithCodeownersLibrary(lib).
			WithCodeownersGraphReady(true).
			WithCodeownersDBReady(true).
			Handler(DefaultV0Sunset)
		rec := serveCodeownersReq(handler, codeownersQuery("repository_id=repo-a"), "")
		if rec.Code != http.StatusUnauthorized || core.hits != 0 || lib.calls.Load() != 0 {
			t.Errorf("empty apiKey = %d core=%d lib=%d, want 401/0/0", rec.Code, core.hits, lib.calls.Load())
		}
	})

	// Allow + deny authorizer & dispatch telemetry.
	t.Run("telemetry allow and deny", func(t *testing.T) {
		t.Parallel()
		lib := &codeownersCountingMux{Handler: codeownersLibraryOver(t, codeownersPGDB(t, newCodeownersFakePG()), newCodeownersFakeGraph())}
		h := newCodeownersHarness(t, lib, true, true)
		if rec := serveCodeownersReq(h.handler, codeownersQuery("repository_id=repo-a"), ""); rec.Code != http.StatusOK {
			t.Fatalf("allow = %d %s", rec.Code, rec.Body.String())
		}
		snap := h.tel.snapshot()
		if snap.authorizer["codeowners"][decisionAllow] != 1 || snap.dispatches["codeowners"][viaNative][outcomeLocalOK] != 1 {
			t.Errorf("allow telemetry = %+v, want allow=1 local_ok=1", snap)
		}

		denied := newCodeownersHarness(t, lib, true, true)
		before := lib.calls.Load()
		rec := httptest.NewRecorder()
		denied.srv.serveCodeownersOwnershipLocalAs(rec, authedRequest(http.MethodGet, codeownersQuery("repository_id=repo-a")), false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), w8bNarrowFamilyDenyMessage) {
			t.Errorf("deny = %d %q, want 403 %q", rec.Code, rec.Body.String(), w8bNarrowFamilyDenyMessage)
		}
		snap = denied.tel.snapshot()
		if snap.authorizer["codeowners"][decisionDeny] != 1 || snap.dispatches["codeowners"][viaNative][outcomeDenied] != 1 {
			t.Errorf("deny telemetry = %+v, want deny=1 outcomeDenied=1", snap)
		}
		if lib.calls.Load() != before {
			t.Errorf("library called on deny: %d -> %d", before, lib.calls.Load())
		}
	})
}

// TestCodeownersFlagOffIdentityAndSiblingsUntouched pins:
//  1. Flag OFF forwards every spelling to core with library untouched.
//  2. Flag ON touches ONLY /api/v0/codeowners/ownership; all 14 sibling
//     w8bNarrowWave routes continue forwarding to core with 0 library hits.
func TestCodeownersFlagOffIdentityAndSiblingsUntouched(t *testing.T) {
	t.Parallel()
	t.Run("flag OFF identity", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{
			status: http.StatusOK,
			body:   `{"relayed":true,"from":"core"}`,
			header: http.Header{"X-Core-Marker": []string{"core-origin"}},
		}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		lib := &countingLibrary{body: `{"local":true}`}
		handler := NewServer(upstream.URL, skeletonTestKey).
			WithCodeownersLibrary(lib).
			WithCodeownersGraphReady(true).
			WithCodeownersDBReady(true).
			Handler(DefaultV0Sunset)
		for _, spelling := range codeownersSpellings {
			before := core.hits
			rec := serveCodeownersReq(handler, spelling+"?repository_id=repo-a", "")
			if core.hits != before+1 || rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true,"from":"core"}` || rec.Header().Get("X-Core-Marker") != "core-origin" {
				t.Errorf("flag OFF %s = %d %q hits=%d->%d, want core forward", spelling, rec.Code, rec.Body.String(), before, core.hits)
			}
		}
		if lib.callCount() != 0 {
			t.Errorf("library calls = %d, want 0 with flag OFF", lib.callCount())
		}
	})

	t.Run("14 sibling w8bNarrowWave routes untouched when flag ON", func(t *testing.T) {
		t.Parallel()
		lib := &codeownersCountingMux{Handler: &countingLibrary{body: `{"local":true}`}}
		h := newCodeownersHarness(t, lib, true, true)
		siblingCount := 0
		for _, entry := range w8bNarrowWave {
			if entry.Path == codeownersOwnershipPath {
				continue
			}
			siblingCount++
			reqPath := strings.ReplaceAll(entry.Path, "{incident_id}", "inc-1")
			reqBody := ""
			if entry.Method == http.MethodPost {
				reqBody = `{}`
			}
			before := h.core.hits
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, w8bNarrowAuthedReq(entry.Method, reqPath, reqBody))
			if h.core.hits != before+1 || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("sibling %s %s = %d %q hits=%d->%d, want untouched core forward", entry.Method, entry.Path, rec.Code, rec.Body.String(), before, h.core.hits)
			}
		}
		if siblingCount != 14 {
			t.Errorf("checked %d siblings, want 14", siblingCount)
		}
		if lib.calls.Load() != 0 {
			t.Errorf("codeowners library calls = %d during sibling requests, want 0", lib.calls.Load())
		}
	})
}
