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

// Auth-G4 L1 boot (eshu-hq/eshu-api#569, G4 arbiter ruling): with the
// compute flag on, the shared auth chain built by the G2 step, and the
// session_write pool configured, the boot builds another coreserve
// NewCoreServeMux and hands it to the G4 seam (api/auth_g4_wave.go), which
// serves it for the seven session and token lifecycle routes and their
// trailing-slash twins only.
//
//   - Handlers: a BuildAuthWiring over the session_write pool (role
//     eshu_api_authlib_session_write, column-level INSERT, UPDATE, and
//     SELECT grants, no DELETE; census docs/decisions/auth-g4-census.md).
//     The session pool's role is never widened.
//   - GovernanceAudit: an eshu-api decorator (authG4AuditStore,
//     auth_g4_audit.go) around a NewGovernanceAuditStore over the AUDIT
//     pool, the opposite of G3: the token routes append their
//     token_lifecycle rows through it, and the session_write role holds no
//     grant on governance_audit_events.
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve, the CSRF check,
//     and scoped tokens over the session pool; authorization audit rows
//     through the counted appender over the audit pool.
//   - Read-your-writes (a cookie minted on session_write resolving on the
//     session pool) holds because every auth library pool is
//     primary-pinned: authwrite.Open opens each through
//     adminwrite.OpenPinned, which refuses a standby or read-only server
//     on connect (the DSNs also carry target_session_attrs=read-write).
//   - Any precondition absent (the session_write DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the seven routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable and the routes (from api.AuthG4Routes). On an
//     image at or past this change the seven routes that relay today turn
//     into 503s on a flag-on deployment without the session_write DSN.
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_session_write beside the other auth library pools.

// authG4SessionWritePoolLabel is the session_write pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG4SessionWritePoolLabel = "auth_library_session_write"

// buildAuthG4 builds the G4 library mux onto lib when its preconditions
// hold, and leaves lib.g4 nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
func buildAuthG4(lib *libraryAuth, in authLibraryInputs) error {
	sessionWrite, haveSessionWrite := in.pools.DB(authwrite.SessionWrite)
	if !haveSessionWrite || lib.chain == nil {
		warnAuthG4Unmounted(in.log, authG4Absent(in, haveSessionWrite))
		return nil
	}
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return fmt.Errorf("eshu-api: %s on: the auth-G4 governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G4", db: sessionWrite, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.SessionWrite: authG4SessionWritePoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g4 = mux
	return nil
}

// authG4Absent names every variable whose absence leaves G4 unmounted, in
// a fixed order: the session_write DSN, the two G2 DSNs, then ESHU_API_KEY
// when no enforcement source is set. It names variables, never values.
func authG4Absent(in authLibraryInputs, haveSessionWrite bool) []string {
	var absent []string
	if !haveSessionWrite {
		absent = append(absent, authwrite.SessionWriteDSNEnv)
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

// warnAuthG4Unmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G4 unmounted. Like the G2 and G3 WARNs it fires once at boot and
// never per request: the serving lane answers the local 503 silently. The
// route list comes from the seam (api.AuthG4Routes).
func warnAuthG4Unmounted(log *slog.Logger, absent []string) {
	log.Warn(authG4UnmountedPrefix+": the session_write, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG4Routes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG4UnmountedPrefix opens the G4 unmounted WARN message.
const authG4UnmountedPrefix = "auth-G4 routes are not mounted"
