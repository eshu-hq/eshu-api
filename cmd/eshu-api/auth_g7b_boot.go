// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G7b L1 boot (eshu-hq/eshu-api#609, G6/G7 ruling sections 1, 2, 3,
// and 7): with the compute flag on, the shared auth chain built by the G2
// step, and the oauth_login pool configured, the boot would build another
// coreserve NewCoreServeMux and hand it to the G7 seam
// (api/auth_g7_seam.go), which serves it for the four G7b OIDC and GitHub
// login routes only (#189 login, #188 callback, #185 GitHub login, #184
// GitHub callback).
//
// The mountable form is blocked at coreserve v0.3.0: the pinned core
// (github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661) has no
// login-path injectable HTTP client seam (core/internal/core/auth/wiring.go
// Deps carries no HTTPClient/Transport field; oidclogin/connector.go runs
// oidc.NewProvider with no ClientContext and exchanges on the ambient
// context; githublogin/connector.go dials its own &http.Client{}), and
// this repo has no internal/idpegress guard yet. A fetch-capable G7b mux
// would let anyone trigger pod egress to operator-stored issuer and GitHub
// endpoints from the unauthenticated login start and callback, so this
// leaf stays fail-closed:
//
//   - Handlers (mountable form, blocked): a BuildAuthWiring over the
//     oauth_login pool (role eshu_api_authlib_oauth_login, column-level
//     grants; census docs/decisions/auth-g7b-census.md), reading the DEK
//     (ESHU_AUTH_SECRET_ENC_KEY) through in.getenv exactly as every
//     earlier wave does; the login start upserts the provider config and
//     writes the state row, the callback consumes it exactly once and
//     opens the sealed_secret. GovernanceAudit is the G4 decorator
//     (authG4AuditStore, auth_g4_audit.go, reused unchanged) around a
//     NewGovernanceAuditStore over the AUDIT pool. Chain: the G2 step's
//     chain, shared and unchanged. Read-your-writes holds because every
//     auth library pool is primary-pinned.
//   - Fail-fast: flag on with either IdP family configured as live refuses
//     the boot, with or without the oauth_login pool and chain, naming the
//     flag and the guard requirement (never a DSN or secret value). WARN+nil
//     is forbidden here: an operator who configured login as live must learn
//     at boot that no login mux is serving.
//   - Anything else leaves the mux unbuilt: the four routes answer the G1
//     local 503, never the relay, and the boot logs one WARN naming every
//     absent variable and the guard requirement (from api.AuthG7bRoutes,
//     so the operator-facing list cannot drift from the seam).
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_oauth_login beside the other auth library pools when
//     the mountable form lands.

// The mountable form registers the oauth_login pool gauges and
// connect-failure rows under the auth_library_oauth_login pool label
// (closed set, code constant) beside the other auth library pools.

// authG7bGuardRequirement names the unsatisfiable mount precondition in
// boot errors and the unmounted WARN. It is a capability, never a variable
// value: the upstream login-path injectable HTTP client seam (modeled on
// eshu#11862, which covers testers only) plus this repo's
// internal/idpegress guard, landed together with a coreserve pin bump.
const authG7bGuardRequirement = "guarded-login-egress-client"

// authG7bOIDCIdPEnv are the OIDC liveness variables (core
// internal/core/auth/env.go at the pin: ESHU_AUTH_OIDC_ENABLED,
// ESHU_AUTH_OIDC_CONFIG_FILE). Either one live means the operator
// configured OIDC login as live.
var authG7bOIDCIdPEnv = []string{"ESHU_AUTH_OIDC_ENABLED", "ESHU_AUTH_OIDC_CONFIG_FILE"}

// authG7bGitHubIdPEnv are the GitHub liveness variables (core
// internal/core/auth/env.go at the pin: ESHU_AUTH_GITHUB_ENABLED,
// ESHU_AUTH_GITHUB_CONFIG_FILE).
var authG7bGitHubIdPEnv = []string{"ESHU_AUTH_GITHUB_ENABLED", "ESHU_AUTH_GITHUB_CONFIG_FILE"}

// buildAuthG7b leaves the G7b library mux unbuilt: the guarded login egress
// client precondition is unsatisfiable at coreserve v0.3.0, so lib.g7b
// stays nil on every path. It runs after buildAuthG2 (which builds the
// chain). On error the caller shuts the telemetry down.
func buildAuthG7b(lib *libraryAuth, in authLibraryInputs) error {
	// The live-IdP refusal runs first: any live IdP variable refuses the
	// boot even when pools or the chain are absent, so a live-looking
	// operator config can never boot silently unmounted (reviewd P2 on
	// PR #624).
	if live := authG7bLiveIdP(in); len(live) > 0 {
		return fmt.Errorf("eshu-api: %s on: auth-G7b needs the %s (upstream login-path injectable HTTP client plus internal/idpegress, eshu-hq/eshu-api#609); %s is set, so the OIDC and GitHub login routes stay unmounted: unset %s or leave them unmounted",
			api.AuthComputeEnvVar, authG7bGuardRequirement, strings.Join(live, ", "), strings.Join(live, ", "))
	}
	_, haveOAuth := in.pools.DB(authwrite.OAuthLogin)
	if !haveOAuth || lib.chain == nil {
		warnAuthG7bUnmounted(in.log, authG7bAbsent(in, haveOAuth))
		return nil
	}
	warnAuthG7bUnmounted(in.log, []string{authG7bGuardRequirement})
	return nil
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
	absent = append(absent, authG7bGuardRequirement)
	return absent
}

// warnAuthG7bUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G7b unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG7bRoutes).
func warnAuthG7bUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG7bUnmountedPrefix+": the oauth_login, session, and audit auth library DSNs, an auth enforcement source, and the guarded login egress client are required"+
		"; "+strings.Join(api.AuthG7bRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG7bUnmountedPrefix opens the G7b unmounted WARN message.
const authG7bUnmountedPrefix = "auth-G7b routes are not mounted"

// authG7bLogAttrs returns the G7b key-value pair for the library wiring
// info line. False until the mountable form lands, so the line keeps its
// key while the lane stays unmounted.
func (lib *libraryAuth) authG7bLogAttrs() []any {
	return []any{"auth_g7b_mounted", lib.g7b != nil}
}
