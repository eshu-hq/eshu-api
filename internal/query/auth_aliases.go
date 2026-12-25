// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"net/http"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

// Auth handler, middleware, and contract type aliases forwarded from
// internal/authhttp (which owns the Wave 2 auth HTTP surface) so root
// package query types (APIRouter, CoreServeDeps, CoreAuthWiring, StatusHandler)
// stay source-compatible without duplicating auth code.
type (
	AuthMode                      = authhttp.AuthMode
	AuthContext                   = authhttp.AuthContext
	ScopedTokenResolver           = authhttp.ScopedTokenResolver
	BrowserSessionResolver        = authhttp.BrowserSessionResolver
	BrowserSessionStore           = authhttp.BrowserSessionStore
	BrowserSessionListItem        = authhttp.BrowserSessionListItem
	BrowserSessionRoutePolicy     = authhttp.BrowserSessionRoutePolicy
	CookieSecureMode              = authhttp.CookieSecureMode
	GovernanceAuditAppender       = authhttp.GovernanceAuditAppender
	GovernanceAuditSummaryReader  = authhttp.GovernanceAuditSummaryReader
	GovernanceStatusConfig        = authhttp.GovernanceStatusConfig
	StatusGovernanceReadAdmission = authhttp.StatusGovernanceReadAdmission
	AuthProviderItem              = authhttp.AuthProviderItem
	AuthProviderStore             = authhttp.AuthProviderStore
	SignInPolicy                  = authhttp.SignInPolicy
	SignInPolicyReadStore         = authhttp.SignInPolicyReadStore
	SignInPolicyUpdateRequest     = authhttp.SignInPolicyUpdateRequest
	SetupOwner                    = authhttp.SetupOwner
	LocalIdentityHandler          = authhttp.LocalIdentityHandler
	BrowserSessionHandler         = authhttp.BrowserSessionHandler
	BrowserSessionListHandler     = authhttp.BrowserSessionListHandler
	ProfileHandler                = authhttp.ProfileHandler
	SignInPolicyReadHandler       = authhttp.SignInPolicyReadHandler
	SignInPolicyMutationHandler   = authhttp.SignInPolicyMutationHandler
	SetupHandler                  = authhttp.SetupHandler
	OIDCLoginHandler              = authhttp.OIDCLoginHandler
	SAMLHandler                   = authhttp.SAMLHandler
	GitHubLoginHandler            = authhttp.GitHubLoginHandler
	AuthProviderListHandler       = authhttp.AuthProviderListHandler
)

const (
	AuthModeShared         = authhttp.AuthModeShared
	AuthModeScoped         = authhttp.AuthModeScoped
	AuthModeBrowserSession = authhttp.AuthModeBrowserSession
	CookieSecureAuto       = authhttp.CookieSecureAuto
	CookieSecureAlways     = authhttp.CookieSecureAlways
)

// AuthContextFromContext returns the authenticated request context if present.
func AuthContextFromContext(ctx context.Context) (AuthContext, bool) {
	return authhttp.AuthContextFromContext(ctx)
}

// ContextWithAuthContext attaches an explicit AuthContext onto ctx.
func ContextWithAuthContext(ctx context.Context, authCtx AuthContext) context.Context {
	return authhttp.ContextWithAuthContext(ctx, authCtx)
}

// ContextWithSharedAuthContext marks ctx as authenticated by the shared key.
func ContextWithSharedAuthContext(ctx context.Context) context.Context {
	return authhttp.ContextWithSharedAuthContext(ctx)
}

// GovernanceStatusConfigFromEnv loads safe governance readback settings from env.
func GovernanceStatusConfigFromEnv(getenv func(string) string, tokenConfigured bool) GovernanceStatusConfig {
	return authhttp.GovernanceStatusConfigFromEnv(getenv, tokenConfigured)
}

// ScopedRoutePolicyForGovernanceMode derives the route policy from governance posture.
func ScopedRoutePolicyForGovernanceMode(governanceStatus GovernanceStatusConfig) BrowserSessionRoutePolicy {
	return authhttp.ScopedRoutePolicyForGovernanceMode(governanceStatus)
}

// AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement
// forwards to internal/authhttp.
func AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement(
	token string,
	scopedTokens ScopedTokenResolver,
	browserSessions BrowserSessionResolver,
	next http.Handler,
	audit GovernanceAuditAppender,
	policy BrowserSessionRoutePolicy,
	enforcementConfigured bool,
) http.Handler {
	return authhttp.AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement(
		token,
		scopedTokens,
		browserSessions,
		next,
		audit,
		policy,
		enforcementConfigured,
	)
}

// AuthMiddlewareWithScopedTokens forwards to internal/authhttp.
func AuthMiddlewareWithScopedTokens(token string, scopedTokens ScopedTokenResolver, next http.Handler) http.Handler {
	return authhttp.AuthMiddlewareWithScopedTokens(token, scopedTokens, next)
}

// AuthMiddleware forwards to internal/authhttp.
func AuthMiddleware(token string, next http.Handler) http.Handler {
	return authhttp.AuthMiddleware(token, next)
}

func cleanedAuthStrings(values []string) []string {
	return auth.CleanedStrings(values)
}
