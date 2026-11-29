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

// Auth-G3 L1 boot (eshu-hq/eshu-api#557, arbiter ruling on the auth waves
// G3..G7 plus its sealed-column addendum): with the compute flag on, the
// shared auth chain built by the G2 step, and the admin_read pool
// configured, the boot builds a second coreserve NewCoreServeMux and hands
// it to the G3 seam (api/auth_g3_wave.go), which serves it for the nine
// admin reads and their trailing-slash twins only.
//
//   - Handlers: a BuildAuthWiring over the admin_read pool (role
//     eshu_api_authlib_admin_read, SELECT-only column grants, census
//     docs/decisions/auth-g3-census.md). Its GovernanceAudit is a
//     NewGovernanceAuditStore over the admin_read pool too: the shared-key
//     audit summary (#174) reads through it (core:
//     internal/core/auth/adapters_identity_admin.go:237-243), and the
//     audit-pool store, whose role holds only SELECT(event_id), would
//     answer permission denied.
//   - Chain: the G2 step's chain, shared (cmd/eshu-api/auth_mux_build.go):
//     scoped tokens and browser sessions resolve over the session pool,
//     and read-authorization audit rows append through the counted
//     appender over the audit pool. The session role is never widened.
//   - Any precondition absent (the admin_read DSN, a G2 DSN, or an
//     enforcement source) leaves the mux unbuilt: the nine routes answer
//     the G1 local 503, never the relay, and the boot logs one WARN naming
//     every absent variable. On an image at or past this change the nine
//     routes that relay today turn into 503s on a flag-on deployment
//     without the admin_read DSN.
//   - The pool registers its gauges and connect-failure rows under
//     auth_library_admin_read beside the two G2 pools.

// authG3AdminReadPoolLabel is the admin_read pool label on the
// eshu_api_db_pool_* series (closed set, code constant).
const authG3AdminReadPoolLabel = "auth_library_admin_read"

// buildAuthG3 builds the G3 library mux onto lib when its preconditions
// hold, and leaves lib.g3 nil otherwise. It runs after buildAuthG2. On
// error the caller shuts the telemetry down.
func buildAuthG3(lib *libraryAuth, in authLibraryInputs) error {
	adminRead, haveAdminRead := in.pools.DB(authwrite.AdminRead)
	if !haveAdminRead || lib.chain == nil {
		warnAuthG3Unmounted(in.log, authG3Absent(in, haveAdminRead))
		return nil
	}
	store := coreserve.NewGovernanceAuditStore(adminRead, lib.telemetry.instruments, in.log)
	if store == nil {
		return fmt.Errorf("eshu-api: %s on: the auth-G3 governance audit store is unavailable", api.AuthComputeEnvVar)
	}
	mux, _, err := buildAuthLibraryMux(lib, in, lib.chain, authMuxClass{wave: "auth-G3", db: adminRead, audit: store})
	if err != nil {
		return err
	}
	if err := registerAuthPoolTelemetry(lib, in.pools, map[authwrite.Pool]string{
		authwrite.AdminRead: authG3AdminReadPoolLabel,
	}); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.g3 = mux
	return nil
}

// authG3Absent names every variable whose absence leaves G3 unmounted, in
// a fixed order: the admin_read DSN, the two G2 DSNs, then ESHU_API_KEY
// when no enforcement source is set. It names variables, never values.
func authG3Absent(in authLibraryInputs, haveAdminRead bool) []string {
	var absent []string
	if !haveAdminRead {
		absent = append(absent, authwrite.AdminReadDSNEnv)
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

// warnAuthG3Unmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G3 unmounted. Like the G2 WARN it fires once at boot and never per
// request: the serving lane answers the local 503 silently.
func warnAuthG3Unmounted(log *slog.Logger, absent []string) {
	log.Warn(authG3UnmountedPrefix+": the admin_read, session, and audit auth library DSNs and an auth enforcement source are required"+
		"; GET "+strings.Join(authG3RoutePaths, ", GET ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG3UnmountedPrefix opens the G3 unmounted WARN message.
const authG3UnmountedPrefix = "auth-G3 routes are not mounted"

// authG3RoutePaths are the nine G3 reads the unmounted WARN names.
var authG3RoutePaths = []string{
	"/api/v0/auth/admin/api-tokens", "/api/v0/auth/admin/idp-group-mappings",
	"/api/v0/auth/admin/idp-providers", "/api/v0/auth/admin/role-assignments",
	"/api/v0/auth/admin/roles", "/api/v0/auth/local/invitations",
	"/api/v0/auth/admin/audit/events", "/api/v0/auth/admin/audit/summary",
	"/api/v0/auth/admin/sign-in-policy",
}
