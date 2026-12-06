// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G2 L1 boot (eshu-hq/eshu-api#514, arbiter ruling on epic #69):
// with the compute flag on and BOTH auth library pools configured, the
// boot builds exactly one coreserve NewCoreServeMux and hands it to the
// G2 seam (api/auth_g2_wave.go), which serves it for the three
// session/self reads and their trailing-slash twins only.
//
//   - The mux gets DB, Graph, and Getenv nil, so every non-auth handler
//     it holds stays fail-closed. Its auth chain judges every credential
//     class: the shared key, scoped tokens resolved over the session
//     pool (BuildScopedTokenAuth), and browser sessions resolved over the
//     session pool (NewBrowserSessionResolver).
//   - The auth-family handlers come from a BuildAuthWiring over the
//     session pool; the governance audit store and its appender sit on
//     the audit pool, behind the counting decorator
//     (countingAuditAppender), because the library discards append
//     errors.
//   - A pool absent leaves the mux unbuilt and the G2 routes answer the
//     G1 local 503: never a nil-database library, which would 401 valid
//     cookies. With the flag on, either or both DSNs unset logs one WARN
//     at boot naming every absent variable: on an image at or past this
//     change the three routes that relay today turn into 503s.
//   - No enforcement source (an empty ESHU_API_KEY and no scoped-token
//     file) also leaves the mux unbuilt, with one WARN naming
//     ESHU_API_KEY: the library would open dev-mode reads where the
//     flag-off D8 gate fails closed. When a DSN is also absent, that
//     same single WARN names ESHU_API_KEY next to the DSN variables.
//   - OIDC bearer resolution stays dark after G2: ESHU_AUTH_RESOURCE_URI
//     set together with both pools refuses the boot instead of letting
//     the library start judging OIDC bearers.
//
// The chain, the mux, and the pool telemetry come from the shared builder
// (cmd/eshu-api/auth_mux_build.go); this file keeps only the G2 pool
// preconditions, the G2 WARN, and the G2 pool labels.
//
// Shutdown: the mux holds no closer of its own. The drain closes the
// OTEL providers first and then the auth library pools, after the last
// handler returned ((*boot).closers).

// oidcBearerAudienceEnv is the core variable that switches the OIDC
// bearer resolver on inside BuildScopedTokenAuth.
const oidcBearerAudienceEnv = "ESHU_AUTH_RESOURCE_URI"

// Pool labels on the eshu_api_db_pool_* gauges (closed set, code
// constants).
const (
	authG2SessionPoolLabel = "auth_library_session"
	authG2AuditPoolLabel   = "auth_library_audit"
)

// buildAuthG2 builds the G2 library mux onto lib when both pools are
// configured, and leaves lib.g2 nil otherwise. It also leaves the shared
// auth chain on lib.chain for the later waves. On error the caller shuts
// the telemetry down.
func buildAuthG2(lib *libraryAuth, in authLibraryInputs) error {
	session, haveSession := in.pools.DB(authwrite.Session)
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	if !haveSession || !haveAudit {
		var absent []string
		if !haveSession {
			absent = append(absent, authwrite.SessionDSNEnv)
		}
		if !haveAudit {
			absent = append(absent, authwrite.AuditDSNEnv)
		}
		reason := "both auth library DSNs are required"
		// Name the second cause in the same single WARN: the chain below
		// never runs without pools, so an operator who only fixed the DSNs
		// would meet a second unmounted boot for the empty key.
		if noEnforcementSource(in) {
			absent = append(absent, apiKeyEnvVar)
			reason += " and " + noEnforcementReason
		}
		if in.unifiedAuth {
			return fmt.Errorf("eshu-api: %s on requires both %s and %s (%s)",
				api.UnifiedAuthEnvVar, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, strings.Join(absent, ", "))
		}
		warnAuthG2Unmounted(in.log, reason, absent)
		return nil
	}
	if !in.unifiedAuth && strings.TrimSpace(in.getenv(oidcBearerAudienceEnv)) != "" {
		return fmt.Errorf("eshu-api: %s on: %s cannot be set while %s and %s are set: OIDC bearer resolution stays dark until its own wave; unset it",
			api.AuthComputeEnvVar, oidcBearerAudienceEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv)
	}
	store := coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log)
	chain, err := buildAuthLibraryChain(lib, in, session, store)
	if err != nil {
		return err
	}
	// The guard sits at the chain build, which later waves reuse: with no
	// enforcement source the chain is nil. Never widen access on the flip:
	// leave G2 unmounted.
	if chain == nil {
		if in.unifiedAuth {
			return fmt.Errorf("eshu-api: %s on: %s (%s, %s, or %s)",
				api.UnifiedAuthEnvVar, noEnforcementReason, apiKeyEnvVar, scopedTokensFileEnv, oidcBearerAudienceEnv)
		}
		warnAuthG2Unmounted(in.log, noEnforcementReason, []string{apiKeyEnvVar})
		return nil
	}
	mux, wiring, err := buildAuthLibraryMux(lib, in, chain, authMuxClass{wave: "auth-G2", db: session, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.Session: authG2SessionPoolLabel,
		authwrite.Audit:   authG2AuditPoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.wiring = wiring
	lib.chain = chain
	lib.g2 = mux
	return nil
}

// warnAuthG2Unmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G2 unmounted. The flag is shared with G1, so this fires once at
// boot and never per request: the serving lane answers the local 503
// silently (api/auth_g2_wave.go). absent names variables, never values.
func warnAuthG2Unmounted(log *slog.Logger, reason string, absent []string) {
	log.Warn("auth-G2 routes are not mounted: "+reason+
		"; GET "+strings.Join(authG2RoutePaths, ", GET ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG2RoutePaths are the three G2 reads the unmounted WARN names.
var authG2RoutePaths = []string{"/api/v0/auth/browser-session", "/api/v0/auth/sessions", "/api/v0/auth/profile"}
