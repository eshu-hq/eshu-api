// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp //nolint:dirgate // #6818 move 4b: root auth surface (aliases, forwarders, route policies, handler wiring) stays in package query; moving it into auth/ strands root handler callers and turns this rename into a root-surface relocation, which is a separate follow-up.

import "net/http"

// scopedRouteDeniedUnspecifiedReason is the defensive fallback for a blank
// governance-audit reason code. It is unreachable from auth's
// BrowserSessionRouteDenialReason, which never returns blank for a refusal;
// seeing it in the audit means a new caller passed an empty code, and it is
// deliberately distinct from auth's two real codes
// (ScopedRouteNotEnabledReason, ScopedRouteAllScopeGrantRequiredReason) so
// that shows up rather than hiding inside one of them. It stays in root
// because its only emitter, recordScopedRouteAuthorizationDeniedWithReason
// in auth_audit.go, stays in root with the rest of the audit surface.
const scopedRouteDeniedUnspecifiedReason = "scoped_route_denied_unspecified"

// AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditAndRoutePolicy
// wraps every supported authentication mode and applies the explicit browser
// session route policy. Callers must leave the zero-value policy in place
// unless their runtime is provably local or single-tenant.
//
// This constructor derives dev-mode-open from the shared key only. Production
// wiring that may configure a scoped-token file or OIDC bearer audience
// without a shared key MUST use
// AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement
// instead.
func AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditAndRoutePolicy(
	token string,
	resolver ScopedTokenResolver,
	sessionResolver BrowserSessionResolver,
	next http.Handler,
	audit GovernanceAuditAppender,
	policy BrowserSessionRoutePolicy,
) http.Handler {
	return authMiddlewareWithRoutePolicy(token, resolver, sessionResolver, next, audit, policy, token != "", nil, nil)
}

// AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement
// is the production variant used by cmd/api. Unlike the constructor above —
// which derives dev-mode-open from the shared key alone — it takes the
// explicit wiring-computed authEnforcementConfigured predicate (shared key OR
// scoped-token file OR OIDC bearer audience configured) so a
// scoped-token-file-only or OIDC-bearer-only deployment, with no shared
// ESHU_API_KEY, still denies headerless requests. The browser-session resolver
// is deliberately not part of that predicate: the cookie path self-enforces
// before the dev-open branch, so a cookieless headerless request in the open
// posture stays open.
func AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement(
	token string,
	resolver ScopedTokenResolver,
	sessionResolver BrowserSessionResolver,
	next http.Handler,
	audit GovernanceAuditAppender,
	policy BrowserSessionRoutePolicy,
	authEnforcementConfigured bool,
) http.Handler {
	return authMiddlewareWithRoutePolicy(token, resolver, sessionResolver, next, audit, policy, authEnforcementConfigured, nil, nil)
}
