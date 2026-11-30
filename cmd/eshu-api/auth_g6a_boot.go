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

// Auth-G6a L1 boot (eshu-hq/eshu-api#594, G6/G7 ruling): with the compute
// flag on, the shared auth chain built by the G2 step, and the admin_write
// pool configured, the boot builds another coreserve NewCoreServeMux and
// hands it to the G6 seam (api/auth_g6_seam.go), which serves it for the
// six G6a admin identity and sign-in-policy write routes only.
//
//   - Handlers: a BuildAuthWiring over the admin_write pool (role
//     eshu_api_authlib_admin_write: column-level INSERT, UPDATE, and SELECT
//     grants, no DELETE, no table-level grant; census
//     docs/decisions/auth-g6a-census.md). It writes role assignments, IdP
//     group mappings, invitation revokes, and the sign-in policy, and
//     revokes a tenant's local_user browser sessions when require_sso is
//     set; it never reads a password, MFA, token, or provider secret.
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a NewGovernanceAuditStore
//     over the AUDIT pool, so a G6a append survives an expired request,
//     counts on the shared audit counter, and never touches the
//     admin_write role (which holds nothing on governance_audit_events).
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve, the CSRF check,
//     and scoped tokens over the session pool.
//   - Read-your-writes (a grant or a require_sso session revoke committed
//     on admin_write, judged on the next request over the session pool)
//     holds because every auth library pool is primary-pinned
//     (authwrite.Open opens each through adminwrite.OpenPinned).
//   - Any precondition absent (the admin_write DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the six routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable and the routes (from api.AuthG6aRoutes).
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_admin_write beside the other auth library pools.

// authG6aAdminWritePoolLabel is the admin_write pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG6aAdminWritePoolLabel = "auth_library_admin_write"

// buildAuthG6a builds the G6a library mux onto lib when its preconditions
// hold, and leaves lib.g6a nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
func buildAuthG6a(lib *libraryAuth, in authLibraryInputs) error {
	adminWrite, haveAdminWrite := in.pools.DB(authwrite.AdminWrite)
	if !haveAdminWrite || lib.chain == nil {
		warnAuthG6aUnmounted(in.log, authG6aAbsent(in, haveAdminWrite))
		return nil
	}
	store, err := authG6aAuditStore(lib, in)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G6a", db: adminWrite, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.AdminWrite: authG6aAdminWritePoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g6a = mux
	return nil
}

// authG6aAuditStore builds the G6a wiring's GovernanceAudit: the G4
// decorator over a governance audit store on the AUDIT pool, sharing the
// chain's counted appender.
func authG6aAuditStore(lib *libraryAuth, in authLibraryInputs) (*authG4AuditStore, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return nil, fmt.Errorf("eshu-api: %s on: the auth-G6a governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G6a: %w", api.AuthComputeEnvVar, err)
	}
	return store, nil
}

// authG6aAbsent names every variable whose absence leaves G6a unmounted,
// in a fixed order: the admin_write DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG6aAbsent(in authLibraryInputs, haveAdminWrite bool) []string {
	var absent []string
	if !haveAdminWrite {
		absent = append(absent, authwrite.AdminWriteDSNEnv)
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

// warnAuthG6aUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G6a unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG6aRoutes).
func warnAuthG6aUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG6aUnmountedPrefix+": the admin_write, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG6aRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG6aUnmountedPrefix opens the G6a unmounted WARN message.
const authG6aUnmountedPrefix = "auth-G6a routes are not mounted"

// authG6aLogAttrs returns the G6a key-value pair for the library wiring
// info line.
func (lib *libraryAuth) authG6aLogAttrs() []any {
	return []any{"auth_g6a_mounted", lib.g6a != nil}
}
