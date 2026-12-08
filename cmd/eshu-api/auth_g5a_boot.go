// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G5a L1 boot (eshu-hq/eshu-api#581, G5 ruling sections 7 and 10):
// with the compute flag on, the shared auth chain built by the G2 step,
// and the identity_login pool configured, the boot builds another
// coreserve NewCoreServeMux and hands it to the G5 seam
// (api/auth_g5_seam.go, api/auth_g5a_wave.go), which serves it for the
// five self-service credential routes only: login, password rotate,
// break-glass session, and TOTP begin and confirm.
//
//   - Handlers: a BuildAuthWiring over the identity_login pool (role
//     eshu_api_authlib_identity_login, column-level grants plus the one
//     table-level DELETE on identity_local_auth_attempts; census
//     docs/decisions/auth-g5a-census.md). The login and rotate read
//     password hashes and the TOTP routes seal and open TOTP secrets with
//     the DEK (optional under coreserve v0.9.10 (since #12273): an unset DEK
//     starts degraded with nil keyring and TOTP seal/open fails closed
//     until a DEK is configured).
//   - GovernanceAudit: the G4 decorator (authG4AuditStore,
//     auth_g4_audit.go, reused unchanged) around a NewGovernanceAuditStore
//     over the AUDIT pool. All five routes append on every outcome, so
//     every anonymous failed login writes one row through the
//     two-connection audit pool; the decorator appends on a detached
//     context bounded by 500ms and counts every dropped row on the shared
//     eshu_api_auth_audit_events_total{result="error"} series.
//   - Chain: the G2 step's chain, shared and unchanged
//     (cmd/eshu-api/auth_mux_build.go): cookie resolve, the CSRF check
//     (TOTP begin and confirm need a session), and scoped tokens over the
//     session pool; authorization audit rows through the counted appender.
//   - Read-your-writes (a cookie minted on identity_login resolving on the
//     session pool) holds because every auth library pool is
//     primary-pinned: authwrite.Open opens each through
//     adminwrite.OpenPinned, which refuses a standby or read-only server
//     on connect.
//   - Any precondition absent (the identity_login DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the five routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable and the routes (from api.AuthG5aRoutes). On an
//     image at or past this change, a flag-on deployment without the
//     identity_login DSN answers local login with a 503.
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_identity_login beside the other auth library pools.
//
// eshu-api adds nothing to the library's own behaviour on these routes:
// no rate limiter, mutex, singleflight, dedup cache, retry, or pool of 1.
// The library's per-user lockout (in Postgres) is the only throttle.

// authG5aIdentityLoginPoolLabel is the identity_login pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG5aIdentityLoginPoolLabel = "auth_library_identity_login"

// buildAuthG5a builds the G5a library mux onto lib when its preconditions
// hold, and leaves lib.g5a nil otherwise. It runs after buildAuthG2 (which
// builds the chain). On error the caller shuts the telemetry down.
func buildAuthG5a(lib *libraryAuth, in authLibraryInputs) error {
	identityLogin, haveIdentityLogin := in.pools.DB(authwrite.IdentityLogin)
	if !haveIdentityLogin || lib.chain == nil {
		warnAuthG5aUnmounted(in.log, authG5aAbsent(in, haveIdentityLogin))
		return nil
	}
	class, err := authG5aMuxClass(lib, in, identityLogin)
	if err != nil {
		return err
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, class)
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.IdentityLogin: authG5aIdentityLoginPoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g5a = mux
	return nil
}

// authG5aMuxClass is the G5a privilege class: the handlers over the
// identity_login pool db, and the G4 decorated audit-pool store as the
// wiring's GovernanceAudit, sharing the chain's counted appender's counter.
func authG5aMuxClass(lib *libraryAuth, in authLibraryInputs, db *sql.DB) (authMuxClass, error) {
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	shared, counted := lib.chain.audit.(*countingAuditAppender)
	if !haveAudit || !counted {
		return authMuxClass{}, fmt.Errorf("eshu-api: %s on: the auth-G5a governance audit store needs the counted audit pool appender", api.AuthComputeEnvVar)
	}
	store, err := newAuthG4AuditStore(coreserve.NewGovernanceAuditStore(audit, lib.telemetry.instruments, in.log), shared)
	if err != nil {
		return authMuxClass{}, fmt.Errorf("eshu-api: %s on: auth-G5a: %w", api.AuthComputeEnvVar, err)
	}
	return authMuxClass{wave: "auth-G5a", db: db, audit: store}, nil
}

// authG5aLogAttrs returns the G5a key-value pairs for the library wiring
// info line.
func (lib *libraryAuth) authG5aLogAttrs() []any {
	return []any{"auth_g5a_mounted", lib.g5a != nil}
}

// authG5aAbsent names every variable whose absence leaves G5a unmounted,
// in a fixed order: the identity_login DSN, the two G2 DSNs, then
// ESHU_API_KEY when no enforcement source is set. It names variables,
// never values.
func authG5aAbsent(in authLibraryInputs, haveIdentityLogin bool) []string {
	var absent []string
	if !haveIdentityLogin {
		absent = append(absent, authwrite.IdentityLoginDSNEnv)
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

// warnAuthG5aUnmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G5a unmounted. Like the earlier waves' WARNs it fires once at boot
// and never per request: the serving lane answers the local 503 silently.
// The route list comes from the seam (api.AuthG5aRoutes).
func warnAuthG5aUnmounted(log *slog.Logger, absent []string) {
	log.Warn(authG5aUnmountedPrefix+": the identity_login, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; "+strings.Join(api.AuthG5aRoutes(), ", ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG5aUnmountedPrefix opens the G5a unmounted WARN message.
const authG5aUnmountedPrefix = "auth-G5a routes are not mounted"
