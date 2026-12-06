// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"crypto/subtle"
	"net/http"
)

// Entity relay-leg termination engine (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#97). The wave table lives in
// entity_wave.go; this file owns the serving contract: the wave gate
// and the terminated reader.
//
// Lane rule (arbiter supplemental ruling on eshu-hq/eshu-api#97, via
// the Wave-2, W6a, W4, W8a, and drift lanes): shared-key callers
// terminate natively; credential classes dest cannot resolve (scoped
// tokens, OIDC bearers, browser sessions) relay explicitly — core
// judges, core bytes come back untouched, dest invents no 401, 403,
// 404, or 500 for them; credential-less callers get the standing dest
// 401. On the flag-OFF forward path, the only dest-synthesized errors
// on the terminated path are the gate 401, the future-resolver family
// 403, and the permanent local 503 when no core origin is configured
// (never Retry-After); when a dark local compute flag such as
// ESHU_API_ENTITIES_COMPUTE is ON, local serving opens
// internal/entityread + shared internal/graphread and adds permanent
// unready-store 503 (no Retry-After) and retryable budget-expiry 503
// (Retry-After: 1) with zero core calls.
//
// Cookie rule (D2 follow-up lesson, shared with the W4, W8a, drift,
// and relationship gates): only session-cookie-shaped credentials
// relay. A Cookie header carrying the eshu_session (or
// __Host-eshu_session) member names a browser-session caller and
// relays explicitly; any other Cookie (junk) is not a credential and
// stays dest-401 with zero core contact. The gate reuses
// hasSessionCookie from the D3 lane — one shape check, not four.
//
// Rollback is revert-to-relay: remove the s.registerEntityWave(mux)
// call in routes() (or this lane's files) and the 9 terminated entity
// routes return to the generic relay behind RequireAuth. The spec
// absences stay disclosed either way. No data migrates and no other
// family moves.

// authorizeEntitySharedKey reports whether an identity carrying
// allScopes may terminate an entity read natively. The only identity
// dest can construct today is the shared-key holder, which core maps
// to AllScopes, so the wave gate passes true; under flag OFF core
// re-judges every forwarded call as backstop (tenant scope, permission
// catalog, governance mode — which is also where the live 403s and
// mode-dependent denials come from), while under flag ON (such as
// ESHU_API_ENTITIES_COMPUTE over internal/entityread + shared
// internal/graphread) the local coreserve mux serves shared-key calls
// locally with zero core calls. The false branch is the hookup point
// for the day dest gains a scoped/session resolver; until then it stays
// a plain deny (no invented reason codes, no audit widening). One
// shared authorizer covers all 9 terminated wave rows (plus the
// dual-pin TraceContext enrichment the impact lane cites): they share
// the shared-key trust root until D8 resolves per-class handling, and
// the contract record (contracts/entity-termination.md) carries the
// scope-honesty label.
func authorizeEntitySharedKey(allScopes bool) bool {
	return allScopes
}

// entityFamilyDenyMessage is the documented family-403 text the dest
// authorizer adds on the unreachable-until-D8 deny branch.
const entityFamilyDenyMessage = "all-scopes operator authorization is required"

// serveEntityTerminatedAs is the testable core of the terminated
// reader: allScopes is the resolved caller scope. The wave gate always
// passes true today (the shared key maps to AllScopes in core); the
// false branch is the hookup point for the day dest gains a
// scoped/session resolver, and it stays a plain deny until then. Like
// dispatch, it fails closed with the permanent 503 when no core origin
// is configured, so a native route can never dereference an
// unconfigured origin.
func (s *Server) serveEntityTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A
	// deny never dispatches: it files the denied outcome on the native
	// lane.
	family := classifyFamily(r.URL.Path)
	if !authorizeEntitySharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			entityFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	forwardToCore(s, w, r, viaNative)
}

// serveEntityTerminated terminates one entity read for a shared-key
// caller: the family authorizer runs first, then the call crosses the
// versioned port transport (forwardToCore on the native lane) with the
// caller's method, path, query, body, negotiation headers, and
// credential intact and core bytes come back unmodified.
func (s *Server) serveEntityTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveEntityTerminatedAs(w, r, true)
}

// entityReadGate fronts the 9 terminated entity routes. A valid shared
// key terminates (next); a request carrying any other credential — a
// non-key Bearer [REDACTED] a foreign credential class (scoped token,
// OIDC) or a session-cookie-shaped Cookie — relays explicitly to the
// same core route on the relay lane, so core judges the class dest
// cannot resolve and dest invents no failure for it; a credential-less
// request (or a junk-cookie carrier, per the D2 follow-up lesson) gets
// the standing 401 with zero core contact. An empty configured key
// fails closed like RequireAuth. The routes stay authed in this gate:
// no public carve-out exists in this lane.
func (s *Server) entityReadGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.unifiedAuth {
			s.serveUnifiedGate(w, r, next)
			return
		}
		if s.apiKey == "" {
			WriteUnauthorized(w, r)
			return
		}
		if got, ok := bearerKey(r); ok {
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.apiKey)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
			// A non-key Bearer [REDACTED] a foreign credential class (scoped
			// token, OIDC): relay explicitly so core judges it.
			s.entityRelayExplicit(w, r)
			return
		}
		if hasSessionCookie(r) {
			// A session-cookie-shaped Cookie without a Bearer [REDACTED] a
			// browser-session caller: relay explicitly so core judges it.
			// Junk cookies fall through to the standing 401 below.
			s.entityRelayExplicit(w, r)
			return
		}
		WriteUnauthorized(w, r)
	})
}

// entityRelayExplicit forwards one wave call carrying an unresolvable
// credential class to the same core route and relays core bytes
// untouched on the relay lane. The instrumented middleware files the
// lane from the record, so the gate flips the record lane before
// forwarding; direct (uninstrumented) calls already carry the relay
// lane through forwardToCore.
func (s *Server) entityRelayExplicit(w http.ResponseWriter, r *http.Request) {
	if rec := dispatchNote(r); rec != nil {
		rec.via = viaRelay
	}
	if s.core == nil {
		s.dispatchOutcome(r, viaRelay, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	forwardToCore(s, w, r, viaRelay)
}
