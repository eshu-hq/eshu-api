// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// G2 reads termination engine (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#101 RE:G2V2). The wave table lives in
// g2_wave.go; this file owns the serving contract: the wave gate and
// the terminated reader.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the Wave-1b
// lane): shared-key callers terminate natively; credential classes
// dest cannot resolve (scoped tokens, OIDC bearers, browser
// sessions) relay explicitly — core judges, core bytes come back
// untouched, dest invents no 401, 403, 404, 409, 422, or 500 for
// them; credential-less callers get the standing dest 401. The only
// dest-synthesized errors on the terminated path are the gate 401,
// the future-resolver family 403, and the permanent local 503 when
// no core origin is configured (never Retry-After).
//
// Cookie rule: session cookies (eshu_session, __Host-eshu_session)
// and non-key Bearer tokens require unifiedAuth (ESHU_API_UNIFIED_AUTH=1)
// and otherwise fail closed locally with 401; junk cookies always
// return 401 with zero outbound calls.
//
// Rollback is revert-to-relay: remove the s.registerG2Wave(mux) call
// in routes() (or this lane's files) and the 7 G2 routes return to
// the generic relay behind RequireAuth. The spec absences stay
// disclosed either way. No data migrates and no other family moves.

// authorizeG2SharedKey reports whether an identity carrying
// allScopes may terminate a G2 read natively. The only identity dest
// can construct today is the shared-key holder, which core maps to
// AllScopes, so the wave gate passes true and core re-judges every
// forwarded call as backstop (tenant scope, permission catalog,
// governance mode — which is also where the live 403s and
// mode-dependent denials come from). The false branch is the hookup
// point for the day dest gains a scoped/session resolver; until then
// it stays a plain deny (no invented reason codes, no audit
// widening). One shared authorizer covers all 7 G2 routes: they
// share the shared-key trust root until D8 resolves per-class
// handling, and the contract record (contracts/g2-wave.md) carries
// the scope-honesty label.
func authorizeG2SharedKey(allScopes bool) bool {
	return allScopes
}

// g2FamilyDenyMessage is the documented family-403 text the dest
// authorizer adds on the unreachable-until-D8 deny branch.
const g2FamilyDenyMessage = "all-scopes operator authorization is required"

// serveG2Terminated enforces the family authorizer and fails closed
// locally with permanent 503 backend_unavailable when no local
// compute lane is wired (P8 zero-relay, zero outbound HTTP calls).
func (s *Server) serveG2Terminated(w http.ResponseWriter, r *http.Request) {
	s.serveG2TerminatedAs(w, r, true)
}

// serveG2TerminatedAs is the testable core of the terminated reader:
// allScopes is the resolved caller scope. The wave gate always
// passes true today (the shared key maps to AllScopes in core); the
// false branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then.
// Like dispatch, it fails closed with the permanent 503 when no core
// origin is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveG2TerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeG2SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			g2FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// g2TerminatedHandler selects the terminated handler for one G2
// route: every pinned leg terminates through the shared reader, and
// any other route fails closed with 404 instead of silently riding a
// leg. Routes() only passes g2Wave entries, so a future table add
// without a handler here (and in the mirror test) breaks loudly.
// Lives here (not in routes()) so the shared router stays under the
// file-size cap.
func (s *Server) g2TerminatedHandler(route string) func(http.ResponseWriter, *http.Request) {
	switch route {
	case g2CollectorExtractionReadinessPath,
		g2CollectorExtractionReadinessFamPath,
		g2FactSchemaVersionsPath,
		g2FactSchemaVersionKindPath,
		g2SurfaceInventoryPath,
		g2VisualizationsDerivePath,
		g2RepositoryManifestDependenciesPath:
		return s.serveG2Terminated
	default:
		return s.serveG2UnknownRouteTerminated
	}
}

// serveG2UnknownRouteTerminated answers any route the terminated
// table does not know: 404, never a leg handler. Unreachable
// through routes(); it makes a future table add without a handler
// fail loudly instead of silently riding a leg.
func (s *Server) serveG2UnknownRouteTerminated(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, http.StatusText(http.StatusNotFound),
		"eshu-api: unknown G2 terminated route; no core routes are served")
}

// g2ReadGate fronts the 7 G2 routes. A valid shared key terminates
// (next); a request carrying any other credential — a non-key Bearer [REDACTED] a foreign credential class (scoped
// token, OIDC) or a session-cookie-shaped Cookie — relays explicitly
// to the same core route on the relay lane, so core judges the class
// dest cannot resolve and dest invents no failure for it; a
// credential-less request (or a junk-cookie carrier, per the D2
// follow-up lesson) gets the standing 401 with zero core contact. An
// empty configured key fails closed like RequireAuth. The routes stay
// authed in this gate: no public carve-out exists in this lane.
func (s *Server) g2ReadGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
