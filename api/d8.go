// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Session-resolver auth routes (D8; Refs eshu-hq/eshu#9669, part of #6707;
// contracts/d8-session-resolver.md). The 18 authed routes register explicitly
// inside d8Gate (requireAuthGate), ahead of the /api/ fallback; the 4 pre-auth
// public routes register at exact paths outside every gate, ahead of the /api/
// fallback. Route registration has no path-key collision: the native paths
// share no prefix beyond /api/v0/auth, and Go matches method and path together
// — except the two d8SlashSkip spellings, whose slash twins would panic against
// the invitations/{invite_id}/revoke wildcard sibling and therefore hit the
// /api/ fallback (dispatch.go) instead.
//
// Under ADR-0002 Phase P8, zero outbound core HTTP relay exists: enabled
// auth-G2/G4/G5 compute lanes serve these routes locally in eshu-api, while
// unconfigured/disabled lanes fail closed locally with 503 backend_unavailable
// (details.reason=unconfigured). requireAuthGate resolves configured
// credentials locally and rejects unresolved/missing credentials locally with
// 401.
const (
	d8BrowserSessionCreate  = "POST /api/v0/auth/browser-session"
	d8BrowserSessionRead    = "GET /api/v0/auth/browser-session"
	d8BrowserSessionRevoke  = "DELETE /api/v0/auth/browser-session"
	d8BrowserSessionContext = "PATCH /api/v0/auth/browser-session/context"
	d8SessionList           = "GET /api/v0/auth/sessions"
	d8Profile               = "GET /api/v0/auth/profile"
	d8Bootstrap             = "POST /api/v0/auth/local/bootstrap"
	d8Login                 = "POST /api/v0/auth/local/login"
	d8InvitationsCreate     = "POST /api/v0/auth/local/invitations"
	d8InvitationsAccept     = "POST /api/v0/auth/local/invitations/accept"
	d8PasswordReset         = "POST /api/v0/auth/local/users/{user_id}/password"
	d8PasswordRotate        = "POST /api/v0/auth/local/password/rotate"
	d8MFAReset              = "POST /api/v0/auth/local/users/{user_id}/mfa-reset"
	d8Disable               = "POST /api/v0/auth/local/users/{user_id}/disable"
	d8BreakGlass            = "POST /api/v0/auth/local/break-glass"
	d8BreakGlassSession     = "POST /api/v0/auth/local/break-glass/session"
	d8APITokensList         = "GET /api/v0/auth/local/api-tokens"
	d8APITokensCreate       = "POST /api/v0/auth/local/api-tokens"
	d8APITokenRevoke        = "POST /api/v0/auth/local/api-tokens/{token_id}/revoke"
	d8APITokenRotate        = "POST /api/v0/auth/local/api-tokens/{token_id}/rotate"
	d8TOTPBegin             = "POST /api/v0/auth/local/mfa/totp/begin"
	d8TOTPConfirm           = "POST /api/v0/auth/local/mfa/totp/confirm"
)

// d8GatedRoutes lists the 18 authed D8 routes in registration order. Each
// crosses d8Gate (requireAuthGate: resolves configured credentials locally and
// rejects unresolved/missing credentials locally with 401) before entering the
// auth-G2/G4/G5 compute seams or failing closed locally with 503
// backend_unavailable (details.reason=unconfigured).
var d8GatedRoutes = []string{
	d8BrowserSessionCreate,
	d8BrowserSessionRead,
	d8BrowserSessionRevoke,
	d8BrowserSessionContext,
	d8SessionList,
	d8Profile,
	d8Bootstrap,
	d8InvitationsCreate,
	d8PasswordReset,
	d8MFAReset,
	d8Disable,
	d8BreakGlass,
	d8APITokensList,
	d8APITokensCreate,
	d8APITokenRevoke,
	d8APITokenRotate,
	d8TOTPBegin,
	d8TOTPConfirm,
}

// d8PublicRoutes lists the D8 pre-auth public carve-out in registration
// order: exactly the four pre-auth paths registered OUTSIDE every gate,
// ahead of the /api/ fallback, one exact path each (C-c1 carve-out grade).
// No other D8 route leaves requireAuthGate in this lane, and unconfigured
// compute lanes fail closed locally with 503 backend_unavailable
// (details.reason=unconfigured) and zero outbound core HTTP relay.
var d8PublicRoutes = []string{
	d8Login,
	d8InvitationsAccept,
	d8BreakGlassSession,
	d8PasswordRotate,
}

// d8Routes lists every native-dispatch route of the D8 lane in
// registration order: the 18 gated routes plus the 4 public
// carve-out routes.
var d8Routes = append(append([]string(nil), d8GatedRoutes...), d8PublicRoutes...)

// d8SlashSkip names the two D8 routes whose trailing-slash twin would
// panic against the admin-identity wildcard sibling (POST
// /api/v0/auth/local/invitations/{invite_id}/revoke/): the subtree
// twin "invitations/" and "invitations/accept/" both overlap that
// sibling with no precedence either way. Those two spellings hit the
// /api/ fallback (dispatch.go), where requireAuthGate rejects
// missing/unresolved credentials locally with 401 and authorized callers
// receive local 503 backend_unavailable (details.reason=unconfigured) with
// zero outbound core HTTP relay, while the exact spellings ride the native
// lane — the same never-split compromise the D4 lane records in d4SlashSkip.
var d8SlashSkip = map[string]bool{
	"POST /api/v0/auth/local/invitations":        true,
	"POST /api/v0/auth/local/invitations/accept": true,
}

// d8WriteThrough is the fallback terminal for the 18 authed D8 routes when
// the auth-G2/G4/G5 compute seams are off or unconfigured: after passing the
// family authorizer check, it fails closed locally with 503
// backend_unavailable (details.reason=unconfigured) and zero outbound core
// HTTP relay.
func (s *Server) d8WriteThrough(w http.ResponseWriter, r *http.Request) {
	s.d8WriteThroughAs(w, r, true)
}

// d8WriteThroughAs runs the D8 family authorizer check and, when allowed,
// fails closed locally with 503 backend_unavailable
// (details.reason=unconfigured) because no local auth compute lane handled the
// request. Zero outbound core HTTP relay exists after ADR-0002 Phase P8.
func (s *Server) d8WriteThroughAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// deny branch stays observable from dest signals. A deny never
	// reaches the fallback 503: it files the denied outcome on viaNative.
	family := classifyFamily(r.URL.Path)
	if !authorizeD8(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d8FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// d8FamilyDenyMessage is the single deny shape for the D8 lane when the
// family authorizer refuses a non-all-scopes caller.
const d8FamilyDenyMessage = "all-scopes authorization is required"

// authorizeD8 reports whether an identity carrying allScopes may call
// the D8 fallback terminal.
func authorizeD8(allScopes bool) bool {
	return allScopes
}

// d8Gate fronts the 18 authed D8 routes via requireAuthGate: configured
// credentials resolve locally and unresolved or missing credentials (including
// junk cookies) are rejected locally with 401. An empty configured enforcement
// source fails closed with 401. Zero outbound core HTTP relay occurs.
func (s *Server) d8Gate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}

// d8PublicWriteThrough fails closed locally with 503 backend_unavailable
// (details.reason=unconfigured) whenever the local G5 auth compute lane is off
// or unconfigured; zero outbound core HTTP relay exists after ADR-0002 Phase
// P8.
func (s *Server) d8PublicWriteThrough(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
