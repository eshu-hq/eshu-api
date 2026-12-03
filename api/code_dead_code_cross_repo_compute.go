// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"os"
	"strings"
)

// Dead-code flag-gated local compute (satellite
// eshu-hq/eshu-api#378, epic #69): the cross-repo lane of the
// dead-code census. The cross-repo route keeps its wave entry
// (api/dead_code_wave.go) and the registerDeadCodeWave loop; only
// the terminal behind the untouched wave gate changes, through
// deadCodeWaveTerminal (api/dead_code_wave_terminal.go): each of
// scan (#377), cross-repo (#378), and investigate (#379) takes its
// own flag switch behind the untouched gate, and only the
// cross-repo terminal lives in this file.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveDeadCodeTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-stores local core
// (api/code_local.go): the pinned coreserve cross-repo mount
// (MountCodeDeadCodeCrossRepo over NewCodeContentReader, built by
// the boot over the opened content pool) answers in-process with
// zero core-origin HTTP calls. Byte parity comes from running core
// code: this lane owns no SQL and no handler bytes.
//
// Named divergences, pinned by tests and recorded in the census:
// only the canonical producer selector resolves without a catalog
// (Neo4j is nil in the lane deps, so a name/slug producer or
// consumer selector answers core's selector-lookup 500 where prod
// answers 200); the slash twin gets the library mux's 404, as
// core's own mux answers it; the 30 s budget answers the retryable
// 503 when the library returns without writing after expiry.
//
// Non-disclosure: the deny branch answers the documented family
// 403 before touching the handler, with zero statements, so no
// ungranted-consumer evidence can reach the denied answer — the
// deny tests pin byte-identical 403s across store states.

// DeadCodeCrossRepoComputeEnvVar is the dead-code cross-repo
// compute flag. It aliases CodeDeadCodeCrossRepoComputeEnvVar
// (api/code_stores_compute.go), the canonical literal the
// shared-stores any-gate reads, so the lane and the opener can
// never diverge. Read once at boot by cmd/eshu-api; unset or any
// other value keeps the route on its core forward. "1" or "true"
// (trimmed, case-insensitive) switches the shared-key class to
// local computation. Rollback is this one boolean.
const DeadCodeCrossRepoComputeEnvVar = CodeDeadCodeCrossRepoComputeEnvVar

// deadCodeCrossRepoComputePath is the route path the wave carries
// for this lane. The api tests spell the same path through
// deadCodeCrossRepoPath; the wave table is the frozen source.
const deadCodeCrossRepoComputePath = "/api/v0/code/dead-code/cross-repo"

// deadCodeCrossRepoLocalBudgetRetryAfter is the Retry-After the
// expiry 503 carries, aliased to the enforced shared value the
// shared core (api/code_local.go) writes, so the test pin cannot
// diverge from the enforced bound.
const deadCodeCrossRepoLocalBudgetRetryAfter = codeFlowLocalBudgetRetryAfter

// DeadCodeCrossRepoRequestBudget bounds one flag-ON cross-repo
// library call; it is the dead-code local budget
// (api/code_dead_code_compute.go), transitively the enforced
// shared bound.
const DeadCodeCrossRepoRequestBudget = deadCodeLocalBudget

// deadCodeCrossRepoBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const deadCodeCrossRepoBudgetMessage = "eshu-api: the dead-code cross-repo compute library did not answer within the request budget; retry"

// deadCodeCrossRepoUnconfiguredMessage is the fixed dest local 503
// body for the unconfigured lane: flag ON with no handler mounted
// answers it and never forwards.
const deadCodeCrossRepoUnconfiguredMessage = "eshu-api: dead-code cross-repo compute is not configured"

// DeadCodeCrossRepoComputeEnabled reports whether the cross-repo
// compute flag is on for this process. Default off.
func DeadCodeCrossRepoComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(DeadCodeCrossRepoComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithDeadCodeCrossRepoCompute switches the cross-repo compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithDeadCodeCrossRepoCompute(on bool) *Server {
	s.deadCodeCrossRepoCompute = on
	return s
}

// WithDeadCodeCrossRepoHandler attaches h as the flag-ON local
// handler (the coreserve cross-repo mount the boot built over the
// content pool) and returns the server for chaining. A nil h is
// the unconfigured lane: flag-ON calls answer the dest local 503
// and never forward. Pass a nil interface, never a typed-nil
// handler.
func (s *Server) WithDeadCodeCrossRepoHandler(h http.Handler) *Server {
	s.deadCodeCrossRepoHandler = h
	return s
}

// serveDeadCodeCrossRepoRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. Each of scan,
// cross-repo, and investigate takes its own flag switch behind
// the untouched gate. The two branches stay textually separate so
// the census can certify the ON lane core-free while the OFF lane
// keeps its documented forward.
func (s *Server) serveDeadCodeCrossRepoRouted(w http.ResponseWriter, r *http.Request) {
	if s.deadCodeCrossRepoCompute {
		s.serveDeadCodeCrossRepoLocal(w, r)
		return
	}
	s.serveDeadCodeTerminated(w, r)
}

// serveDeadCodeCrossRepoLocal terminates one shared-key cross-repo
// POST locally with zero core contact.
func (s *Server) serveDeadCodeCrossRepoLocal(w http.ResponseWriter, r *http.Request) {
	s.serveDeadCodeCrossRepoLocalAs(w, r, true)
}

// serveDeadCodeCrossRepoLocalAs is the testable core of the
// cross-repo local lane; allScopes is the resolved caller scope
// (always true behind the wave gate today), kept as the seam the
// deny branch drives. It is the dead-code spelling of the shared
// code-stores local core (api/code_local.go): the lane supplies
// its handler, its family authorizer, its deny message, and its
// two fixed messages, and the shared core owns origin, budget,
// principal, and outcome filing. ON never falls back to core
// (ADR-0002 binary ownership): a missing handler answers the dest
// local 503 naming the unconfigured message, and a handler mounted
// over a failing store answers core's own fixed-message error.
func (s *Server) serveDeadCodeCrossRepoLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.deadCodeCrossRepoHandler,
		authorizeDeadCodeSharedKey, deadCodeFamilyDenyMessage,
		deadCodeCrossRepoBudgetMessage, deadCodeCrossRepoUnconfiguredMessage)
}
