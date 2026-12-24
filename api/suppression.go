// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// suppressionRoute is the single native-dispatch pilot route: the
// operator suppression upsert. It is registered explicitly inside
// RequireAuth, ahead of the generic /api/ proxy, with the AllScopes
// family authorizer; every other family still crosses the byte-relay.
const suppressionRoute = "POST /api/v0/supply-chain/impact/suppressions"

// suppressionWriteThroughAs is the testable core of the pilot handler:
// allScopes is the resolved caller scope. The route always passes true
// today (the shared key maps to AllScopes in core); the false branch is
// the hookup point for the day dest gains a scoped/session resolver,
// and it stays a plain deny until then. Like dispatch, it fails closed
// with the permanent 503 when no core origin is configured, so the
// native route can never dereference an unconfigured origin.
func (s *Server) suppressionWriteThroughAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A deny
	// never dispatches: it files the denied outcome on the native lane.
	if !authorizeSuppressionOperator(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer("suppression", decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			"all-scopes operator authorization is required")
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer("suppression", decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// authorizeSuppressionOperator reports whether an identity carrying
// allScopes may call the suppression upsert. The only identity dest can
// construct today is the shared-key holder, which core maps to
// AllScopes, so callers pass true and core re-judges as backstop. The
// false branch exists for the day dest gains a scoped/session resolver;
// until then it is unreachable in production and must stay a plain deny
// (no invented reason codes, no audit widening).
func authorizeSuppressionOperator(allScopes bool) bool {
	return allScopes
}
