// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"database/sql"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel"

	auditstore "github.com/eshu-hq/eshu-api/internal/pgstore/audit"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
	adminidentity "github.com/eshu-hq/eshu-api/internal/query/admin/identity"
	adminproviderconfig "github.com/eshu-hq/eshu-api/internal/query/admin/provider/config"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// Handler aliases mirroring internal/query's exported surface.
type (
	AdminIdentityReadHandler           = adminidentity.ReadHandler
	AdminIdentityMutationHandler       = adminidentity.MutationHandler
	AdminProviderConfigReadHandler     = adminproviderconfig.ReadHandler
	AdminProviderConfigMutationHandler = adminproviderconfig.MutationHandler
)

// CoreAuthWiring bundles the auth-family HTTP handlers built by internal/auth.
// Every field is optional: a nil entry mounts an empty fail-closed handler.
type CoreAuthWiring struct {
	LocalIdentity                *LocalIdentityHandler
	BrowserSessions              *BrowserSessionHandler
	SessionList                  *BrowserSessionListHandler
	AdminIdentityReads           *AdminIdentityReadHandler
	AdminIdentityMutations       *AdminIdentityMutationHandler
	Profile                      *ProfileHandler
	SignInPolicyReads            *SignInPolicyReadHandler
	SignInPolicyMutations        *SignInPolicyMutationHandler
	Setup                        *SetupHandler
	OIDCLogin                    *OIDCLoginHandler
	SAML                         *SAMLHandler
	GitHubLogin                  *GitHubLoginHandler
	AuthProviders                *AuthProviderListHandler
	AdminProviderConfigReads     *AdminProviderConfigReadHandler
	AdminProviderConfigMutations *AdminProviderConfigMutationHandler
}

// AuthMiddlewareDeps configures WrapAuth for local Wave 2 auth and admin routes.
type AuthMiddlewareDeps struct {
	APIKey                    string
	ScopedTokenResolver       ScopedTokenResolver
	BrowserSessionResolver    BrowserSessionResolver
	Governance                GovernanceStatusConfig
	GovernanceAudit           GovernanceAuditAppender
	CookieSecure              CookieSecureMode
	AuthEnforcementConfigured bool
}

// AuthMuxDeps configures NewAuthMux: the auth-family handlers plus middleware.
type AuthMuxDeps struct {
	Auth       *CoreAuthWiring
	Middleware AuthMiddlewareDeps
}

// AuthEnforcementConfigured reports whether headerless requests to non-public
// routes must be denied.
func AuthEnforcementConfigured(apiKey string, fileResolver, oidcResolver ScopedTokenResolver) bool {
	return apiKey != "" || fileResolver != nil || oidcResolver != nil
}

// WrapAuth wraps next in the production authentication middleware chain:
// shared-key, scoped-token, and browser-session resolution with deployment
// enforcement, governance audit, and governance route policy.
func WrapAuth(next http.Handler, deps AuthMiddlewareDeps) http.Handler {
	return AuthMiddlewareWithBrowserSessionsScopedTokensGovernanceAuditRoutePolicyAndEnforcement(
		deps.APIKey,
		deps.ScopedTokenResolver,
		deps.BrowserSessionResolver,
		next,
		deps.GovernanceAudit,
		ScopedRoutePolicyForGovernanceMode(deps.Governance),
		deps.AuthEnforcementConfigured,
	)
}

func firstNonNil[T any](v, fallback *T) *T {
	if v != nil {
		return v
	}
	return fallback
}

// MountAuthHandlers mounts every auth-family handler on mux in canonical order.
func MountAuthHandlers(mux *http.ServeMux, wiring *CoreAuthWiring) {
	var auth CoreAuthWiring
	if wiring != nil {
		auth = *wiring
	}
	firstNonNil(auth.Setup, &SetupHandler{}).Mount(mux)
	firstNonNil(auth.LocalIdentity, &LocalIdentityHandler{}).Mount(mux)
	firstNonNil(auth.BrowserSessions, &BrowserSessionHandler{}).Mount(mux)
	firstNonNil(auth.SessionList, &BrowserSessionListHandler{}).Mount(mux)
	firstNonNil(auth.AdminIdentityReads, &AdminIdentityReadHandler{}).Mount(mux)
	firstNonNil(auth.AdminIdentityMutations, &AdminIdentityMutationHandler{}).Mount(mux)
	firstNonNil(auth.AdminProviderConfigReads, &AdminProviderConfigReadHandler{}).Mount(mux)
	firstNonNil(auth.AdminProviderConfigMutations, &AdminProviderConfigMutationHandler{}).Mount(mux)
	firstNonNil(auth.SignInPolicyReads, &SignInPolicyReadHandler{}).Mount(mux)
	firstNonNil(auth.SignInPolicyMutations, &SignInPolicyMutationHandler{}).Mount(mux)
	firstNonNil(auth.Profile, &ProfileHandler{}).Mount(mux)
	firstNonNil(auth.OIDCLogin, &OIDCLoginHandler{}).Mount(mux)
	firstNonNil(auth.SAML, &SAMLHandler{}).Mount(mux)
	firstNonNil(auth.GitHubLogin, &GitHubLoginHandler{}).Mount(mux)
	firstNonNil(auth.AuthProviders, &AuthProviderListHandler{}).Mount(mux)
}

// NewAuthMux builds the local auth-family serving mux wrapped in WrapAuth.
func NewAuthMux(deps AuthMuxDeps) http.Handler {
	mux := http.NewServeMux()
	MountAuthHandlers(mux, deps.Auth)
	return WrapAuth(mux, deps.Middleware)
}

// CoreGovernanceAuditStore builds the Postgres governance audit store.
func CoreGovernanceAuditStore(
	rawDB *sql.DB,
	instruments *telemetry.Instruments,
	logger *slog.Logger,
) GovernanceAuditSummaryReader {
	if rawDB == nil {
		return nil
	}
	inner := db.ExecQueryer(pgutil.SQLDB{DB: rawDB})
	if instruments != nil {
		inner = &pgutil.InstrumentedDB{
			Inner:       inner,
			Tracer:      otel.Tracer(telemetry.DefaultSignalName),
			Instruments: instruments,
			StoreName:   "governance_audit",
		}
	}
	return auditstore.NewGovernanceAuditStore(inner).WithLogger(logger)
}

// CoreGovernanceAuditAppender adapts a governance audit reader into an appender.
func CoreGovernanceAuditAppender(reader GovernanceAuditSummaryReader) GovernanceAuditAppender {
	if appender, ok := reader.(GovernanceAuditAppender); ok {
		return appender
	}
	return nil
}

// Contract aliases and helpers forwarded from querycontract for package-internal callers.
type (
	ResponseEnvelope = querycontract.ResponseEnvelope
	ErrorEnvelope    = querycontract.ErrorEnvelope
)

const (
	ErrorCodePermissionDenied   = querycontract.ErrorCodePermissionDenied
	ErrorCodeBackendUnavailable = querycontract.ErrorCodeBackendUnavailable
	ErrorCodeUnauthenticated    = querycontract.ErrorCodeUnauthenticated
	EnvelopeMIMEType            = querycontract.EnvelopeMIMEType
)

var (
	WriteJSON                     = querycontract.WriteJSON
	WriteError                    = querycontract.WriteError
	WriteErrorEnvelope            = querycontract.WriteErrorEnvelope
	WriteUnauthorized             = querycontract.WriteUnauthorized
	WriteIdentityStoreUnavailable = querycontract.WriteIdentityStoreUnavailable
	ReadJSON                      = querycontract.ReadJSON
	QueryParam                    = querycontract.QueryParam
	PathParam                     = querycontract.PathParam
	UnknownFieldSuffix            = querycontract.UnknownFieldSuffix
	documentationCorrelationID    = querycontract.DocumentationCorrelationID
)

func statusListNextOffset(offset, returned int, hasMore bool) *int {
	if !hasMore || returned <= 0 {
		return nil
	}
	next := offset + returned
	return &next
}
