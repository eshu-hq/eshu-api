// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/auth"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
	"github.com/eshu-hq/eshu-api/internal/query"
)

// unifiedReadyTimeout bounds backend readiness pings under /readyz in
// standalone zero-relay mode, matching api.readyProbeTimeout.
const unifiedReadyTimeout = 2 * time.Second

// unifiedAuthBoot holds the single shared local auth chain built at boot from
// libraryAuth (the cohesive auth writer and audit pools, #889) when
// ESHU_API_UNIFIED_AUTH=1. Zero additional pools are opened.
type unifiedAuthBoot struct {
	apiKey        string
	scoped        auth.ScopedTokenChain
	sessions      authhttp.BrowserSessionResolver
	audit         authhttp.GovernanceAuditAppender
	governance    authhttp.GovernanceStatusConfig
	cookieSecure  authhttp.CookieSecureMode
	bootstrapMode string
	log           *slog.Logger
}

func (b *boot) unifiedAuthBoot() *unifiedAuthBoot {
	if b == nil {
		return nil
	}
	return b.unifiedAuth
}

func newUnifiedAuthBoot(lib *libraryAuth, apiKey string, log *slog.Logger) *unifiedAuthBoot {
	if lib == nil || lib.chain == nil {
		return nil
	}
	return &unifiedAuthBoot{
		apiKey:        apiKey,
		scoped:        lib.chain.scoped,
		sessions:      lib.chain.sessions,
		audit:         lib.chain.audit,
		governance:    lib.governance,
		cookieSecure:  lib.cookieSecure,
		bootstrapMode: lib.bootstrapMode,
		log:           log,
	}
}

func (u *unifiedAuthBoot) localAuthDeps() authhttp.AuthMiddlewareDeps {
	if u == nil {
		return authhttp.AuthMiddlewareDeps{}
	}
	return api.MemoizeLocalAuthDeps(authhttp.AuthMiddlewareDeps{
		APIKey:                    u.apiKey,
		ScopedTokenResolver:       u.scoped.Resolver,
		BrowserSessionResolver:    u.sessions,
		AuthEnforcementConfigured: u.scoped.EnforcementConfigured,
		Governance:                u.governance,
		GovernanceAudit:           u.audit,
		CookieSecure:              u.cookieSecure,
	})
}

func (u *unifiedAuthBoot) coreServeDeps() query.CoreServeDeps {
	if u == nil {
		return query.CoreServeDeps{}
	}
	local := u.localAuthDeps()
	return query.CoreServeDeps{
		APIKey:                    local.APIKey,
		ScopedTokenResolver:       local.ScopedTokenResolver,
		BrowserSessionResolver:    local.BrowserSessionResolver,
		AuthEnforcementConfigured: local.AuthEnforcementConfigured,
		Governance:                local.Governance,
		GovernanceAudit:           local.GovernanceAudit,
		CookieSecure:              local.CookieSecure,
		BootstrapMode:             u.bootstrapMode,
		Logger:                    u.log,
	}
}

func applyUnifiedAuthDeps(u *unifiedAuthBoot, deps query.CoreServeDeps) query.CoreServeDeps {
	if u == nil {
		return deps
	}
	bridged := u.coreServeDeps()
	deps.APIKey = bridged.APIKey
	deps.ScopedTokenResolver = bridged.ScopedTokenResolver
	deps.BrowserSessionResolver = bridged.BrowserSessionResolver
	deps.AuthEnforcementConfigured = bridged.AuthEnforcementConfigured
	deps.Governance = bridged.Governance
	deps.GovernanceAudit = bridged.GovernanceAudit
	deps.CookieSecure = bridged.CookieSecure
	if deps.BootstrapMode == "" {
		deps.BootstrapMode = u.bootstrapMode
	}
	if deps.Logger == nil {
		deps.Logger = u.log
	}
	return deps
}

func newCoreServeMuxWithUnified(u *unifiedAuthBoot, deps query.CoreServeDeps) (http.Handler, error) {
	return query.NewCoreServeMux(applyUnifiedAuthDeps(u, deps))
}

func newUnifiedMuxBuilder(u *unifiedAuthBoot, build func(query.CoreServeDeps) (http.Handler, error)) func(query.CoreServeDeps) (http.Handler, error) {
	if build == nil {
		build = query.NewCoreServeMux
	}
	return func(deps query.CoreServeDeps) (http.Handler, error) {
		return build(applyUnifiedAuthDeps(u, deps))
	}
}

func laneEnforcementConfigured(u *unifiedAuthBoot, apiKey string) bool {
	if u != nil {
		return u.scoped.EnforcementConfigured
	}
	return apiKey != ""
}

// applyUnifiedAuthBoot wires P5 unified authentication onto srv when
// ESHU_API_UNIFIED_AUTH is enabled. It reuses the single shared chain in lib
// without opening any extra database pool.
func applyUnifiedAuthBoot(b *boot, srv *api.Server, getenv func(string) string, apiKey string, lib *libraryAuth, log *slog.Logger) error {
	unifiedOn := api.UnifiedAuthEnabled(getenv)
	srv.WithUnifiedAuth(unifiedOn)
	if !unifiedOn {
		return nil
	}
	unified := newUnifiedAuthBoot(lib, apiKey, log)
	if unified == nil {
		return fmt.Errorf("eshu-api: %s on: unified auth chain was not initialized", api.UnifiedAuthEnvVar)
	}
	if b != nil {
		b.unifiedAuth = unified
	}
	srv.WithLocalUnifiedAuthDeps(unified.localAuthDeps()).
		WithLocalReadyCheck(unifiedReadyCheck(b))
	if log != nil {
		log.Info("unified auth chain enabled across compute lanes",
			"flag", api.UnifiedAuthEnvVar,
			"enforcement_configured", unified.scoped.EnforcementConfigured)
	}
	return nil
}

func unifiedReadyCheck(b *boot) func(context.Context) error {
	return func(ctx context.Context) error {
		if b == nil || b.authPools == nil {
			return fmt.Errorf("auth pools are not configured")
		}
		probeCtx, cancel := context.WithTimeout(ctx, unifiedReadyTimeout)
		defer cancel()
		for _, check := range []struct {
			name string
			db   func() (*sql.DB, bool)
		}{
			{"auth_write", b.authPools.DB},
			{"audit_write", b.authPools.AuditDB},
		} {
			db, ok := check.db()
			if !ok || db == nil {
				return fmt.Errorf("auth pool %s is not configured", check.name)
			}
			if err := db.PingContext(probeCtx); err != nil {
				return fmt.Errorf("auth pool %s not ready: %w", check.name, err)
			}
		}
		return nil
	}
}
