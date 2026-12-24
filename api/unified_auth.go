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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type unifiedAuthMemoKey struct{}

// unifiedAuthMemo holds request-scoped credential resolution outcomes so a
// request passing through serveUnifiedGate into a NewCoreServeMux lane
// resolves its bearer token or browser session exactly once per HTTP request.
// A fresh memo is allocated per request in serveUnifiedGate; nothing is shared
// across requests.
type unifiedAuthMemo struct {
	mu sync.Mutex

	hasScoped  bool
	scopedCred string
	scopedCtx  coreserve.AuthContext
	scopedOK   bool
	scopedErr  error

	hasSession  bool
	sessionHash string
	csrfHash    string
	requireCSRF bool
	sessionCtx  coreserve.AuthContext
	sessionOK   bool
	sessionErr  error
}

func withUnifiedAuthRequestMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, unifiedAuthMemoKey{}, &unifiedAuthMemo{})
}

func unifiedAuthMemoFrom(ctx context.Context) *unifiedAuthMemo {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(unifiedAuthMemoKey{}).(*unifiedAuthMemo)
	return m
}

type memoScopedTokenResolver struct {
	inner coreserve.ScopedTokenResolver
}

func (r *memoScopedTokenResolver) ResolveScopedToken(ctx context.Context, cred string) (coreserve.AuthContext, bool, error) {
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

type memoBrowserSessionResolver struct {
	inner coreserve.BrowserSessionResolver
}

func (r *memoBrowserSessionResolver) ResolveBrowserSession(ctx context.Context, sessionHash, csrfHash string, requireCSRF bool, now time.Time) (coreserve.AuthContext, bool, error) {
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

// MemoizeUnifiedAuthDeps wraps deps' scoped-token and browser-session resolvers
// so repeated WrapCoreAuth evaluations within the same serveUnifiedGate HTTP
// request (for example, an outer route gate followed by an inner
// NewCoreServeMux) invoke each underlying resolver at most once. Calls outside
// serveUnifiedGate carry no request memo and resolve directly.
func MemoizeUnifiedAuthDeps(deps coreserve.CoreServeDeps) coreserve.CoreServeDeps {
	if deps.ScopedTokenResolver != nil {
		if _, already := deps.ScopedTokenResolver.(*memoScopedTokenResolver); !already {
			deps.ScopedTokenResolver = &memoScopedTokenResolver{inner: deps.ScopedTokenResolver}
		}
	}
	if deps.BrowserSessionResolver != nil {
		if _, already := deps.BrowserSessionResolver.(*memoBrowserSessionResolver); !already {
			deps.BrowserSessionResolver = &memoBrowserSessionResolver{inner: deps.BrowserSessionResolver}
		}
	}
	return deps
}

// UnifiedAuthEnvVar enables P5 unified authentication across all compute
// lanes and zero-relay credential routing. Only "1" or "true" (trimmed,
// case-insensitive) activates unified auth; default is OFF so legacy
// tests keep their exact shared-key/relay behavior.
const UnifiedAuthEnvVar = "ESHU_API_UNIFIED_AUTH"

// parseBoolEnvFlag reports whether getenv(envVar) is "1" or "true"
// (trimmed, case-insensitive). A nil getenv defaults to os.Getenv.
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

// WithUnifiedAuthDeps attaches the shared coreserve CoreServeDeps (API key,
// scoped-token/OIDC resolver, browser-session resolver, governance audit,
// governance posture, and cookie security mode) used by WrapCoreAuth across
// unified gates.
func (s *Server) WithUnifiedAuthDeps(deps coreserve.CoreServeDeps) *Server {
	cp := MemoizeUnifiedAuthDeps(deps)
	s.unifiedAuthDeps = &cp
	return s
}

// WithLocalReadyCheck installs the backend readiness probe run by /readyz.
func (s *Server) WithLocalReadyCheck(fn func(context.Context) error) *Server {
	s.localReadyCheck = fn
	return s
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
		r = r.WithContext(withUnifiedAuthRequestMemo(r.Context()))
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
