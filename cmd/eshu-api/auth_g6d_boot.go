// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/idpegress"
)

// Auth-G6d L1 boot (eshu-hq/eshu-api#603, G6/G7 ruling sections 1, 2, 3,
// 4 and 7): with the compute flag on, the shared auth chain built by the
// G2 step, and the provider_probe pool configured, the boot builds another
// coreserve NewCoreServeMux and hands it to the G6 seam
// (api/auth_g6_seam.go), which serves it for the two G6d provider-config
// probe routes only (enable and test-connection).
//
//   - Handlers: a BuildAuthWiring over the provider_probe pool (role
//     eshu_api_authlib_provider_probe: column-level grants; it SELECTs the
//     active revision's sealed_secret and configuration and may UPDATE only
//     a config's status and updated_at; census
//     docs/decisions/auth-g6d-census.md). The wiring reads the DEK
//     (ESHU_AUTH_SECRET_ENC_KEY) through in.getenv exactly as every earlier
//     wave does; the connection tester opens the sealed secret with it
//     before it calls the IdP.
//   - Egress: the tester makes the outbound calls (OIDC discovery, the SAML
//     metadata_url, the GitHub API root) from inside the library through
//     the injected probe client. The lane's 4s deadline bounds each;
//     limiter, cache, retry, and serialization stay out (ruling section
//     4). URL and dial guarding is the decided G6d exception to ruling N1
//     (census Egress and SSRF): the upstream injectable seam
//     (eshu-hq/eshu#11862, pinned go/coreserve v0.4.0) is fed by the
//     strict internal/idpegress guarded client this step builds, without
//     which the mux stays unbuilt; enforced egress is provided by merged
//     eshu-hq/eshu-api#619. The live roll waits on the egress policy of
//     eshu-hq/eshu-api#484.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a NewGovernanceAuditStore
//     over the AUDIT pool, so a G6d append survives an expired request,
//     counts on the shared audit counter, and never touches the
//     provider_probe role (which holds nothing on governance_audit_events).
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve, the CSRF check,
//     and scoped tokens over the session pool.
//   - Read-your-writes (a config created or updated on provider_write,
//     tested and enabled by the next request on provider_probe) holds
//     because every auth library pool is primary-pinned (authwrite.Open
//     opens each through adminwrite.OpenPinned).
//   - Any precondition absent (the provider_probe DSN, a G2 DSN, an
//     enforcement source, or the probe client) leaves the mux unbuilt:
//     the two routes answer the G1 local 503, never the relay, and the
//     boot logs one WARN naming every absent variable (and the guard,
//     when the client is what is missing) and the routes (from
//     api.AuthG6dRoutes).
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_provider_probe beside the other auth library pools.

// authG6dProviderProbePoolLabel is the provider_probe pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG6dProviderProbePoolLabel = "auth_library_provider_probe"

// authG6dEgressGuardStrict is the boot-line guard state when the G6d
// probe client is the strict idpegress client.
const authG6dEgressGuardStrict = "strict"

// authG6dGuardAbsent names the missing guard in the unmounted WARN and the
// boot line when the probe client cannot be built. The guard is not an
// environment variable, so it reads as a reason, not a variable.
const authG6dGuardAbsent = "the G6d probe client (internal/idpegress)"

// authG6dNewProbeClient builds the G6d probe client: the strict
// idpegress guarded client, handed to the wiring's connection tester.
// Tests override it to simulate a refused guard (nil or error) or to run
// fixtures against the in-process mock IdP; the override lives in _test.go
// only, never behind an environment variable, so the shipped binary
// always builds the strict client.
var authG6dNewProbeClient = func() (*http.Client, error) {
	return idpegress.NewProbeClient(), nil
}

// buildAuthG6d builds the G6d library mux onto lib when its preconditions
// hold, and leaves lib.g6d nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
//
// The probe client is a precondition like the pools: when it cannot be
// built the mux stays unbuilt and the two routes answer the G1 local 503,
// never the relay.
func buildAuthG6d(lib *libraryAuth, in authLibraryInputs) error {
	providerProbe, haveProviderProbe := in.pools.DB(authwrite.ProviderProbe)
	if !haveProviderProbe || lib.chain == nil {
		lib.g6dGuard = "unmounted:" + strings.Join(authG6dAbsent(in, haveProviderProbe), ",")
		warnAuthG6dUnmounted(in.log, authG6dAbsent(in, haveProviderProbe))
		return nil
	}
	probe, err := authG6dNewProbeClient()
	if err != nil || probe == nil {
		lib.g6dGuard = "unmounted:" + authG6dGuardAbsent
		warnAuthG6dUnmounted(in.log, append(authG6dAbsent(in, haveProviderProbe), authG6dGuardAbsent))
		return nil
	}
	store, err := authG6dAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G6d", db: providerProbe, audit: store, probeClient: probe})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.ProviderProbe: authG6dProviderProbePoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g6dGuard = authG6dEgressGuardStrict
	lib.g6d = mux
	return nil
}

// authG6dAuditStore builds the G6d wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG6dAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G6d governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G6d: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG6dAbsent names every variable whose absence leaves G6d unmounted,
// in a fixed order: the provider_probe DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG6dAbsent(in authLibraryInputs, haveProviderProbe bool) []string {
	var absent []string
	if !haveProviderProbe {
		absent = append(absent, authwrite.ProviderProbeDSNEnv)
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

// warnAuthG6dUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G6d unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG6dRoutes).
func warnAuthG6dUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG6dUnmountedPrefix+": the provider_probe, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG6dRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG6dUnmountedPrefix opens the G6d unmounted WARN message.
const authG6dUnmountedPrefix = "auth-G6d routes are not mounted"

// authG6dLogAttrs returns the G6d key-value pairs for the library wiring
// info line: the mount flag and the egress-guard state (strict when the
// mux mounts with the idpegress probe client, or the unmounted reason).
func (lib *libraryAuth) authG6dLogAttrs() []any {
	guard := lib.g6dGuard
	if guard == "" {
		guard = "unmounted:the G6d library was never built"
	}
	return []any{"auth_g6d_mounted", lib.g6d != nil, "auth_g6d_egress_guard", guard}
}
