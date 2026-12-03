// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-language-query flag-gated local compute (satellite
// eshu-hq/eshu-api#388, epic #69): the language leg of the code
// census, on the pattern the code-flow lanes proved
// (api/code_flow_taint_path_compute.go). The route keeps its W6c
// wave entry (api/code_language_wave.go) and the registerCodeLanguageWave
// loop; only the terminal behind the untouched wave gate changes,
// through serveCodeLanguageQueryRouted below.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeLanguageTerminated, the core forward, and
// the handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-stores local core
// (api/code_local.go serveCodeStoresLocalAs): the pinned coreserve
// language-query
// mount (MountLanguageQuery over NewCodeContentReader) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes.
//
// The mount carries Neo4j nil and an empty Profile. The nil graph
// keeps the graphless fallbacks (content-index reads and core's own
// "requires a graph backend" 501) as the named divergence; the
// empty Profile passes through untouched because the handler
// normalizes it itself — the mount deliberately does not default
// the profile, unlike the codequery code-flow mounts. Logger is the
// boot *slog.Logger and Instruments the telemetry instruments; both
// nil-tolerated by core. Content comes from the boot-owned pool
// (the shared code-stores base opens and probes it); this lane
// never opens drivers, pools, or backends.
//
// Named divergences are the flow pilot's, pinned by tests: only
// canonical repository ids resolve (a name/slug selector answers
// core's 400 where prod answers 200); graph-backed entity types
// answer core's 501; the slash twin gets the library mux's 404; the
// 30 s budget answers the retryable 503 when the library returns
// without writing after expiry.

// The flag literal lives canonically as
// CodeLanguageQueryComputeEnvVar in api/code_stores_compute.go
// (shared satellite base): unset or any other value keeps the
// route on its core forward, "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation, and rollback is this one boolean.

// CodeLanguageQueryRequestBudget bounds one local language-query
// library call end to end; it is the shared code-flow local
// budget (api/code_flow_local.go).
const CodeLanguageQueryRequestBudget = codeFlowLocalBudget

// codeLanguageQueryBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeLanguageQueryBudgetMessage = "eshu-api: the code-language-query compute library did not answer within the request budget; retry"

// codeLanguageQueryUnconfiguredMessage is the fixed dest local 503
// message for the configured-never lane.
const codeLanguageQueryUnconfiguredMessage = "eshu-api: code-language-query compute is not configured"

// CodeLanguageQueryComputeEnabled reports whether the
// language-query compute flag is on for this process. Default off.
func CodeLanguageQueryComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeLanguageQueryComputeEnvVar)
}

// WithCodeLanguageQueryCompute switches the language-query compute
// flag on this server and returns the server for chaining.
// Default (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeLanguageQueryCompute(on bool) *Server {
	s.codeLanguageQueryCompute = on
	return s
}

// WithCodeLanguageQueryHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the content
// reader pool) and returns the server for chaining. A nil h is
// the unconfigured lane: flag-ON calls answer the dest local 503
// and never forward. Pass a nil interface, never a typed-nil
// handler.
func (s *Server) WithCodeLanguageQueryHandler(h http.Handler) *Server {
	s.codeLanguageQueryHandler = h
	return s
}

// buildCodeLanguageQueryHandler mounts the pinned coreserve
// language-query mount over the already-opened content pool: the
// handler the boot attaches behind the flag-ON lane. contentDB is
// the boot-owned pool; logger and instruments are the boot's
// operator logger and telemetry instruments (both nil-tolerated by
// core). This function opens no drivers, pools, or backends. A nil
// contentDB mounts the staying fail-closed lane: flag-ON calls
// answer core's own unavailable shape and never forward. Boot
// integration (pool open, probe, telemetry) lands separately via
// the shared code-stores base.
//
// The mount cannot fail: MountLanguageQuery reports an error only
// for a nil mux (pinned coreserve v0.8.0,
// core internal/query/language/query_mount.go), and the mux above
// is freshly made. TestMountLanguageQueryNilMuxContract pins that
// contract hermetically. There is no error leg to false-green on,
// so the build returns the handler directly.
func buildCodeLanguageQueryHandler(contentDB *sql.DB, logger *slog.Logger, instruments *coreserve.Instruments) http.Handler {
	mux := http.NewServeMux()
	_ = coreserve.MountLanguageQuery(mux, coreserve.LanguageQueryDeps{
		Content:     coreserve.NewCodeContentReader(contentDB, instruments),
		Logger:      logger,
		Instruments: instruments,
	})
	return mux
}

// serveCodeLanguageQueryRouted is the flag switch: OFF serves
// the core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveCodeLanguageQueryRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeLanguageQueryCompute {
		s.serveCodeLanguageQueryLocal(w, r)
		return
	}
	s.serveCodeLanguageTerminated(w, r)
}

// serveCodeLanguageQueryLocal terminates one shared-key
// language-query POST locally with zero core contact.
func (s *Server) serveCodeLanguageQueryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeLanguageQueryLocalAs(w, r, true)
}

// serveCodeLanguageQueryLocalAs is the language-query spelling of
// the shared local-serve core (api/code_local.go
// serveCodeStoresLocalAs): the lane supplies its handler, the
// code-language family authorizer, its deny message, and its two
// fixed messages, and the shared core owns origin, budget,
// principal, and outcome filing. Kept as the test seam the deny
// branch drives. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// codeLanguageQueryUnconfiguredMessage, and a handler mounted over
// a literal-nil content store answers core's own unavailable shape.
func (s *Server) serveCodeLanguageQueryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeLanguageQueryHandler,
		authorizeCodeLanguageSharedKey, codeLanguageFamilyDenyMessage,
		codeLanguageQueryBudgetMessage, codeLanguageQueryUnconfiguredMessage)
}
