// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-cypher flag-gated local compute (satellite
// eshu-hq/eshu-api#376, epic #69): the dark lane for POST
// /api/v0/code/cypher on the flow-lane precedent
// (api/code_flow_taint_path_compute.go). The route keeps its W6d
// wave entry (api/code_cypher_wave.go) and the
// registerCodeCypherWave loop; only the terminal behind the
// untouched wave gate changes, through codeCypherWaveTerminal
// (api/code_cypher_wave.go), and only for cypher — visualize
// keeps its terminated forward until #398 lands its own lane.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeCypherTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-cypher local core
// (api/code_cypher_local.go): the pinned coreserve cypher mount
// (MountCodeCypher over an already-opened GraphQuery, built by
// buildCodeCypherHandler below — lane code never opens drivers)
// answers in-process with zero core-origin HTTP calls. Byte parity
// comes from running core code: this lane owns no Cypher gate and
// no handler bytes. The read-only gate (mutation-keyword
// rejection, terminal LIMIT injection, statement timeout, row cap)
// lives in the upstream handler the mount registers, so a CREATE
// body gets exactly the refusal the direct mount writes, pinned by
// TestCodeCypherWriteRejectedParity.
//
// Named divergences are the flow pilot's, pinned by tests: the
// slash twin gets the library mux's 404, as core's own mux answers
// it; the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.

// CodeCypherComputeEnvVar is the cypher compute flag, declared once
// in the canonical 24-lane registry (api/code_stores_compute.go).
// Read once at boot by cmd/eshu-api; unset or any other value keeps
// the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.

// codeCypherComputePath is the route path the W6d wave carries
// for the cypher lane. The api tests spell the same path; the
// wave table is the frozen source.
const codeCypherComputePath = "/api/v0/code/cypher"

// codeCypherBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const codeCypherBudgetMessage = "eshu-api: the code-cypher compute library did not answer within the request budget; retry"

// CodeCypherRequestBudget bounds one local cypher library call end
// to end; it is the shared code-cypher local budget
// (api/code_cypher_local.go).
const CodeCypherRequestBudget = codeCypherLocalBudget

// CodeCypherComputeEnabled reports whether the cypher compute
// flag is on for this process. Default off.
func CodeCypherComputeEnabled(getenv func(string) string) bool {
	return codeCypherComputeEnabled(getenv, CodeCypherComputeEnvVar)
}

// WithCodeCypherCompute switches the cypher compute flag on this
// server and returns the server for chaining. Default (zero value)
// is off: the core forward, byte for byte.
func (s *Server) WithCodeCypherCompute(on bool) *Server {
	s.codeCypherCompute = on
	return s
}

// WithCodeCypherHandler attaches h as the flag-ON local handler
// (the coreserve cypher mount buildCodeCypherHandler built over
// the already-opened graph) and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the dest
// local 503 and never forward. Pass a nil interface, never a
// typed-nil handler.
func (s *Server) WithCodeCypherHandler(h http.Handler) *Server {
	s.codeCypherHandler = h
	return s
}

// buildCodeCypherHandler builds the flag-ON cypher library mux
// over the already-opened graph reader: exactly the mount the
// boot attaches (coreserve MountCodeCypher over CodeCypherDeps).
// The profile stays zero-valued so the mount defaults it to
// production, as the scan pins. A nil graph is refused — the
// upstream handler dereferences the reader, so mounting nil would
// move the failure into request time. Lane code never opens
// drivers: the graph arrives opened (see the shared code-stores
// base that boots it).
func buildCodeCypherHandler(graph coreserve.GraphQuery) (http.Handler, error) {
	if graph == nil {
		return nil, errors.New("eshu-api: code-cypher compute needs an opened graph reader")
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCypher(mux, coreserve.CodeCypherDeps{Neo4j: graph}); err != nil {
		return nil, err
	}
	return mux, nil
}

// serveCodeCypherRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeCypherRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeCypherCompute {
		s.serveCodeCypherLocal(w, r)
		return
	}
	s.serveCodeCypherTerminated(w, r)
}

// serveCodeCypherLocal terminates one shared-key cypher POST
// locally with zero core contact.
func (s *Server) serveCodeCypherLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeCypherLocalAs(w, r, true)
}

// serveCodeCypherLocalAs is the cypher spelling of the shared
// code-cypher local core (api/code_cypher_local.go), kept as the
// test seam the deny branch drives.
func (s *Server) serveCodeCypherLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeCypherLocalCore(w, r, allScopes, s.codeCypherHandler,
		codeCypherBudgetMessage,
		"eshu-api: code-cypher compute is not configured")
}
