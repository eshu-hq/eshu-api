// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

// Repositories flag-gated local compute (epic #69, repositories
// wave L0, census docs/decisions/repositories-census.md): the 10
// D4 repositories GETs keep their wave entries (api/d4_wave.go)
// and the D4 loop picks their terminals through d4FamilyTerminal
// (api/d4_family_terminal.go), behind the untouched d4ReadGate — the impact
// shape (api/impact_compute.go).
//
// Flag OFF (default) is byte-for-byte today's behavior: every
// terminal is serveD4Terminated, the core forward, and the
// library is never touched. Flag ON serves the shared-key class
// locally for the routes the later leaves flip: the pinned
// coreserve library mux (NewCoreServeMux over CoreServeDeps with
// the graphread QueryRunner as Graph, built by
// cmd/eshu-api/repositories_boot.go) answers in-process with zero
// core-origin HTTP calls — one extracted implementation, no fork
// of the handlers or their payloads (ADR-0002 section 2). ON
// never falls back to core on a flipped route: a missing library
// or an unready store answers the local 503, never the relay
// (ADR-0002 binary ownership). Each leaf flips only its named
// routes in the repositories switch; the routes still forwarding
// behind the same flag are untouched. L1 names the two PG legs
// (#257 list, #264 freshness), L2 the branches leg (#260), L3
// the three content-A legs, L4 the three content-B legs, L5 the
// mixed context leg (#262); the 503s the vehicle matrix pins
// are the local lane's answer on a flipped route, not routed
// behavior.
//
// Readiness splits by store class from the first vehicle: a
// graph-only route is handed to the mux iff the mux built and the
// graph source opened (WithRepositoriesGraphReady). PG-legged
// routes additionally require the db-ready gate
// (WithRepositoriesDBReady): the mux's DB is the probed
// repositories reader pool (internal/repositoriesread) when one
// is configured, nil otherwise, and a PG-legged route stops on
// the local 503 while the reader is unready. Graph-only routes
// never wait on the reader. GovernanceAudit stays nil in the
// repositories boot: the local lane appends no read-authz audit
// rows. Foreign credential classes still reach core through
// d4ReadGate, exactly as on every sibling lane; the census claim
// covers the shared-key class only. The trailing-slash spellings
// ride the same terminals and the library 404s them exactly as
// core does today (pinned by the differential parity suites).
//
// The catalog row shares the repositories family and library mux
// (graph QueryRunner + probed repositories reader pool), but flips
// behind its own independent ESHU_API_CATALOG_COMPUTE flag (issue
// #198, api/repositories_compute_catalog.go). Either flag may be on
// without flipping the other's routes.

// repositoriesLane holds the shared repositories and catalog compute
// state on Server (embedded so api/server.go stays under its 500-line
// cap). Zero value keeps both flags off (byte-identical core forwards).
type repositoriesLane struct {
	repositoriesCompute    bool
	catalogCompute         bool
	repositoriesLibrary    http.Handler
	repositoriesGraphReady bool
	repositoriesDBReady    bool
	repositoriesBudget     time.Duration
}

// RepositoriesComputeEnvVar is the repositories compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps
// the family on its core forwards. "1" or "true" (trimmed,
// case-insensitive) switches the flipped routes' shared-key
// class to local computation. It is deliberately not any other
// family's flag: rollback for the whole family is this one
// boolean, with no data migration.
const RepositoriesComputeEnvVar = "ESHU_API_REPOSITORIES_COMPUTE"

// RepositoriesRequestBudget bounds one local repositories library
// call end to end. It equals the relay dispatch timeout and stays
// under the server write timeout (45 s), the impact and
// supply-chain choice; each graph statement inside it carries its
// own 10 s bound (graphread ReadTimeout).
const RepositoriesRequestBudget = 30 * time.Second

// repositoriesBudgetRetryAfter is the Retry-After the expiry 503 carries.
const repositoriesBudgetRetryAfter = "1"

// repositoriesBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const repositoriesBudgetMessage = "eshu-api: the repositories compute library did not answer within the request budget; retry"

// repositoriesRequestBudget is the budget this server applies: the
// configured field, or RepositoriesRequestBudget when it is unset.
func (s *Server) repositoriesRequestBudget() time.Duration {
	if s.repositoriesBudget > 0 {
		return s.repositoriesBudget
	}
	return RepositoriesRequestBudget
}

// RepositoriesComputeEnabled reports whether the repositories compute
// flag is switched on for this process. Default off: today's
// behavior.
func RepositoriesComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(RepositoriesComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithRepositoriesCompute switches the repositories compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithRepositoriesCompute(on bool) *Server {
	s.repositoriesCompute = on
	return s
}

// WithRepositoriesLibrary attaches h as the flag-ON library handler
// for the flipped repositories routes and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls answer
// the local 503 and never forward. Tests attach fakes.
func (s *Server) WithRepositoriesLibrary(h http.Handler) *Server {
	s.repositoriesLibrary = h
	return s
}

// WithRepositoriesGraphReady reports whether the attached library mux
// was built over an opened graph source (CoreServeDeps.Graph), so
// the graph-legged flipped routes may be handed to it, and returns
// the server for chaining. Default (zero value) is not ready:
// flag-ON flipped calls answer the local 503 before the library is
// touched — handing the request to a mux whose Graph is nil
// would leak the library's fail-closed shape where every sibling
// lane answers the not-configured 503, and flag ON without graph
// config is the standing missing-piece path (local 503, never
// the relay).
func (s *Server) WithRepositoriesGraphReady(ready bool) *Server {
	s.repositoriesGraphReady = ready
	return s
}

// WithRepositoriesDBReady reports whether the attached library mux
// was built over a probed repositories reader pool
// (CoreServeDeps.DB), so the PG-legged flipped routes may be
// handed to it, and returns the server for chaining. Default
// (zero value) is not ready: flag-ON PG-legged calls answer the
// local 503 before the library is touched — handing them to a
// DB-nil mux would leak the library's fail-closed shape where
// every sibling lane answers the not-configured 503 — while
// graph-only routes keep serving from the same mux.
func (s *Server) WithRepositoriesDBReady(ready bool) *Server {
	s.repositoriesDBReady = ready
	return s
}

// repositoriesWaveTerminal picks the terminal for one repositories
// wave entry. Each leaf adds its flipped paths here behind the
// flag switch, one `case` per route (the arbiter rejected a single
// all-10 switch for the flip set). L1 flips the two PG legs
// (#257 list, #264 freshness), L2 the branches leg (#260), L3
// the three content-A legs (#258 by-language, #259
// language-inventory, #267 tree), L4 the three content-B legs
// (#261 content, #263 coverage, #265 stats), L5 the mixed
// context leg (#262 context); the story row is not in this picker
// (it flips behind its own storyReadGate in L6). The catalog row
// (#198) dispatches to serveRepositoriesCatalogRouted, which
// switches strictly on s.catalogCompute (never s.repositoriesCompute),
// while all ten /api/v0/repositories/* cases switch strictly on
// s.repositoriesCompute.
func (s *Server) repositoriesWaveTerminal(entry d4Route) http.HandlerFunc {
	switch entry.Path {
	case repositoriesCatalogPath:
		return s.serveRepositoriesCatalogRouted
	case repositoriesListPath:
		return s.serveRepositoriesListRouted
	case repositoriesFreshnessPath:
		return s.serveRepositoriesFreshnessRouted
	case repositoriesBranchesPath:
		return s.serveRepositoriesBranchesRouted
	case repositoriesByLanguagePath:
		return s.serveRepositoriesByLanguageRouted
	case repositoriesLanguageInventoryPath:
		return s.serveRepositoriesLanguageInventoryRouted
	case repositoriesTreePath:
		return s.serveRepositoriesTreeRouted
	case repositoriesContentPath:
		return s.serveRepositoriesContentRouted
	case repositoriesCoveragePath:
		return s.serveRepositoriesCoverageRouted
	case repositoriesStatsPath:
		return s.serveRepositoriesStatsRouted
	case repositoriesContextPath:
		return s.serveRepositoriesContextRouted
	default:
		return s.serveD4Terminated
	}
}

// serveRepositoriesLocalAs is the testable core of the local
// repositories lane; allScopes is the resolved caller scope (always
// true behind the wave gate today) and needsDB splits the PG-legged
// routes from the graph-only ones.
func (s *Server) serveRepositoriesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, needsDB bool) {
	s.serveRepositoriesLaneLocalAs(w, r, allScopes, needsDB, "repositories")
}

// serveRepositoriesLaneLocalAs runs one local serve over the shared
// repositories library mux for the named lane ("repositories" or
// "catalog"). Order mirrors serveD4TerminatedAs and
// serveImpactLocalAs: unconfigured origin, family authorizer,
// then the library under the request budget — reached only when
// the boot reported the graph ready, and on a PG-legged route
// only when it also reported the repositories reader ready. The
// dispatch outcome is filed from the answer actually written.
func (s *Server) serveRepositoriesLaneLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, needsDB bool, lane string) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeD4SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d4FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.repositoriesLibrary
	if library == nil || !s.repositoriesGraphReady || (needsDB && !s.repositoriesDBReady) {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: "+lane+" compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.repositoriesRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead
		// of filing local_ok on an implicit empty 200 — the
		// supply-chain lane's expiry shape, through the status
		// writer so the dispatch outcome files from the real
		// answer.
		sw.Header().Set("Retry-After", repositoriesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, repositoriesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
