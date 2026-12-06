// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// UnifiedAuthEnvVar enables P5 unified authentication across all compute
// lanes and zero-relay credential routing. Only "1" or "true" (trimmed,
// case-insensitive) activates unified auth; default is OFF so legacy
// tests keep their exact shared-key/relay behavior.
const UnifiedAuthEnvVar = "ESHU_API_UNIFIED_AUTH"

// UnifiedAuthEnabled reports whether getenv enables P5 unified auth
// ("1" or "true", trimmed, case-insensitive). A nil getenv reads empty.
func UnifiedAuthEnabled(getenv func(string) string) bool {
	return parseW8bComputeFlag(getenv, UnifiedAuthEnvVar)
}

// WithUnifiedAuth enables or disables P5 unified authentication and
// zero-relay credential routing on s, returning s for chaining.
func (s *Server) WithUnifiedAuth(on bool) *Server {
	s.unifiedAuth = on
	return s
}

// WithUnifiedAuthDeps attaches the shared coreserve CoreServeDeps (API key,
// scoped-token/OIDC resolver, browser-session resolver, governance audit,
// governance posture, and cookie security mode) used by WrapCoreAuth across
// unified gates.
func (s *Server) WithUnifiedAuthDeps(deps coreserve.CoreServeDeps) *Server {
	cp := deps
	s.unifiedAuthDeps = &cp
	return s
}

// WithLocalReadyCheck installs the backend readiness probe run by /readyz in
// standalone zero-relay mode (unifiedAuth on and core origin unset).
func (s *Server) WithLocalReadyCheck(fn func(context.Context) error) *Server {
	s.localReadyCheck = fn
	return s
}

// coreMissingForLocal reports whether a local compute lane must fail closed
// because core is unconfigured. In unified-auth standalone mode local lanes
// operate independently of any core origin.
func (s *Server) coreMissingForLocal() bool {
	return s.core == nil && !s.unifiedAuth
}

// withLegacySharedAuthContext injects core's shared principal only when
// unifiedAuth is OFF. With unifiedAuth ON, WrapCoreAuth / NewCoreServeMux
// already populates AuthContext from the caller's actual credential.
func (s *Server) withLegacySharedAuthContext(ctx context.Context) context.Context {
	if s.unifiedAuth {
		return ctx
	}
	return coreserve.ContextWithSharedAuthContext(ctx)
}

// serveUnifiedGate dispatches a gated request directly into next through
// coreserve.WrapCoreAuth (or fail-closed RequireAuth when deps are unset),
// never relaying foreign credentials or credential-less requests to core.
func (s *Server) serveUnifiedGate(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if s.unifiedAuthDeps != nil {
		coreserve.WrapCoreAuth(next, *s.unifiedAuthDeps).ServeHTTP(w, r)
		return
	}
	RequireAuth(s.apiKey, next).ServeHTTP(w, r)
}

// requireAuthGate routes through serveUnifiedGate when unifiedAuth is ON and
// preserves exact legacy RequireAuth when OFF.
func (s *Server) requireAuthGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.unifiedAuth {
			s.serveUnifiedGate(w, r, next)
			return
		}
		RequireAuth(s.apiKey, next).ServeHTTP(w, r)
	})
}
