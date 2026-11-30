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

// Auth-G6c L1 boot (eshu-hq/eshu-api#600, G6/G7 ruling sections 2, 3, 7 and
// 9): with the compute flag on, the shared auth chain built by the G2 step,
// and the provider_read pool configured, the boot builds another coreserve
// NewCoreServeMux and hands it to the G6 seam (api/auth_g6_seam.go), which
// serves it for the three provider-config reads (api.AuthG6cRoutes) only.
//
//   - Handlers: a BuildAuthWiring over the provider_read pool (role
//     eshu_api_authlib_provider_read: SELECT-only column grants, the
//     sealed_secret ciphertext and the configuration included; census
//     docs/decisions/auth-g6c-census.md). The library derives has_secret,
//     secret_fingerprint, and key_id from the ciphertext text and never
//     opens it or returns it.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a NewGovernanceAuditStore
//     over the AUDIT pool, as every later wave wires it (ruling section 7).
//     The three reads append nothing through it
//     (TestFixture_AuthG6cNoAuditRows), and the provider_read role holds
//     nothing on governance_audit_events.
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve and scoped tokens
//     over the session pool, read-authorization rows through the counted
//     appender over the audit pool. The session role is never widened.
//   - Any precondition absent (the provider_read DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the three routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable (never a value) and the routes. On an image at
//     or past this change the three reads that relay today turn into 503s
//     on a flag-on deployment without the provider_read DSN.
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_provider_read beside the other auth library pools.

// authG6cProviderReadPoolLabel is the provider_read pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG6cProviderReadPoolLabel = "auth_library_provider_read"

// buildAuthG6c builds the G6c library mux onto lib when its preconditions
// hold, and leaves lib.g6c nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
func buildAuthG6c(lib *libraryAuth, in authLibraryInputs) error {
	providerRead, haveProviderRead := in.pools.DB(authwrite.ProviderRead)
	if !haveProviderRead || lib.chain == nil {
		warnAuthG6cUnmounted(in.log, authG6cAbsent(in, haveProviderRead))
		return nil
	}
	store, err := authG6cAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G6c", db: providerRead, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.ProviderRead: authG6cProviderReadPoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g6c = mux
	return nil
}

// authG6cAuditStore builds the G6c wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG6cAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G6c governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G6c: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG6cAbsent names every variable whose absence leaves G6c unmounted,
// in a fixed order: the provider_read DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG6cAbsent(in authLibraryInputs, haveProviderRead bool) []string {
	var absent []string
	if !haveProviderRead {
		absent = append(absent, authwrite.ProviderReadDSNEnv)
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

// warnAuthG6cUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G6c unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG6cRoutes).
func warnAuthG6cUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG6cUnmountedPrefix+": the provider_read, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG6cRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG6cUnmountedPrefix opens the G6c unmounted WARN message.
const authG6cUnmountedPrefix = "auth-G6c routes are not mounted"

// authG6cLogAttrs returns the G6c key-value pair for the library wiring
// info line.
func (lib *libraryAuth) authG6cLogAttrs() []any {
	return []any{"auth_g6c_mounted", lib.g6c != nil}
}
