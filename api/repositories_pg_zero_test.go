// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L1 PG runtime zero-core + readiness proof
// (census docs/decisions/repositories-census.md L1): for every
// flipped route, flag ON answers the shared-key class locally
// with the transport tripwire and the core counter at zero and
// a graph store span as the local evidence, while foreign
// credential classes still relay explicitly and
// credential-less callers still get the standing 401 with zero
// core contact. Both routes are PG-legged, so dbReady=false
// answers the local 503 before the library is touched. Dead-DB
// and failure-injection shapes prove the handler failure
// stages answer locally with zero core contact. A DB-nil library
// mux is deliberately never built here: probed hermetically, it
// 500s on the freshness read and the full-list selection
// annotation, 404s an unmatched selector, and panics on a
// non-empty compact page (nil retirement reader) — but that
// configuration is unreachable in production, where the boot
// wires dbReady only for a probed pool and the seam 503s every
// PG leg otherwise (pinned below).

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestZeroCore_RepositoriesL1ListClaim is the static zero-core
// half for #257.
func TestZeroCore_RepositoriesL1ListClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories", Handler: "Server.serveRepositoriesListLocal", Credential: "shared-key"},
	})
}

// TestZeroCore_RepositoriesL1FreshnessClaim is the static
// zero-core half for #264.
func TestZeroCore_RepositoriesL1FreshnessClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/{repo_id}/freshness", Handler: "Server.serveRepositoriesFreshnessLocal", Credential: "shared-key"},
	})
}

// repositoriesL1ZeroRoutes is the runtime-proof table: one
// census-valid shared-key target per flipped route.
var repositoriesL1ZeroRoutes = []struct {
	route string
	path  string
}{
	{"list", "/api/v0/repositories"},
	{"freshness", "/api/v0/repositories/repo-current/freshness"},
}

// TestRepositoriesL1FlagOnRelayPreservation pins, per flipped
// route, that flag ON does not move the gate.
func TestRepositoriesL1FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range repositoriesL1ZeroRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesSeededMux(t, repositoriesL1Seed())}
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

// TestRepositoriesL1OnUsesNoDefaultClient pins the full runtime
// zero-core claim per flipped route on the real seeded library
// serve. Not parallel: it swaps http.DefaultTransport.
func TestRepositoriesL1OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range repositoriesL1ZeroRoutes {
		library := repositoriesSeededMux(t, repositoriesL1Seed())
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
		counter.AssertZero(t, "repositories l1 "+tc.route+" real-library serve")
		found := false
		for _, span := range recorder.Snapshot() {
			if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no %s neo4j span in %v, want the local graph read", tc.route, graphread.ImpactSpanName, recorder.Snapshot())
		}
	}
}

// TestRepositoriesL1DBReadyGate pins the seam split: both L1
// routes are PG-legged, so every flipped spelling stops on the
// not-configured 503 while dbReady is false (library untouched,
// zero core).
func TestRepositoriesL1DBReadyGate(t *testing.T) {
	t.Parallel()

	for _, target := range []string{
		"/api/v0/repositories",
		"/api/v0/repositories/",
		"/api/v0/repositories/repo-current/freshness",
		"/api/v0/repositories/repo-current/freshness/",
	} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesSeededMux(t, repositoriesL1Seed())}
			_, handler, core, counter := repositoriesL1Server(t, library, false)
			// dbReady deliberately false.
			rec := serveRepositoriesIdentical(handler, target, "")
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "repositories compute is not configured") {
				t.Errorf("got %d %q, want the not-configured 503", rec.Code, rec.Body.String())
			}
			if got := library.calls.Load(); got != 0 {
				t.Errorf("library calls = %d, want 0 while the reader is unready", got)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "repositories l1 db-ready gate "+target)
		})
	}
}

// repositoriesDeadDB opens a dead but non-nil DB: PG legs fail at
// once with the library's fixed store errors instead of panicking.
func repositoriesDeadDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://parity:parity@127.0.0.1:1/parity?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open dead DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestRepositoriesL1DeadDBShapes proves both routes answer
// through the local lane over the dead DB (never a mux 404,
// never core): the count and tombstone legs fail first with
// their fixed 500s, and a non-canonical selector fails the
// catalog read with the fixed lookup-failure 500.
func TestRepositoriesL1DeadDBShapes(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesDeadDB(t)), true)
	// The graph legs succeed over the shaped fake, so the dead
	// DB surfaces at the first PG touchpoint: the page
	// annotation on list, the tombstone on freshness, the
	// catalog on a non-canonical selector.
	for _, tc := range []struct {
		route   string
		target  string
		wantMsg string
	}{
		{"list", "/api/v0/repositories", "repository list selection annotation failed"},
		{"list compact", "/api/v0/repositories?projection=compact", "repository list retirement annotation failed"},
		{"freshness", "/api/v0/repositories/repo-current/freshness", "repository freshness read failed"},
		{"freshness catalog read", "/api/v0/repositories/payments/freshness", "repository selector lookup failed"},
	} {
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want the 500 %q", tc.route, rec.Code, rec.Body.String(), tc.wantMsg)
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
	counter.AssertZero(t, "repositories l1 dead-DB shapes")
}

// TestRepositoriesL1FailureAttribution proves each failing read
// stage answers its own fixed message with zero core contact:
// selection vs retirement annotation on the list legs, tombstone
// vs resolve on the freshness leg. Backend text never leaks: no
// body carries the forced-failure marker.
func TestRepositoriesL1FailureAttribution(t *testing.T) {
	t.Parallel()

	const marker = "repositories-l1-forced-read-failure"
	failSeed := func(frag string) *repositoriesPGSeed {
		seed := repositoriesL1Seed()
		seed.fail = map[string]error{frag: errors.New(marker)}
		return seed
	}
	for _, tc := range []struct {
		route   string
		seed    *repositoriesPGSeed
		target  string
		wantMsg string
	}{
		{"list selection", failSeed("repository_selection_observations"), "/api/v0/repositories", "repository list selection annotation failed"},
		{"list retirement", failSeed("repo_id = ANY"), "/api/v0/repositories?projection=compact", "repository list retirement annotation failed"},
		{"freshness tombstone", failSeed("repository_retirements"), "/api/v0/repositories/repo-current/freshness", "repository freshness read failed"},
		{"freshness resolve", failSeed("resolved.repo_id"), "/api/v0/repositories/repo-current/freshness", "repository freshness read failed"},
	} {
		_, handler, core, counter := repositoriesL1Server(t, repositoriesSeededMux(t, tc.seed), true)
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want the 500 %q", tc.route, rec.Code, rec.Body.String(), tc.wantMsg)
		}
		if strings.Contains(rec.Body.String(), marker) {
			t.Errorf("%s body leaks backend text: %q", tc.route, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
		}
		counter.AssertZero(t, "repositories l1 failure attribution "+tc.route)
	}
}
