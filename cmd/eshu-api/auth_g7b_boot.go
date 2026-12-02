// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/idpegress"
)

// Auth-G7b L1 boot (eshu-hq/eshu-api#609, G6/G7 ruling sections 1, 2, 3,
// and 7): with the compute flag on, the shared auth chain built by the G2
// step, and the oauth_login pool configured, the boot builds another
// coreserve NewCoreServeMux and hands it to the G7 seam
// (api/auth_g7_seam.go), which serves it for the four G7b OIDC and GitHub
// login routes only (#189 login, #188 callback, #185 GitHub login, #184
// GitHub callback).
//
//   - Handlers: a BuildAuthWiring over the oauth_login pool (role
//     eshu_api_authlib_oauth_login, column-level grants; census
//     docs/decisions/auth-g7b-census.md), reading the DEK
//     (ESHU_AUTH_SECRET_ENC_KEY) through in.getenv exactly as every
//     earlier wave does; the login start upserts the provider config and
//     writes the state row, the callback consumes it exactly once and
//     opens the sealed_secret.
//   - Egress: the login start and callback are unauthenticated, so anyone
//     can trigger pod egress to the operator-stored issuer and GitHub
//     endpoints; the guard bar is therefore at least the G6d probe's
//     (#603, #606). The upstream login-path injectable HTTP client seam
//     (core auth wiring Deps.LoginHTTPClient, pinned go/coreserve
//     v0.6.1 — eshu#11862 covered the testers only) is fed by the strict
//     internal/idpegress login client this step builds, without which
//     the mux stays unbuilt; enforced egress is provided by merged
//     eshu-hq/eshu-api#619. The live roll waits on the egress policy of
//     eshu-hq/eshu-api#484. Every other wave's wiring receives a nil
//     login client, so it builds no login handler and never falls back
//     to http.DefaultClient.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a
//     NewGovernanceAuditStore over the AUDIT pool, so a callback append
//     survives an expired request and never touches the oauth_login
//     role.
//   - Chain: the G2 step's chain, shared and unchanged. State lives in
//     Postgres only, and every auth library pool is primary-pinned, so a
//     login started on one replica completes on another.
//   - Mount: full preconditions (pools, chain, login client) mount
//     regardless of IdP environment; the IdP variables only decide
//     whether the library's own login handlers are configured or answer
//     their own 503. The DB-nil boot probe never sees the four OAuth
//     activation variables once the oauth_login pool exists
//     (authLibraryProbeGetenv, auth_g7a_boot.go).
//   - Fail-fast: a live IdP configuration (either family) with any mount
//     precondition absent — the oauth_login pool, the chain, or the
//     login client — refuses the boot, naming the flag, the live
//     variables, and every absent variable, never a value. A broken
//     guard under a live IdP is a boot error, not WARN+503: the operator
//     promised login, and a silently dark lane is the PR #624 failure
//     mode. This is the one deliberate divergence from the G6d mirror.
//   - Anything else absent leaves the mux unbuilt: the four routes
//     answer the G1 local 503, never the relay, and the boot logs one
//     WARN naming every absent variable (and the guard, when the client
//     is what is missing) and the routes (from api.AuthG7bRoutes).
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_oauth_login beside the other auth library pools.

// authG7bOAuthLoginPoolLabel is the oauth_login pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG7bOAuthLoginPoolLabel = "auth_library_oauth_login"

// authG7bEgressGuardStrict is the boot-line guard state when the G7b
// login client is the strict idpegress client.
const authG7bEgressGuardStrict = "strict"

// authG7bGuardAbsent names the missing guard in the unmounted WARN, the
// live-IdP boot error, and the boot line when the login client cannot be
// built. The guard is not an environment variable, so it reads as a
// reason, not a variable.
const authG7bGuardAbsent = "the G7b login client (internal/idpegress)"

// authG7bOIDCIdPEnv are the OIDC liveness variables (core
// internal/core/auth/env.go at the pin: ESHU_AUTH_OIDC_ENABLED,
// ESHU_AUTH_OIDC_CONFIG_FILE). Either one live means the operator
// configured OIDC login as live.
var authG7bOIDCIdPEnv = []string{"ESHU_AUTH_OIDC_ENABLED", "ESHU_AUTH_OIDC_CONFIG_FILE"}

// authG7bGitHubIdPEnv are the GitHub liveness variables (core
// internal/core/auth/env.go at the pin: ESHU_AUTH_GITHUB_ENABLED,
// ESHU_AUTH_GITHUB_CONFIG_FILE).
var authG7bGitHubIdPEnv = []string{"ESHU_AUTH_GITHUB_ENABLED", "ESHU_AUTH_GITHUB_CONFIG_FILE"}

// authG7bIsIdPEnv reports whether key is one of the four OAuth activation
// variables the DB-nil probe hides behind the oauth_login pool
// (authLibraryProbeGetenv).
func authG7bIsIdPEnv(key string) bool {
	for _, names := range [][]string{authG7bOIDCIdPEnv, authG7bGitHubIdPEnv} {
		for _, name := range names {
			if key == name {
				return true
			}
		}
	}
	return false
}

// authG7bNewLoginClient builds the G7b login client: the strict
// idpegress guarded client, handed to the wiring's OIDC and GitHub login
// connectors. Tests override it to simulate a refused guard (nil or
// error) or to run fixtures against the in-process mock IdP; the
// override lives in _test.go only, never behind an environment variable,
// so the shipped binary always builds the strict client.
var authG7bNewLoginClient = func() (*http.Client, error) {
	return idpegress.NewLoginClient(), nil
}

// buildAuthG7b builds the G7b library mux onto lib when its preconditions
// hold, and leaves lib.g7b nil otherwise. It runs after buildAuthG2
// (which builds the chain). On error the caller shuts the telemetry
// down.
//
// A live IdP configuration with any precondition absent fails the boot
// instead of leaving G7b silently unmounted (the live check runs on
// every unmounted path, so missing pools cannot bypass it). The login
// client is built only in the mount branch, after the pools and chain
// check.
func buildAuthG7b(lib *libraryAuth, in authLibraryInputs) error {
	oauthLogin, haveOAuth := in.pools.DB(authwrite.OAuthLogin)
	if !haveOAuth || lib.chain == nil {
		absent := authG7bAbsent(in, haveOAuth)
		lib.g7bGuard = "unmounted:" + strings.Join(absent, ",")
		if live := authG7bLiveIdP(in); len(live) > 0 {
			return fmt.Errorf("eshu-api: %s on: %s is set but auth-G7b is not mounted (%s); unset it or configure every absent variable",
				api.AuthComputeEnvVar, strings.Join(live, ", "), strings.Join(absent, ", "))
		}
		warnAuthG7bUnmounted(in.log, absent)
		return nil
	}
	login, err := authG7bNewLoginClient()
	if err != nil || login == nil {
		absent := append(authG7bAbsent(in, haveOAuth), authG7bGuardAbsent)
		lib.g7bGuard = "unmounted:" + authG7bGuardAbsent
		if live := authG7bLiveIdP(in); len(live) > 0 {
			return fmt.Errorf("eshu-api: %s on: %s is set but auth-G7b is not mounted (%s); unset it or configure every absent variable",
				api.AuthComputeEnvVar, strings.Join(live, ", "), strings.Join(absent, ", "))
		}
		warnAuthG7bUnmounted(in.log, absent)
		return nil
	}
	store, err := authG7bAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G7b", db: oauthLogin, audit: store, loginClient: login})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.OAuthLogin: authG7bOAuthLoginPoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g7bGuard = authG7bEgressGuardStrict
	lib.g7b = mux
	return nil
}

// authG7bAuditStore builds the G7b wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG7bAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G7b governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G7b: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG7bLiveIdP names the IdP liveness variables that read as live: an
// *_ENABLED that parses true (core uses strconv.ParseBool) or a non-blank
// *_CONFIG_FILE. Explicit false-y values and blank paths are not live.
func authG7bLiveIdP(in authLibraryInputs) []string {
	var live []string
	for _, name := range append(append([]string{}, authG7bOIDCIdPEnv...), authG7bGitHubIdPEnv...) {
		raw := in.getenv(name)
		if strings.HasSuffix(name, "_ENABLED") {
			if on, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil && on {
				live = append(live, name)
			}
			continue
		}
		if strings.TrimSpace(raw) != "" {
			live = append(live, name)
		}
	}
	return live
}

// authG7bAbsent names every variable whose absence leaves G7b unmounted,
// in a fixed order: the oauth_login DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG7bAbsent(in authLibraryInputs, haveOAuth bool) []string {
	var absent []string
	if !haveOAuth {
		absent = append(absent, authwrite.OAuthLoginDSNEnv)
	}
	for _, pool := range []authwrite.Pool{authwrite.Session, authwrite.Audit} {
		if _, ok := in.pools.DB(pool); !ok {
			absent = append(absent, pool.DSNEnv())
		}
	}
	if noEnforcementSource(in) {
		absent = append(absent, apiKeyEnvVar)
	}
	return absent
}

// warnAuthG7bUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G7b unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG7bRoutes).
func warnAuthG7bUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG7bUnmountedPrefix+": the oauth_login, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG7bRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG7bUnmountedPrefix opens the G7b unmounted WARN message.
const authG7bUnmountedPrefix = "auth-G7b routes are not mounted"

// authG7bLogAttrs returns the G7b key-value pairs for the library wiring
// info line: the mount flag and the egress-guard state (strict when the
// mux mounts with the idpegress login client, or the unmounted reason).
func (lib *libraryAuth) authG7bLogAttrs() []any {
	guard := lib.g7bGuard
	if guard == "" {
		guard = "unmounted:the G7b library was never built"
	}
	return []any{"auth_g7b_mounted", lib.g7b != nil, "auth_g7b_egress_guard", guard}
}
