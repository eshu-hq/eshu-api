// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"os"
	"strings"
)

// Dead-code flag-gated local compute (satellite
// eshu-hq/eshu-api#377, epic #69): the first lane of the dead-code
// census. The scan route keeps its wave entry
// (api/dead_code_wave.go) and the registerDeadCodeWave loop; only
// the terminal behind the untouched wave gate changes, through
// deadCodeWaveTerminal (api/dead_code_wave_terminal.go), and only
// for the scan route — cross-repo (#378) stays on the core
// forward until its own lane lands; investigate (#379) has its
// own flag switch (serveDeadCodeInvestigateRouted).
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveDeadCodeTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-stores core (api/code_local.go):
// the pinned coreserve
// scan mount (MountCodeDeadCode over NewCodeContentReader, built
// by the boot over the opened content pool) answers in-process
// with zero core-origin HTTP calls. Byte parity comes from running
// core code: this lane owns no SQL and no handler bytes.
//
// Named divergences, pinned by tests and recorded in the census:
// only the corpus-wide scan and canonical selectors resolve
// without a catalog (Neo4j is nil in the lane deps, so a
// name/slug selector answers core's 400 where prod answers 200);
// the slash twin gets the library mux's 404, as core's own mux
// answers it; the 30 s budget answers the retryable 503 when the
// library returns without writing after expiry.

// DeadCodeComputeEnvVar is the dead-code scan compute flag. It
// aliases CodeDeadCodeComputeEnvVar (api/code_stores_compute.go),
// the canonical literal the shared-stores any-gate reads, so the
// lane and the opener can never diverge. Read once at boot by
// cmd/eshu-api; unset or any other value keeps the route on its
// core forward. "1" or "true" (trimmed, case-insensitive)
// switches the shared-key class to local computation. Rollback is
// this one boolean.
const DeadCodeComputeEnvVar = CodeDeadCodeComputeEnvVar

// deadCodeComputePath is the route path the wave carries for this
// lane. The api tests spell the same path through deadCodeScanPath;
// the wave table is the frozen source.
const deadCodeComputePath = "/api/v0/code/dead-code"

// deadCodeLocalBudget is the dead-code alias of the enforced shared
// budget (codeFlowLocalBudget, api/code_flow_local.go): the shared
// code-stores local core (api/code_local.go) enforces the bound, so
// this alias keeps the logged request budget from diverging. It
// equals the relay dispatch timeout and stays under the server
// write timeout (45 s).
const deadCodeLocalBudget = codeFlowLocalBudget

// deadCodeLocalBudgetRetryAfter is the Retry-After the expiry 503
// carries, aliased to the enforced shared value for the same reason.
const deadCodeLocalBudgetRetryAfter = codeFlowLocalBudgetRetryAfter

// DeadCodeRequestBudget bounds one flag-ON dead-code library call;
// it is the dead-code local budget above, transitively the enforced
// shared bound.
const DeadCodeRequestBudget = deadCodeLocalBudget

// deadCodeBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const deadCodeBudgetMessage = "eshu-api: the dead-code compute library did not answer within the request budget; retry"

// deadCodeUnconfiguredMessage is the fixed dest local 503 body for
// the unconfigured lane: flag ON with no handler mounted answers
// it and never forwards.
const deadCodeUnconfiguredMessage = "eshu-api: dead-code compute is not configured"

// DeadCodeComputeEnabled reports whether the dead-code compute flag
// is on for this process. Default off.
func DeadCodeComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(DeadCodeComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithDeadCodeCompute switches the dead-code compute flag on this
// server and returns the server for chaining. Default (zero value)
// is off: the core forward, byte for byte.
func (s *Server) WithDeadCodeCompute(on bool) *Server {
	s.deadCodeCompute = on
	return s
}

// WithDeadCodeHandler attaches h as the flag-ON local handler (the
// coreserve dead-code mount the boot built over the content pool)
// and returns the server for chaining. A nil h is the unconfigured
// lane: flag-ON calls answer the dest local 503 and never forward.
// Pass a nil interface, never a typed-nil handler.
func (s *Server) WithDeadCodeHandler(h http.Handler) *Server {
	s.deadCodeHandler = h
	return s
}

// serveDeadCodeRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveDeadCodeRouted(w http.ResponseWriter, r *http.Request) {
	if s.deadCodeCompute {
		s.serveDeadCodeLocal(w, r)
		return
	}
	s.serveDeadCodeTerminated(w, r)
}

// serveDeadCodeLocal terminates one shared-key dead-code scan POST
// locally with zero core contact. allScopes is always true behind
// the wave gate today.
func (s *Server) serveDeadCodeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveDeadCodeLocalAs(w, r, true)
}

// serveDeadCodeLocalAs is the testable core of the scan local lane;
// allScopes is the resolved caller scope (always true behind the
// wave gate today), kept as the seam the deny branch drives. It is
// the dead-code spelling of the shared code-stores local core
// (api/code_local.go): the lane supplies its handler, its family
// authorizer, its deny message, and its two fixed messages, and the
// shared core owns origin, budget, principal, and outcome filing.
// ON never falls back to core (ADR-0002 binary ownership): a
// missing handler answers the dest local 503 naming the
// unconfigured message, and a handler mounted over a failing store
// answers core's own fixed-message error.
func (s *Server) serveDeadCodeLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.deadCodeHandler,
		authorizeDeadCodeSharedKey, deadCodeFamilyDenyMessage,
		deadCodeBudgetMessage, deadCodeUnconfiguredMessage)
}
