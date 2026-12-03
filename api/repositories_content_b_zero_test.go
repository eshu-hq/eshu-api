// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// repositoriesNilDBMux builds the pinned library mux with no
// Postgres handle but the live shaped graph: the only way to
// reach the pin's content-absent legs. The dest lane never
// routes here (the seam 503s first); tests use it to record
// pin behavior without a lane claim.
func repositoriesNilDBMux(t *testing.T, fake *repositoriesFakeGraph) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     repositoriesTestQueryRunner(t, fake),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux with nil DB: %v", err)
	}
	return mux
}

// Repositories L4 content-B runtime zero-core + readiness
// proof (census docs/decisions/repositories-census.md L4):
// for every flipped route, flag ON answers the shared-key
// class locally with the transport tripwire and the core
// counter at zero. Content and stats keep the graph
// selector/ref legs, so they carry the neo4j span; coverage
// reads the content store first and never touches the graph
// when it is available, so its local evidence is the
// dispatched PG statement on the serve itself plus the
// non-vacuous bytes (the L3 content-only precedent). Foreign
// credential classes still relay explicitly and
// credential-less callers still get the standing 401 with zero
// core contact. All three routes are PG-legged, so
// graph-unready OR db-unready answers the local 503 before
// the library is touched — including the trailing-slash
// twins, which ride their explicit registrations to the
// library's 404 exactly as core does today. Dead-DB,
// failure-injection (fixed-500 attribution with graph
// silence on failing coverage, graph-error 500s, timeouts,
// 499 cancel), and readiness shapes prove the handler stages
// answer locally with zero core contact. A DB-nil library
// mux is deliberately never built here: the seam 503s every
// L4 spelling instead, the same unreachable-configuration
// argument as L1–L3.

// TestZeroCore_RepositoriesL4Claims is the static zero-core
// half for #261, #263, and #265.
func TestZeroCore_RepositoriesL4Claims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/{repo_id}/content", Handler: "Server.serveRepositoriesContentLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/repositories/{repo_id}/coverage", Handler: "Server.serveRepositoriesCoverageLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/repositories/{repo_id}/stats", Handler: "Server.serveRepositoriesStatsLocal", Credential: "shared-key"},
	})
}

// repositoriesL4ZeroRoutes is the runtime-proof table: one
// census-valid shared-key target per flipped route.
var repositoriesL4ZeroRoutes = []struct {
	route string
	path  string
}{
	{"content", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go"},
	{"coverage", "/api/v0/repositories/repo-current/coverage"},
	{"stats", "/api/v0/repositories/repo-current/stats"},
}

// TestRepositoriesL4FlagOnRelayPreservation pins, per flipped
// route, that flag ON does not move the gate.
func TestRepositoriesL4FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range repositoriesL4ZeroRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesContentBMux(t, repositoriesContentBSeed())}
			_, handler, core, _ := repositoriesL1Server(t, library, true)
			serve := func(class string) *httptest.ResponseRecorder {
				req := authedRequest(http.MethodGet, tc.path)
				switch class {
				case "foreign":
					req.Header.Set("Authorization", "Bearer [REDACTED]")
				case "session":
					req.Header.Del("Authorization")
					req.Header.Set("Cookie", "eshu_session=sess_123")
				case "junk":
					req.Header.Del("Authorization")
					req.Header.Set("Cookie", "tracking=abc")
				case "none":
					req.Header.Del("Authorization")
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}
			for _, class := range []string{"foreign", "session"} {
				before := core.hits
				rec := serve(class)
				if core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s: %d %q with core hits %d->%d, want the explicit relay", class, rec.Code, rec.Body.String(), before, core.hits)
				}
			}
			for _, class := range []string{"junk", "none"} {
				before := core.hits
				rec := serve(class)
				if rec.Code != http.StatusUnauthorized || core.hits != before {
					t.Errorf("%s: %d with core hits %d->%d, want the standing 401 and no core contact", class, rec.Code, before, core.hits)
				}
			}
			if got := library.calls.Load(); got != 0 {
				t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
			}
		})
	}
}

// TestRepositoriesL4OnUsesNoDefaultClient pins the full
// runtime zero-core claim per flipped route on the real seeded
// library serve. Not parallel: it swaps http.DefaultTransport.
func TestRepositoriesL4OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range repositoriesL4ZeroRoutes {
		seed := repositoriesContentBSeed()
		library := repositoriesMuxOver(t, repositoriesFakeDB(t, seed))
		_, handler, core, counter := repositoriesL1Server(t, library, true)

		recorder := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodGet, tc.path)
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: = %d %q, want the local handler 200", tc.route, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", tc.route, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
		}
		counter.AssertZero(t, "repositories l4 "+tc.route+" real-library serve")
		switch tc.route {
		case "content", "stats":
			// Non-vacuous: the served bytes carry the
			// content bytes (content) or the content-store
			// counts (stats) with the graph-resolved
			// selector behind them, and the graph legs emit
			// the neo4j span.
			var wants []string
			if tc.route == "content" {
				wants = []string{`"content":"package api`, `"ref":"` + repositoriesContentCurSHA + `"`}
			} else {
				wants = []string{`"file_count":`, `"source_backend":"content_store"`}
			}
			for _, want := range wants {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("%s body lacks %s, the graph/PG rows never reached the bytes: %.500q", tc.route, want, rec.Body.String())
				}
			}
			found := false
			for _, span := range recorder.Snapshot() {
				if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: no %s neo4j span in %v, want the local graph read", tc.route, graphread.ImpactSpanName, recorder.Snapshot())
			}
		default:
			// Coverage reads the content store first and
			// never touches the graph when it is
			// available; the local evidence is the
			// dispatched PG statement on this very serve
			// plus the non-vacuous bytes.
			seed.mu.Lock()
			stmts := strings.Join(seed.stmts, "\n")
			seed.mu.Unlock()
			if !strings.Contains(stmts, "SELECT count(*) FROM content_files") {
				t.Errorf("coverage issued no content coverage PG read on its own serve; issued:\n%s", stmts)
			}
			for _, want := range []string{`"server_content_available":true`, `"entity_count":7`} {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("coverage body lacks %s: %.400q", want, rec.Body.String())
				}
			}
			for _, span := range recorder.Snapshot() {
				if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
					t.Errorf("coverage emitted a neo4j span %v, want no graph contact while content is available", span)
				}
			}
		}
	}
}

// TestRepositoriesL4ReadinessGates pins the seam split: every
// L4 route needs BOTH stores, so each flipped spelling stops
// on the not-configured 503 while the graph is unready or
// while the reader is unready (library untouched, zero core).
// The trailing-slash twins ride their explicit registrations
// to the library's 404, exactly as core answers them today.
func TestRepositoriesL4ReadinessGates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		target     string
		graph      bool
		db         bool
		wantStatus int
		wantBody   string
	}{
		{"content graph unready", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"content db unready", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"content both ready", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", true, true, http.StatusOK, ""},
		{"content slash graph unready", "/api/v0/repositories/repo-current/content/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"content slash db unready", "/api/v0/repositories/repo-current/content/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"content slash both ready", "/api/v0/repositories/repo-current/content/", true, true, http.StatusNotFound, "404 page not found"},
		{"coverage graph unready", "/api/v0/repositories/repo-current/coverage", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"coverage db unready", "/api/v0/repositories/repo-current/coverage", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"coverage both ready", "/api/v0/repositories/repo-current/coverage", true, true, http.StatusOK, ""},
		{"coverage slash graph unready", "/api/v0/repositories/repo-current/coverage/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"coverage slash db unready", "/api/v0/repositories/repo-current/coverage/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"coverage slash both ready", "/api/v0/repositories/repo-current/coverage/", true, true, http.StatusNotFound, "404 page not found"},
		{"stats graph unready", "/api/v0/repositories/repo-current/stats", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"stats db unready", "/api/v0/repositories/repo-current/stats", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"stats both ready", "/api/v0/repositories/repo-current/stats", true, true, http.StatusOK, ""},
		{"stats slash graph unready", "/api/v0/repositories/repo-current/stats/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"stats slash db unready", "/api/v0/repositories/repo-current/stats/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"stats slash both ready", "/api/v0/repositories/repo-current/stats/", true, true, http.StatusNotFound, "404 page not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesContentBMux(t, repositoriesContentBSeed())}
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			t.Cleanup(upstream.Close)
			srv := NewServer(upstream.URL, skeletonTestKey).
				WithRepositoriesCompute(true).WithRepositoriesLibrary(library).
				WithRepositoriesGraphReady(tc.graph).WithRepositoriesDBReady(tc.db)
			counter := InstallCoreCallCounter(srv)
			rec := serveRepositoriesIdentical(srv.Handler(DefaultV0Sunset), tc.target, "")
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("got %d %q, want %d containing %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantBody)
			}
			if tc.wantStatus == http.StatusServiceUnavailable {
				if got := library.calls.Load(); got != 0 {
					t.Errorf("library calls = %d, want 0 while a store is unready", got)
				}
			} else if got := library.calls.Load(); got != 1 {
				t.Errorf("library calls = %d, want 1: readiness passed to the library", got)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "repositories l4 readiness "+tc.name)
		})
	}
}

// TestRepositoriesL4DeadDBShapes proves the L4 routes answer
// through the local lane over the dead DB (never a mux 404,
// never core). Content and coverage fail at their first PG
// touchpoint with their fixed 500s — a failed content read
// answers the error status, never the graph fallback (the
// fallback runs only when the content store is absent, which
// the seam 503s before the lane is reached). Stats is the
// shaped exception the pin dictates: a failed coverage read
// degrades to the 200 partial with the closed last_error
// vocabulary. Backend text never leaks.
func TestRepositoriesL4DeadDBShapes(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesDeadDB(t)), true)
	// The graph legs succeed over the shaped fake, so the dead
	// DB surfaces at the first PG touchpoint: the file read on
	// content, the coverage aggregate on coverage and stats,
	// and the catalog match on a non-canonical selector.
	for _, tc := range []struct {
		route   string
		target  string
		status  int
		wantMsg string
	}{
		{"content read", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", http.StatusInternalServerError, "repository file content read failed"},
		{"content catalog match", "/api/v0/repositories/payments/content?path=cmd/api/main.go", http.StatusInternalServerError, "repository selector lookup failed"},
		{"coverage read", "/api/v0/repositories/repo-current/coverage", http.StatusInternalServerError, "repository coverage query failed"},
		{"coverage catalog match", "/api/v0/repositories/payments/coverage", http.StatusInternalServerError, "repository selector lookup failed"},
		{"stats read degrades", "/api/v0/repositories/repo-current/stats", http.StatusOK, "content store coverage read failed"},
		{"stats catalog match", "/api/v0/repositories/payments/stats", http.StatusInternalServerError, "repository selector lookup failed"},
	} {
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want %d containing %q", tc.route, rec.Code, rec.Body.String(), tc.status, tc.wantMsg)
		}
		for _, leaked := range []string{"127.0.0.1", "parity", "password", "dial", "connect"} {
			if strings.Contains(rec.Body.String(), leaked) {
				t.Errorf("%s body leaks backend text %q: %q", tc.route, leaked, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l4 dead-DB shapes")
}

// TestRepositoriesL4FailureAttribution proves each failing L4
// read stage answers its own fixed message with zero core
// contact. Backend text never leaks: no body carries the
// forced-failure marker. The coverage fallback is the pin's
// decision, not an error: it runs only when the content store
// is ABSENT (nil Content, which the seam 503s before the lane
// is reached). A failed content read answers the fixed 500
// ("repository coverage query failed") with zero graph
// statements, never the fallback; only a failed graph read
// would 500 from the graph arm.
func TestRepositoriesL4FailureAttribution(t *testing.T) {
	t.Parallel()

	const marker = "repositories-l4-forced-read-failure"
	failSeed := func(frag string) *repositoriesPGSeed {
		seed := repositoriesContentBSeed()
		seed.fail = map[string]error{frag: errors.New(marker)}
		return seed
	}
	for _, tc := range []struct {
		route   string
		seed    *repositoriesPGSeed
		target  string
		status  int
		wantMsg string
	}{
		{"content read", failSeed("AND relative_path = $2"), "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", http.StatusInternalServerError, "repository file content read failed"},
		{"content ref validation", failSeed("FROM repository_refs"), "/api/v0/repositories/repo-current/content?path=cmd/api/main.go&ref=" + repositoriesContentStaleName, http.StatusInternalServerError, "repository content ref validation failed"},
		{"content catalog match", failSeed("local_path' = $1"), "/api/v0/repositories/payments/content?path=cmd/api/main.go", http.StatusInternalServerError, "repository selector lookup failed"},
		{"coverage catalog match", failSeed("local_path' = $1"), "/api/v0/repositories/payments/coverage", http.StatusInternalServerError, "repository selector lookup failed"},
		{"stats read degrades", failSeed("SELECT count(*) FROM content_files"), "/api/v0/repositories/repo-current/stats", http.StatusOK, "content store coverage read failed"},
		{"stats catalog match", failSeed("local_path' = $1"), "/api/v0/repositories/payments/stats", http.StatusInternalServerError, "repository selector lookup failed"},
	} {
		_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesFakeDB(t, tc.seed)), true)
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want %d containing %q", tc.route, rec.Code, rec.Body.String(), tc.status, tc.wantMsg)
		}
		if strings.Contains(rec.Body.String(), marker) {
			t.Errorf("%s body leaks backend text: %q", tc.route, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
		}
		counter.AssertZero(t, "repositories l4 failure attribution "+tc.route)
	}
}

// TestRepositoriesCoverageReadErrorParity pins the pin's
// error-over-fallback decision in parity across all three
// legs: with the content coverage read forced to fail, the
// local leg answers the 500 "repository coverage query
// failed" — never the graph fallback. The fallback runs only
// when the content store is absent (nil Content), which the
// dest seam 503s before the lane is reached; the nil-store
// shape is pinned directly against the library below, without
// a lane claim. The standalone leg proves the bytes and the
// OFF-forward leg proves the forward carries them.
func TestRepositoriesCoverageReadErrorParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesContentBSeed()
	seed.fail = map[string]error{"SELECT count(*) FROM content_files": errors.New("repositories-l4-forced-read-failure")}
	runRepositoriesDualDifferentialWithSeed(t, "repositories-coverage-read-error",
		[]repositoriesParityInput{
			{"read error", "/api/v0/repositories/repo-current/coverage", ""},
			{"read error envelope", "/api/v0/repositories/repo-current/coverage", EnvelopeMIME},
		}, seed)

	rec := serveRepositoriesIdentical(mustRepositoriesContentBFallbackHandler(t, seed),
		"/api/v0/repositories/repo-current/coverage", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "repository coverage query failed") {
		t.Errorf("coverage read error = %d %q, want the 500 shape, never the fallback", rec.Code, rec.Body.String())
	}
}

// TestRepositoriesCoverageNilStoreFallback pins the
// content-absent graph fallback directly against the pinned
// library mux (nil DB, live graph fake): without a content
// store the coverage leg reads the 2 s-bounded graph stats and
// serves the 200 with graph numbers and the closed
// "content store not available" last_error. The dest lane
// never routes here — the seam answers the local 503 while
// the reader is unready — so this is a pin-behavior record,
// not a lane claim: the local leg uses the graph only when
// the store is absent, errors otherwise.
func TestRepositoriesCoverageNilStoreFallback(t *testing.T) {
	t.Parallel()
	// The graph-stats arm serves the seed-wired counts on
	// their own file_count/entity_count keys — not the base
	// row, which carries neither key and would read as zeros.
	seed := repositoriesContentBSeed()
	fake := repositoriesContentGraph(t)
	fake.setGraphCoverageFromSeed(seed)
	mux := repositoriesNilDBMux(t, fake)
	rec := serveRepositoriesIdentical(mux, "/api/v0/repositories/repo-current/coverage", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("nil-store coverage = %d %q, want the fallback 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"graph_available":true`, `"server_content_available":false`,
		`"last_error":"content store not available"`,
		`"graph_file_count":` + itoa(len(seed.files["repo-current"])),
		`"graph_entity_count":7`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("nil-store coverage lacks %s: %.500q", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), "graph coverage stats skipped") {
		t.Errorf("nil-store coverage carries the content-first message: %.500q", rec.Body.String())
	}
}
