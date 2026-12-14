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
)

// Auth-G7a L1 boot (eshu-hq/eshu-api#606, G6/G7 ruling sections 1, 2, 3,
// 5 and 7): with the compute flag on, the shared auth chain built by the G2
// step, and the saml_login pool configured, the boot builds another
// coreserve NewCoreServeMux and hands it to the G7 seam
// (api/auth_g7_seam.go), which serves it for the three SAML routes only
// (metadata, login, ACS).
//
//   - Handlers: a BuildAuthWiring over the saml_login pool (role
//     eshu_api_authlib_saml_login: column-level grants on the AuthnRequest
//     and replay ledgers, the provider-config login reads, the subject
//     resolution joins, and the browser-session mint; census
//     docs/decisions/auth-g7a-census.md). The ACS mints the session through
//     the wiring's browser-session adapter over that same pool.
//   - SAML is env-gated inside the wiring (core
//     internal/core/auth/adapters_saml.go newCoreSAMLHandler, #12774):
//     ESHU_AUTH_SAML_ENABLED parses with strconv.ParseBool; false disables
//     SAML even with ESHU_SAML_PROVIDERS_JSON set, true activates it with
//     no env providers (DB-backed providers only), an unparsable value
//     fails startup, and unset leaves a non-empty ESHU_SAML_PROVIDERS_JSON
//     alone to activate it (authG7aSAMLLive). Inactive, the mounted routes
//     answer the library's own 503. Every wave's wiring reads both, so a
//     malformed value fails the G2 wiring and refuses the whole boot. The
//     satellite must carry the same SAML environment as core.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore, auth_g4_audit.go,
//     reused unchanged) around a NewGovernanceAuditStore over the AUDIT
//     pool, so the ACS login row (appended on every outcome) survives an
//     expired request, counts on the shared audit counter, and never
//     touches the saml_login role (which holds nothing on
//     governance_audit_events).
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go). No SAML route needs a credential;
//     the chain only sees what the client sends.
//   - State lives in Postgres only (AuthnRequest rows with a 5 minute TTL,
//     one-shot consume, and replay keys), so a login started on one replica
//     completes on another. Every auth library pool is primary-pinned
//     (authwrite.Open opens each through adminwrite.OpenPinned).
//   - Any precondition absent (the saml_login DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the three routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable and the routes (from api.AuthG7aRoutes).
//     Except when the SAML environment activates SAML: then the boot fails
//     (buildAuthG7a) naming the flag, the activating variable, and every
//     absent variable, never a value, instead of WARNing unmounted.
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_saml_login beside the other auth library pools.

// authG7aSAMLLoginPoolLabel is the saml_login pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG7aSAMLLoginPoolLabel = "auth_library_saml_login"

// authSAMLProvidersEnv is core's SAML provider list variable (core
// internal/core/auth/env.go coreEnvSAMLProvidersJSON). Non-empty with
// ESHU_AUTH_SAML_ENABLED unset, every wiring builds a SAML handler, which
// needs a database.
const authSAMLProvidersEnv = "ESHU_SAML_PROVIDERS_JSON"

// authSAMLEnabledEnv is core's SAML activation switch (core
// internal/core/auth/env.go coreEnvAuthSAMLEnabled, #12774), parsed with
// strconv.ParseBool. True, every wiring builds a SAML handler even with no
// provider JSON, which needs a database.
const authSAMLEnabledEnv = "ESHU_AUTH_SAML_ENABLED"

// authG7aSAMLLive reports whether the SAML environment activates SAML,
// mirroring core newCoreSAMLHandler: a set ESHU_AUTH_SAML_ENABLED decides
// (true on, false off even with provider JSON), and unset defers to a
// non-empty ESHU_SAML_PROVIDERS_JSON. Both values are trimmed, as core's
// EnvOrEmpty trims. An unparsable switch is an error naming the variable,
// never its value.
func authG7aSAMLLive(getenv func(string) string) (bool, error) {
	if raw := strings.TrimSpace(getenv(authSAMLEnabledEnv)); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return false, fmt.Errorf("eshu-api: %s on: %s is not a boolean", api.AuthComputeEnvVar, authSAMLEnabledEnv)
		}
		return enabled, nil
	}
	return strings.TrimSpace(getenv(authSAMLProvidersEnv)) != "", nil
}

// authG7aSAMLActivator names the variable that activated SAML, for the
// fail-fast boot error: the switch when it is set, else the provider list.
func authG7aSAMLActivator(getenv func(string) string) string {
	if strings.TrimSpace(getenv(authSAMLEnabledEnv)) != "" {
		return authSAMLEnabledEnv
	}
	return authSAMLProvidersEnv
}

// authLibraryProbeGetenv is the environment the flag-ON boot's first,
// database-less BuildAuthWiring reads (auth_library_boot.go). That probe
// refuses any provider-login configuration, because every login handler
// needs Postgres: the upstream adapters refuse a nil database before any
// nil-client substitution, so a live login variable on the DB-nil probe
// refuses the whole boot. Each login family hides its activation
// variables from the probe once its wave can serve it, and the wave
// wirings, which all have a database, parse them instead (a malformed
// value then refuses the boot at the G2 wiring): SAML hides
// ESHU_SAML_PROVIDERS_JSON and ESHU_AUTH_SAML_ENABLED behind the
// saml_login pool (auth-G7a), and
// OIDC/GitHub hide exactly their four activation variables behind the
// oauth_login pool (auth-G7b, auth_g7b_boot.go). The two hides compose
// independently; without the family's pool the probe sees its variables
// and refuses the boot as before. Wave wirings that receive a database
// with no login client build no login handler: those routes answer the
// library's own 503 (census docs/decisions/auth-g7b-census.md).
func authLibraryProbeGetenv(getenv func(string) string, pools *authwrite.Pools) func(string) string {
	_, haveSAML := pools.DB(authwrite.SAMLLogin)
	_, haveOAuth := pools.DB(authwrite.OAuthLogin)
	if !haveSAML && !haveOAuth {
		return getenv
	}
	return func(key string) string {
		if haveSAML && (key == authSAMLProvidersEnv || key == authSAMLEnabledEnv) {
			return ""
		}
		if haveOAuth && authG7bIsIdPEnv(key) {
			return ""
		}
		return getenv(key)
	}
}

// buildAuthG7a builds the G7a library mux onto lib when its preconditions
// hold, and leaves lib.g7a nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
//
// An active SAML environment (authG7aSAMLLive) with G7a otherwise
// unmounted fails the boot (eshu-hq/eshu-api#606 3b): WARN+nil would
// report SAML as merely dark while the environment promises it. The error
// names the flag, the activating variable, and every absent variable
// (never a value).
func buildAuthG7a(lib *libraryAuth, in authLibraryInputs) error {
	samlLive, err := authG7aSAMLLive(in.getenv)
	if err != nil {
		return err
	}
	samlLogin, haveSAMLLogin := in.pools.DB(authwrite.SAMLLogin)
	if !haveSAMLLogin || lib.chain == nil {
		if samlLive {
			return fmt.Errorf("eshu-api: %s on: %s activates SAML but auth-G7a is not mounted (%s); unset it or configure every absent variable",
				api.AuthComputeEnvVar, authG7aSAMLActivator(in.getenv), strings.Join(authG7aAbsent(in, haveSAMLLogin), ", "))
		}
		warnAuthG7aUnmounted(in.log, authG7aAbsent(in, haveSAMLLogin))
		return nil
	}
	store, err := authG7aAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G7a", db: samlLogin, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.SAMLLogin: authG7aSAMLLoginPoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g7a = authG7aMux{Handler: mux, samlEnv: samlLive}
	return nil
}

// authG7aMux is the G7a library mux as mounted: the mux itself, served
// unchanged, plus whether the SAML environment activated SAML at boot
// (authG7aSAMLLive), for the wiring info line.
type authG7aMux struct {
	http.Handler
	samlEnv bool
}

// authG7aAuditStore builds the G7a wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG7aAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G7a governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G7a: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG7aAbsent names every variable whose absence leaves G7a unmounted,
// in a fixed order: the saml_login DSN, the two G2 DSNs, then ESHU_API_KEY
// when no enforcement source is set. It names variables, never values.
func authG7aAbsent(in authLibraryInputs, haveSAMLLogin bool) []string {
	var absent []string
	if !haveSAMLLogin {
		absent = append(absent, authwrite.SAMLLoginDSNEnv)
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

// warnAuthG7aUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G7a unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG7aRoutes).
func warnAuthG7aUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG7aUnmountedPrefix+": the saml_login, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG7aRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG7aUnmountedPrefix opens the G7a unmounted WARN message.
const authG7aUnmountedPrefix = "auth-G7a routes are not mounted"

// authG7aLogAttrs returns the G7a key-value pairs for the library wiring
// info line: whether the mux is mounted, and whether the SAML environment
// activates its handlers (false means the mounted routes answer the
// library's own 503).
func (lib *libraryAuth) authG7aLogAttrs() []any {
	mounted, _ := lib.g7a.(authG7aMux)
	return []any{"auth_g7a_mounted", lib.g7a != nil, "auth_g7a_saml_env", mounted.samlEnv}
}
