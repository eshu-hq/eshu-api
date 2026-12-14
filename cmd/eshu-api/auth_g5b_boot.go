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

// Auth-G5b L1 boot (eshu-hq/eshu-api#582, G5 ruling): with the compute
// flag on, the shared auth chain built by the G2 step, and the
// identity_write pool configured, the boot builds another coreserve
// NewCoreServeMux and hands it to the G5 seam (api/auth_g5_seam.go), which
// serves it for the eleven G5b operator and first-run routes only.
//
//   - Handlers: a BuildAuthWiring over the identity_write pool (role
//     eshu_api_authlib_identity_write: column-level grants plus the one
//     table-level DELETE on identity_local_auth_attempts; it writes
//     password hashes and MFA handles but never reads them; census
//     docs/decisions/auth-g5b-census.md). The wiring reads the DEK
//     (ESHU_AUTH_SECRET_ENC_KEY) through in.getenv exactly as every
//     earlier wave does; the setup trio opens the sealed bootstrap
//     envelope with it.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a NewGovernanceAuditStore
//     over the AUDIT pool, so a G5b append survives an expired request,
//     counts on the shared audit counter, and never touches the
//     identity_write role (which holds nothing on governance_audit_events).
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve, the CSRF check,
//     and scoped tokens over the session pool.
//   - Read-your-writes (a password reset or disable committed on
//     identity_write, judged on the next request over the session pool)
//     holds because every auth library pool is primary-pinned
//     (authwrite.Open opens each through adminwrite.OpenPinned).
//   - Any precondition absent (the identity_write DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the eleven routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable and the routes (from api.AuthG5bRoutes).
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_identity_write beside the other auth library pools.

// authG5bIdentityWritePoolLabel is the identity_write pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG5bIdentityWritePoolLabel = "auth_library_identity_write"

// buildAuthG5b builds the G5b library mux onto lib when its preconditions
// hold, and leaves lib.g5b nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
func buildAuthG5b(lib *libraryAuth, in authLibraryInputs) error {
	identityWrite, haveIdentityWrite := in.pools.DB(authwrite.IdentityWrite)
	if !haveIdentityWrite || lib.chain == nil {
		warnAuthG5bUnmounted(in.log, authG5bAbsent(in, haveIdentityWrite))
		return nil
	}
	store, err := authG5bAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G5b", db: identityWrite, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.IdentityWrite: authG5bIdentityWritePoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g5b = mux
	return nil
}

// authG5bAuditStore builds the G5b wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG5bAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G5b governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G5b: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG5bAbsent names every variable whose absence leaves G5b unmounted,
// in a fixed order: the identity_write DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG5bAbsent(in authLibraryInputs, haveIdentityWrite bool) []string {
	var absent []string
	if !haveIdentityWrite {
		absent = append(absent, authwrite.IdentityWriteDSNEnv)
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

// warnAuthG5bUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G5b unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG5bRoutes).
func warnAuthG5bUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG5bUnmountedPrefix+": the identity_write, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG5bRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG5bUnmountedPrefix opens the G5b unmounted WARN message.
const authG5bUnmountedPrefix = "auth-G5b routes are not mounted"

// authG5bLogAttrs returns the G5b key-value pair for the library wiring
// info line.
func (lib *libraryAuth) authG5bLogAttrs() []any {
	return []any{"auth_g5b_mounted", lib.g5b != nil}
}
