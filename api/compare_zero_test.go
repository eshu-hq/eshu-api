// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

var compareSpellings = []string{
	compareTarget,
	compareTarget + "/",
	"/api/v1/compare/environments",
	"/api/v1/compare/environments/",
}

// TestZeroCore_CompareClaim is the static zero-core proof for #399:
// Server.serveCompareEnvironmentsLocal's call graph reaches zero core
// sinks.
func TestZeroCore_CompareClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/compare/environments", Handler: "Server.serveCompareEnvironmentsLocal", Credential: "shared-key"},
	})
}

// TestCompareComputeEnabledParsing pins the flag env parser.
func TestCompareComputeEnabledParsing(t *testing.T) {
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
		got := CompareComputeEnabled(func(k string) string {
			if k == CompareComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("CompareComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
}

// TestCompareOnUsesNoCoreAndEmitsBothStoreSpans is the 4-layer runtime
// zero-core proof:
//  1. http.DefaultTransport tripwire stays at 0
//  2. stubCore and CoreCallCounter stay at 0
//  3. Both PG ("compare read") and Neo4j (graphread.ImpactSpanName)
//     store spans fire locally
//  4. Positive control: flag OFF hits core exactly once.
//
// Not parallel: swaps http.DefaultTransport.
func TestCompareOnUsesNoCoreAndEmitsBothStoreSpans(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	const reqBody = `{"workload_id":"workload:repo-1:orders","left":"staging","right":"prod"}`
	for _, spelling := range compareSpellings {
		pg := newCompareFakePG()
		graph := newCompareFakeGraph()
		h := newCompareHarness(t, compareLibraryOver(t, comparePGDB(t, pg), graph), true, true)

		recorder := &storespans.RecordingStoreSpans{}
		req := httptest.NewRequest(http.MethodPost, spelling, strings.NewReader(reqBody))
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)

		if strings.HasSuffix(spelling, "/") {
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: status = %d %q, want library 404", spelling, rec.Code, rec.Body.String())
			}
		} else {
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d %q, want local 200", spelling, rec.Code, rec.Body.String())
			}
			var sawPG, sawNeo bool
			for _, sp := range recorder.Snapshot() {
				if sp.System == storespans.StoreSystemPostgreSQL && sp.Name == compareread.ReadSpanName && sp.Operation == storespans.StoreOpRead {
					sawPG = true
				}
				if sp.System == storespans.StoreSystemNeo4j && sp.Name == graphread.ImpactSpanName && sp.Operation == storespans.StoreOpRead {
					sawNeo = true
				}
			}
			if !sawPG || !sawNeo {
				t.Errorf("%s: store spans sawPG=%v sawNeo=%v (spans=%+v), want both", spelling, sawPG, sawNeo, recorder.Snapshot())
			}
			listHits, getHits := pg.reads()
			if len(listHits) != 1 || len(getHits) != 1 {
				t.Errorf("%s: pg reads list=%v get=%v, want 1 list and 1 get", spelling, listHits, getHits)
			}
		}
		if tripwire.calls.Load() != 0 {
			t.Fatalf("%s: DefaultTransport calls = %d, want 0", spelling, tripwire.calls.Load())
		}
		if h.core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", spelling, h.core.hits)
		}
		h.counter.AssertZero(t, "compare zero-core "+spelling)
	}

	// Positive control: restore DefaultTransport and verify flag OFF forwards to stub core.
	http.DefaultTransport = original
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	offHandler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	rec := serveCompareReq(offHandler, compareTarget, reqBody, "")
	if rec.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("positive control flag OFF = %d hits=%d, want 200 and 1 core hit", rec.Code, core.hits)
	}
}

// TestCompareCypherCorpusScansClean captures all 4 rendered Cypher
// statements emitted by the real pinned library mux (C1 fetchWorkload,
// C2 fetchWorkloadByName, C3 instanceCypher, C4 resourcesCypher) and
// proves graphread.WriteFindings returns zero findings on every one.
func TestCompareCypherCorpusScansClean(t *testing.T) {
	t.Parallel()
	graph := newCompareFakeGraph()
	pg := newCompareFakePG()
	library := compareLibraryOver(t, comparePGDB(t, pg), graph)

	// Handle ladder exercises C1 (miss on workload:orders) -> C2
	// (fetchWorkloadByName) -> C3 (left & right instances) -> C4 (resources).
	rec := serveCompareReq(library, compareTarget, `{"workload_id":"workload:orders","left":"qa","right":"prod"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("handle compare = %d %s", rec.Code, rec.Body.String())
	}

	stmts := graph.statements()
	if len(stmts) != 6 {
		t.Fatalf("captured %d Cypher statements, want 6 (C1 + C2 + 2xC3 + 2xC4)", len(stmts))
	}
	var sawC1, sawC2, sawC3, sawC4 bool
	for i, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("stmt[%d] failed write-token scan: findings=%v\n%s", i, findings, stmt)
		}
		switch {
		case strings.Contains(stmt, "WHERE w.id = $workload_id"):
			sawC1 = true
		case strings.Contains(stmt, "WHERE w.name = $workload_name"):
			sawC2 = true
		case strings.Contains(stmt, "MATCH (i:WorkloadInstance)") && strings.Contains(stmt, "i.environment = $environment"):
			sawC3 = true
		case strings.Contains(stmt, "-[r:USES]->(c:CloudResource)"):
			sawC4 = true
		}
	}
	if !sawC1 || !sawC2 || !sawC3 || !sawC4 {
		t.Fatalf("corpus coverage incomplete: C1=%v C2=%v C3=%v C4=%v", sawC1, sawC2, sawC3, sawC4)
	}
}

// TestCompareFailClosedReadiness proves both critical traps on the raw
// library mux (nil Neo4j panics; nil DB silently downgrades inferred
// environments from 0.35 to unsupported 0.0) and proves the mandatory
// dual-store gate (s.core != nil && library != nil && graphReady &&
// dbReady) answers dest local 503 with no Retry-After and zero core
// hits.
func TestCompareFailClosedReadiness(t *testing.T) {
	t.Parallel()
	const inferredBody = `{"workload_id":"workload:repo-1:orders","left":"staging","right":"prod"}`

	t.Run("nil Neo4j panics without dest gate", func(t *testing.T) {
		t.Parallel()
		graphless := compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), nil)
		panicked := false
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			serveCompareReq(graphless, compareTarget, inferredBody, "")
		}()
		if !panicked {
			t.Fatal("graphless library did not panic; re-verify nil-Neo4j premise")
		}
	})

	t.Run("nil DB silently downgrades inferred to unsupported without dest gate", func(t *testing.T) {
		t.Parallel()
		var nilDB *sql.DB
		poolless := compareLibraryOver(t, nilDB, newCompareFakeGraph())
		rec := serveCompareReq(poolless, compareTarget, inferredBody, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"unsupported"`) ||
			!strings.Contains(rec.Body.String(), `"confidence":0`) {
			t.Fatalf("poolless library = %d %q, want silent downgrade to unsupported/0 (proves dbReady gate is mandatory)", rec.Code, rec.Body.String())
		}
	})

	for _, tc := range []struct {
		name       string
		setup      func(*testing.T) (*compareHarness, *compareCountingMux)
		wantErrSub string
	}{
		{
			name: "db unready",
			setup: func(t *testing.T) (*compareHarness, *compareCountingMux) {
				lib := &compareCountingMux{Handler: compareLibraryOver(t, nil, newCompareFakeGraph())}
				return newCompareHarness(t, lib, true, false), lib
			},
			wantErrSub: "compare compute is not configured",
		},
		{
			name: "graph unready",
			setup: func(t *testing.T) (*compareHarness, *compareCountingMux) {
				lib := &compareCountingMux{Handler: compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), nil)}
				return newCompareHarness(t, lib, false, true), lib
			},
			wantErrSub: "compare compute is not configured",
		},
		{
			name: "library nil",
			setup: func(t *testing.T) (*compareHarness, *compareCountingMux) {
				return newCompareHarness(t, nil, true, true), nil
			},
			wantErrSub: "compare compute is not configured",
		},
		{
			name: "core origin nil",
			setup: func(t *testing.T) (*compareHarness, *compareCountingMux) {
				lib := &compareCountingMux{Handler: compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), newCompareFakeGraph())}
				tel := NewTelemetry(nil)
				srv := NewServer("", skeletonTestKey).
					WithTelemetry(tel).
					WithCompareCompute(true).
					WithCompareLibrary(lib).
					WithCompareGraphReady(true).
					WithCompareDBReady(true)
				return &compareHarness{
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
			for _, spelling := range compareSpellings {
				rec := serveCompareReq(h.handler, spelling, inferredBody, "")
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
			if got := h.tel.snapshot().dispatches["compare"][viaNative][outcomeLocal503]; got != uint64(len(compareSpellings)) {
				t.Errorf("local_503 = %d, want %d", got, len(compareSpellings))
			}
			h.counter.AssertZero(t, "compare "+tc.name)
		})
	}
}

// TestCompareCallerDeadlineAndCancel pins core's caller-deadline
// semantics under QueryRunner's parent-first caller-deadline policy:
//   - plain expired caller deadline -> 500 (fixed workload lookup msg)
//   - statement timeout (live caller) -> 504
//   - caller cancel -> 499
func TestCompareCallerDeadlineAndCancel(t *testing.T) {
	t.Parallel()
	const reqBody = `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod"}`

	t.Run("expired caller deadline answers 500", func(t *testing.T) {
		t.Parallel()
		h := newCompareHarness(t, compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), newCompareFakeGraph()), true, true)
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, compareTarget, strings.NewReader(reqBody)).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "environment comparison workload lookup failed") {
			t.Fatalf("expired caller deadline = %d %q, want 500 fixed message", rec.Code, rec.Body.String())
		}
	})

	t.Run("statement deadline with live caller answers 504", func(t *testing.T) {
		t.Parallel()
		graph := newCompareFakeGraph()
		graph.fail = map[string]error{"MATCH (w:Workload)": context.DeadlineExceeded}
		h := newCompareHarness(t, compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), graph), true, true)
		rec := serveCompareReq(h.handler, compareTarget, reqBody, "")
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("statement deadline = %d %q, want 504", rec.Code, rec.Body.String())
		}
	})

	t.Run("caller cancel answers 499", func(t *testing.T) {
		t.Parallel()
		h := newCompareHarness(t, compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), newCompareFakeGraph()), true, true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, compareTarget, strings.NewReader(reqBody)).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)
		if rec.Code != 499 {
			t.Fatalf("caller cancel = %d %q, want 499", rec.Code, rec.Body.String())
		}
	})
}

// TestCompareAuthMatrixAndTelemetry pins the full auth matrix behind
// untouched compareReadGate plus allow/deny telemetry.
func TestCompareAuthMatrixAndTelemetry(t *testing.T) {
	t.Parallel()
	const reqBody = `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod"}`
	for _, spelling := range compareSpellings {
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			lib := &compareCountingMux{Handler: compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), newCompareFakeGraph())}
			h := newCompareHarness(t, lib, true, true)

			// Foreign Bearer -> relay
			reqForeign := httptest.NewRequest(http.MethodPost, spelling, strings.NewReader(reqBody))
			reqForeign.Header.Set("Authorization", "Bearer foreign-scoped-token")
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, reqForeign)
			if rec.Code != http.StatusOK || h.core.hits != 1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("foreign bearer = %d %q hits=%d, want relay 200", rec.Code, rec.Body.String(), h.core.hits)
			}

			// Session cookie -> relay
			reqSession := httptest.NewRequest(http.MethodPost, spelling, strings.NewReader(reqBody))
			reqSession.Header.Set("Cookie", "eshu_session=tok123")
			rec = httptest.NewRecorder()
			h.handler.ServeHTTP(rec, reqSession)
			if rec.Code != http.StatusOK || h.core.hits != 2 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("session cookie = %d %q hits=%d, want relay 200", rec.Code, rec.Body.String(), h.core.hits)
			}

			// Unauthenticated -> local 401
			rec = httptest.NewRecorder()
			h.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, spelling, strings.NewReader(reqBody)))
			if rec.Code != http.StatusUnauthorized || h.core.hits != 2 {
				t.Errorf("unauth = %d hits=%d, want 401 and no core contact", rec.Code, h.core.hits)
			}

			// Junk cookie -> local 401
			reqJunk := httptest.NewRequest(http.MethodPost, spelling, strings.NewReader(reqBody))
			reqJunk.Header.Set("Cookie", "theme=dark")
			rec = httptest.NewRecorder()
			h.handler.ServeHTTP(rec, reqJunk)
			if rec.Code != http.StatusUnauthorized || h.core.hits != 2 {
				t.Errorf("junk cookie = %d hits=%d, want 401 and no core contact", rec.Code, h.core.hits)
			}

			if lib.calls.Load() != 0 {
				t.Errorf("library calls = %d, want 0 for non-shared-key classes", lib.calls.Load())
			}
			if got := h.tel.snapshot().dispatches["compare"][viaRelay][outcomeCoreOK]; got != 2 {
				t.Errorf("relay dispatches = %d, want 2", got)
			}
		})
	}

	t.Run("empty server apiKey", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		lib := &compareCountingMux{Handler: &countingLibrary{body: `{"local":true}`}}
		handler := NewServer(upstream.URL, "").
			WithCompareCompute(true).
			WithCompareLibrary(lib).
			WithCompareGraphReady(true).
			WithCompareDBReady(true).
			Handler(DefaultV0Sunset)
		rec := serveCompareReq(handler, compareTarget, reqBody, "")
		if rec.Code != http.StatusUnauthorized || core.hits != 0 || lib.calls.Load() != 0 {
			t.Errorf("empty apiKey = %d core=%d lib=%d, want 401/0/0", rec.Code, core.hits, lib.calls.Load())
		}
	})

	t.Run("telemetry allow and deny", func(t *testing.T) {
		t.Parallel()
		lib := &compareCountingMux{Handler: compareLibraryOver(t, comparePGDB(t, newCompareFakePG()), newCompareFakeGraph())}
		h := newCompareHarness(t, lib, true, true)
		if rec := serveCompareReq(h.handler, compareTarget, reqBody, ""); rec.Code != http.StatusOK {
			t.Fatalf("allow = %d %s", rec.Code, rec.Body.String())
		}
		snap := h.tel.snapshot()
		if snap.authorizer["compare"][decisionAllow] != 1 || snap.dispatches["compare"][viaNative][outcomeLocalOK] != 1 {
			t.Errorf("allow telemetry = %+v, want allow=1 local_ok=1", snap)
		}

		denied := newCompareHarness(t, lib, true, true)
		before := lib.calls.Load()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, compareTarget, strings.NewReader(reqBody))
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		denied.srv.serveCompareEnvironmentsLocalAs(rec, req, false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), compareFamilyDenyMessage) {
			t.Errorf("deny = %d %q, want 403 %q", rec.Code, rec.Body.String(), compareFamilyDenyMessage)
		}
		snap = denied.tel.snapshot()
		if snap.authorizer["compare"][decisionDeny] != 1 || snap.dispatches["compare"][viaNative][outcomeDenied] != 1 {
			t.Errorf("deny telemetry = %+v, want deny=1 outcomeDenied=1", snap)
		}
		if lib.calls.Load() != before {
			t.Errorf("library called on deny: %d -> %d", before, lib.calls.Load())
		}
	})
}

// TestCompareFlagOffIdentity pins that flag OFF forwards every spelling
// to core byte-for-byte with zero library calls.
func TestCompareFlagOffIdentity(t *testing.T) {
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
		WithCompareLibrary(lib).
		WithCompareGraphReady(true).
		WithCompareDBReady(true).
		Handler(DefaultV0Sunset)
	for _, spelling := range compareSpellings {
		before := core.hits
		rec := serveCompareReq(handler, spelling, compareParityBody, "")
		if core.hits != before+1 || rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true,"from":"core"}` || rec.Header().Get("X-Core-Marker") != "core-origin" {
			t.Errorf("flag OFF %s = %d %q hits=%d->%d, want core forward", spelling, rec.Code, rec.Body.String(), before, core.hits)
		}
	}
	if lib.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 with flag OFF", lib.callCount())
	}
}
