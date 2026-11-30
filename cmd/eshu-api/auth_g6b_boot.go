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

// Auth-G6b L1 boot (eshu-hq/eshu-api#597, G6/G7 ruling sections 1, 2, 3,
// and 7): with the compute flag on, the shared auth chain built by the G2
// step, and the provider_write pool configured, the boot builds another
// coreserve NewCoreServeMux and hands it to the G6 seam
// (api/auth_g6_seam.go), which serves it for the four G6b provider-config
// write routes only (create, update, revert, disable).
//
//   - Handlers: a BuildAuthWiring over the provider_write pool (role
//     eshu_api_authlib_provider_write: column-level grants; it INSERTs the
//     sealed_secret of a revision but can never SELECT sealed_secret or
//     configuration; census docs/decisions/auth-g6b-census.md). The wiring
//     reads the DEK (ESHU_AUTH_SECRET_ENC_KEY) through in.getenv exactly as
//     every earlier wave does; create and update seal the client secret or
//     SP signing material with it before it reaches SQL.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a NewGovernanceAuditStore
//     over the AUDIT pool, so a G6b append survives an expired request,
//     counts on the shared audit counter, and never touches the
//     provider_write role (which holds nothing on governance_audit_events).
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve, the CSRF check,
//     and scoped tokens over the session pool.
//   - Read-your-writes (a create committed on provider_write, updated or
//     reverted by the next request) holds because every auth library pool
//     is primary-pinned (authwrite.Open opens each through
//     adminwrite.OpenPinned).
//   - Any precondition absent (the provider_write DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the four routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable and the routes (from api.AuthG6bRoutes).
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_provider_write beside the other auth library pools.

// authG6bProviderWritePoolLabel is the provider_write pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG6bProviderWritePoolLabel = "auth_library_provider_write"

// buildAuthG6b builds the G6b library mux onto lib when its preconditions
// hold, and leaves lib.g6b nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
func buildAuthG6b(lib *libraryAuth, in authLibraryInputs) error {
	providerWrite, haveProviderWrite := in.pools.DB(authwrite.ProviderWrite)
	if !haveProviderWrite || lib.chain == nil {
		warnAuthG6bUnmounted(in.log, authG6bAbsent(in, haveProviderWrite))
		return nil
	}
	store, err := authG6bAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G6b", db: providerWrite, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.ProviderWrite: authG6bProviderWritePoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g6b = mux
	return nil
}

// authG6bAuditStore builds the G6b wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG6bAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G6b governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G6b: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG6bAbsent names every variable whose absence leaves G6b unmounted,
// in a fixed order: the provider_write DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG6bAbsent(in authLibraryInputs, haveProviderWrite bool) []string {
	var absent []string
	if !haveProviderWrite {
		absent = append(absent, authwrite.ProviderWriteDSNEnv)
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

// warnAuthG6bUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G6b unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG6bRoutes).
func warnAuthG6bUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG6bUnmountedPrefix+": the provider_write, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG6bRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG6bUnmountedPrefix opens the G6b unmounted WARN message.
const authG6bUnmountedPrefix = "auth-G6b routes are not mounted"

// authG6bLogAttrs returns the G6b key-value pair for the library wiring
// info line.
func (lib *libraryAuth) authG6bLogAttrs() []any {
	return []any{"auth_g6b_mounted", lib.g6b != nil}
}
