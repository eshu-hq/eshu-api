// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
	"github.com/eshu-hq/eshu-api/internal/query"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
)

type unifiedAuthMemoKey struct{}

// unifiedAuthMemo holds request-scoped credential resolution outcomes in the
// canonical local queryauth.AuthContext shape so a request passing through
// local authhttp gates and query muxes resolves its bearer token or browser
// session at most once per HTTP request.
type unifiedAuthMemo struct {
	mu sync.Mutex

	hasScoped  bool
	scopedCred string
	scopedCtx  queryauth.AuthContext
	scopedOK   bool
	scopedErr  error

	hasSession  bool
	sessionHash string
	csrfHash    string
	requireCSRF bool
	sessionCtx  queryauth.AuthContext
	sessionOK   bool
	sessionErr  error
}

func withUnifiedAuthRequestMemo(ctx context.Context) context.Context {
	if unifiedAuthMemoFrom(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, unifiedAuthMemoKey{}, &unifiedAuthMemo{})
}

func unifiedAuthMemoFrom(ctx context.Context) *unifiedAuthMemo {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(unifiedAuthMemoKey{}).(*unifiedAuthMemo)
	return m
}

type memoLocalScopedTokenResolver struct {
	inner authhttp.ScopedTokenResolver
}

func (r *memoLocalScopedTokenResolver) ResolveScopedToken(ctx context.Context, cred string) (queryauth.AuthContext, bool, error) {
	if memo := unifiedAuthMemoFrom(ctx); memo != nil {
		memo.mu.Lock()
		if memo.hasScoped && memo.scopedCred == cred {
			authCtx, ok, err := memo.scopedCtx, memo.scopedOK, memo.scopedErr
			memo.mu.Unlock()
			return authCtx, ok, err
		}
		memo.mu.Unlock()
		authCtx, ok, err := r.inner.ResolveScopedToken(ctx, cred)
		memo.mu.Lock()
		memo.hasScoped = true
		memo.scopedCred = cred
		memo.scopedCtx = authCtx
		memo.scopedOK = ok
		memo.scopedErr = err
		memo.mu.Unlock()
		return authCtx, ok, err
	}
	return r.inner.ResolveScopedToken(ctx, cred)
}

type memoLocalBrowserSessionResolver struct {
	inner authhttp.BrowserSessionResolver
}

func (r *memoLocalBrowserSessionResolver) ResolveBrowserSession(ctx context.Context, sessionHash, csrfHash string, requireCSRF bool, now time.Time) (queryauth.AuthContext, bool, error) {
	if memo := unifiedAuthMemoFrom(ctx); memo != nil {
		memo.mu.Lock()
		if memo.hasSession && memo.sessionHash == sessionHash && memo.csrfHash == csrfHash && memo.requireCSRF == requireCSRF {
			authCtx, ok, err := memo.sessionCtx, memo.sessionOK, memo.sessionErr
			memo.mu.Unlock()
			return authCtx, ok, err
		}
		memo.mu.Unlock()
		authCtx, ok, err := r.inner.ResolveBrowserSession(ctx, sessionHash, csrfHash, requireCSRF, now)
		memo.mu.Lock()
		memo.hasSession = true
		memo.sessionHash = sessionHash
		memo.csrfHash = csrfHash
		memo.requireCSRF = requireCSRF
		memo.sessionCtx = authCtx
		memo.sessionOK = ok
		memo.sessionErr = err
		memo.mu.Unlock()
		return authCtx, ok, err
	}
	return r.inner.ResolveBrowserSession(ctx, sessionHash, csrfHash, requireCSRF, now)
}

// MemoizeLocalAuthDeps wraps deps' local scoped-token and browser-session
// resolvers so repeated WrapAuth or WrapCoreAuth evaluations within the same
// HTTP request invoke each underlying resolver at most once.
func MemoizeLocalAuthDeps(deps authhttp.AuthMiddlewareDeps) authhttp.AuthMiddlewareDeps {
	if deps.ScopedTokenResolver != nil {
		if _, already := deps.ScopedTokenResolver.(*memoLocalScopedTokenResolver); !already {
			deps.ScopedTokenResolver = &memoLocalScopedTokenResolver{inner: deps.ScopedTokenResolver}
		}
	}
	if deps.BrowserSessionResolver != nil {
		if _, already := deps.BrowserSessionResolver.(*memoLocalBrowserSessionResolver); !already {
			deps.BrowserSessionResolver = &memoLocalBrowserSessionResolver{inner: deps.BrowserSessionResolver}
		}
	}
	return deps
}

// MemoizeUnifiedAuthDeps wraps deps' scoped-token and browser-session resolvers
// so repeated WrapCoreAuth evaluations within the same HTTP request invoke each
// underlying resolver at most once.
func MemoizeUnifiedAuthDeps(deps query.CoreServeDeps) query.CoreServeDeps {
	if deps.ScopedTokenResolver != nil {
		if _, already := deps.ScopedTokenResolver.(*memoLocalScopedTokenResolver); !already {
			deps.ScopedTokenResolver = &memoLocalScopedTokenResolver{inner: deps.ScopedTokenResolver}
		}
	}
	if deps.BrowserSessionResolver != nil {
		if _, already := deps.BrowserSessionResolver.(*memoLocalBrowserSessionResolver); !already {
			deps.BrowserSessionResolver = &memoLocalBrowserSessionResolver{inner: deps.BrowserSessionResolver}
		}
	}
	return deps
}

// UnifiedAuthEnvVar enables P5 unified authentication across all compute
// lanes and zero-relay credential routing.
const UnifiedAuthEnvVar = "ESHU_API_UNIFIED_AUTH"

func parseBoolEnvFlag(getenv func(string) string, envVar string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	v := strings.ToLower(strings.TrimSpace(getenv(envVar)))
	return v == "1" || v == "true"
}

// UnifiedAuthEnabled reports whether getenv enables P5 unified auth
// ("1" or "true", trimmed, case-insensitive). A nil getenv reads os.Getenv.
func UnifiedAuthEnabled(getenv func(string) string) bool {
	return parseBoolEnvFlag(getenv, UnifiedAuthEnvVar)
}

// WithUnifiedAuth enables or disables P5 unified authentication and
// zero-relay credential routing on s, returning s for chaining.
func (s *Server) WithUnifiedAuth(on bool) *Server {
	s.unifiedAuth = on
	return s
}

// WithLocalUnifiedAuthDeps attaches the canonical local authhttp middleware
// deps and derives the matching query.CoreServeDeps sharing the same
// per-request unifiedAuthMemo.
func (s *Server) WithLocalUnifiedAuthDeps(deps authhttp.AuthMiddlewareDeps) *Server {
	local := MemoizeLocalAuthDeps(deps)
	s.localUnifiedAuthDeps = &local
	core := query.CoreServeDeps{
		APIKey:                    local.APIKey,
		ScopedTokenResolver:       local.ScopedTokenResolver,
		BrowserSessionResolver:    local.BrowserSessionResolver,
		AuthEnforcementConfigured: local.AuthEnforcementConfigured,
		Governance:                local.Governance,
		GovernanceAudit:           local.GovernanceAudit,
		CookieSecure:              local.CookieSecure,
	}
	s.unifiedAuthDeps = &core
	return s
}

// WithUnifiedAuthDeps attaches query.CoreServeDeps directly.
func (s *Server) WithUnifiedAuthDeps(deps query.CoreServeDeps) *Server {
	cp := MemoizeUnifiedAuthDeps(deps)
	s.unifiedAuthDeps = &cp
	local := authhttp.AuthMiddlewareDeps{
		APIKey:                    cp.APIKey,
		ScopedTokenResolver:       cp.ScopedTokenResolver,
		BrowserSessionResolver:    cp.BrowserSessionResolver,
		AuthEnforcementConfigured: cp.AuthEnforcementConfigured,
		Governance:                cp.Governance,
		GovernanceAudit:           cp.GovernanceAudit,
		CookieSecure:              cp.CookieSecure,
	}
	s.localUnifiedAuthDeps = &local
	return s
}

// WithLocalReadyCheck installs the backend readiness probe run by /readyz.
func (s *Server) WithLocalReadyCheck(fn func(context.Context) error) *Server {
	s.localReadyCheck = fn
	return s
}

// withLegacySharedAuthContext stamps the shared-admin principal slot when
// unifiedAuth is OFF. With unifiedAuth ON, WrapAuth / WrapCoreAuth already
// populates AuthContext from the caller's actual credential.
func (s *Server) withLegacySharedAuthContext(ctx context.Context) context.Context {
	if s.unifiedAuth {
		return ctx
	}
	return authhttp.ContextWithSharedAuthContext(ctx)
}

// serveUnifiedLocalGate dispatches a gated request through local
// authhttp.WrapAuth sharing the per-request memo.
func (s *Server) serveUnifiedLocalGate(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if s.localUnifiedAuthDeps != nil {
		r = r.WithContext(withUnifiedAuthRequestMemo(r.Context()))
		authhttp.WrapAuth(next, *s.localUnifiedAuthDeps).ServeHTTP(w, r)
		return
	}
	RequireAuth(s.apiKey, next).ServeHTTP(w, r)
}

// serveUnifiedGate dispatches a gated request directly into next through the
// unified local auth chain sharing one per-request unifiedAuthMemo so every
// handler receives canonical queryauth.AuthContext with at most one resolver
// call per request.
func (s *Server) serveUnifiedGate(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if s.localUnifiedAuthDeps != nil {
		r = r.WithContext(withUnifiedAuthRequestMemo(r.Context()))
		authhttp.WrapAuth(next, *s.localUnifiedAuthDeps).ServeHTTP(w, r)
		return
	}
	if s.unifiedAuthDeps != nil {
		r = r.WithContext(withUnifiedAuthRequestMemo(r.Context()))
		query.WrapCoreAuth(next, *s.unifiedAuthDeps).ServeHTTP(w, r)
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
