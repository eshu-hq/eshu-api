// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code-secrets flag-gated local compute (satellite
// eshu-hq/eshu-api#394, epic #69): the secrets leg of the code
// census. The route keeps its W6c wave entry
// (api/code_secrets_wave.go) and the registerCodeSecretsWave loop;
// only the terminal behind the untouched wave gate changes, from
// serveCodeSecretsTerminated to serveCodeSecretsRouted, and only
// for secrets/investigate.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeSecretsTerminated, the core forward, and
// the handler is never touched. Flag ON serves the shared-key
// class locally through the shared code-flow local core
// (api/code_flow_local.go): the pinned coreserve secrets mount
// (MountCodeHardcodedSecrets over NewCodeContentReader, mounted
// by cmd/eshu-api/code_secrets_boot.go over the shared stores'
// least-privilege content pool and grant manifest) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL, no handler
// bytes, no pool, and no connector — the shared code stores
// (cmd/eshu-api/code_stores_boot.go, internal/codecontentread)
// own those, and the boot mounts this lane over them
// (cmd/eshu-api/code_secrets_boot.go).
//
// No extra wiring beyond the mount: core's content reader readiness
// check picks the side-table or legacy content_files scan at query
// time on the same snapshot, and the source label rides the response
// the same mount writes. The content_file_secret_lines.line_text
// column rides the union CodeContentReadGrants manifest — read only
// by the secrets leg — and the response carries redacted excerpts
// only, never line_text.
//
// Named divergences are the flow pilot's, pinned by tests: only
// canonical repository ids resolve (Neo4j is nil in the lane deps,
// so a name/slug selector answers core's 400 where prod answers
// 200); the slash twin gets the library mux's 404, as core's own
// mux answers it; the 30 s budget answers the retryable 503 when
// the library returns without writing after expiry.

// CodeSecretsComputeEnvVar is the secrets compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps the
// route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.
const CodeSecretsComputeEnvVar = CodeSecuritySecretsInvestigateComputeEnvVar

// codeSecretsPath is the route path the W6c wave carries for this
// lane. The api tests spell the same path; the wave table is the
// frozen source.
const codeSecretsPath = "/api/v0/code/security/secrets/investigate"

// CodeSecretsRequestBudget bounds one local secrets library call
// end to end; it is the shared code-flow local budget
// (api/code_flow_local.go).
const CodeSecretsRequestBudget = codeFlowLocalBudget

// codeSecretsBudgetMessage is the fixed expiry message. It names
// no store, driver, or role.
const codeSecretsBudgetMessage = "eshu-api: the code secrets compute library did not answer within the request budget; retry"

// CodeSecretsComputeEnabled reports whether the secrets compute
// flag is on for this process. Default off.
func CodeSecretsComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeSecretsComputeEnvVar)
}

// WithCodeSecretsCompute switches the secrets compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithCodeSecretsCompute(on bool) *Server {
	s.codeSecretsCompute = on
	return s
}

// WithCodeSecretsHandler attaches h as the flag-ON local handler
// (the coreserve secrets mount the boot built over the content
// reader pool) and returns the server for chaining. A nil h is
// the unconfigured lane: flag-ON calls answer the dest local 503
// and never forward. Pass a nil interface, never a typed-nil
// handler.
func (s *Server) WithCodeSecretsHandler(h http.Handler) *Server {
	s.codeSecretsHandler = h
	return s
}

// serveCodeSecretsRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeSecretsRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeSecretsCompute {
		s.serveCodeSecretsLocal(w, r)
		return
	}
	s.serveCodeSecretsTerminated(w, r)
}

// serveCodeSecretsLocal terminates one shared-key secrets
// investigation locally with zero core contact.
func (s *Server) serveCodeSecretsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeSecretsLocalAs(w, r, true)
}

// serveCodeSecretsLocalAs is the secrets spelling of the shared
// local-serve core (api/code_local.go): the lane supplies its
// handler, the secrets family authorizer, its deny message, and
// its two fixed messages, and the shared core owns origin,
// budget, principal, and outcome filing. Kept as the test seam
// the deny branch drives. ON never falls back to core.
func (s *Server) serveCodeSecretsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeSecretsHandler,
		authorizeCodeSecretsSharedKey, codeSecretsFamilyDenyMessage,
		codeSecretsBudgetMessage,
		"eshu-api: code secrets compute is not configured")
}
