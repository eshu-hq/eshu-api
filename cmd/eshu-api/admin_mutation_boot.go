// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// adminMutationBootDeps is what a leaf wirer receives at boot. Getenv
// and Log default to the boot getenv and logger. AuthContext injects
// core's shared auth context; nil leaves every lane unconfigured.
//
// The remaining fields are the shared lane resources the boot builds
// once (cmd/eshu-api/admin_mutation_pools.go). Prepare runs once, before
// any wirer, with the ops the boot will wire; it opens their writer pools
// and the audit pool, so a pool never opens for a lane that cannot
// serve. After it returns, Writer hands a wirer its op's pool (or the
// missing pieces), Audit the probed governance audit appender (or the
// missing pieces), Probe runs the schema probe policy on a pool and
// returns the missing pieces (none on a pass), and Instruments returns
// core's instruments (nil turns emission off). A nil field reads as
// absent.
type adminMutationBootDeps struct {
	Getenv      func(string) string
	Log         *slog.Logger
	UnifiedAuth *unifiedAuthBoot
	AuthContext func(context.Context) context.Context
	Prepare     func([]api.AdminMutationOp) error
	Writer      func(api.AdminMutationOp) (*sql.DB, []string)
	Audit       func() (coreserve.GovernanceAuditAppender, []string)
	Probe       func(ctx context.Context, role string, db *sql.DB, grants []coreserve.AdminMutationGrant) []string
	Instruments func() *coreserve.Instruments
}

// adminMutationWirer builds one operation's local handler. It returns
// the handler, or a list of missing pieces (the lane stays
// unconfigured), or an error for invalid configuration (the boot
// refuses). It runs only when the op's flag is on and the auth context
// is present.
type adminMutationWirer func(adminMutationBootDeps) (http.Handler, []string, error)

// adminMutationWirers is the per-operation registry. Leaves register
// from init() in their own cmd/eshu-api/admin_mut_<op>_boot.go; no
// leaf edits this file or the op table.
var adminMutationWirers = map[api.AdminMutationOp]adminMutationWirer{}

// registerAdminMutationWirer adds w for op to the package registry. It
// panics on an op outside the table, a nil wirer, or a duplicate, so a
// bad registration fails at process start and in every test run.
func registerAdminMutationWirer(op api.AdminMutationOp, w adminMutationWirer) {
	addAdminMutationWirer(adminMutationWirers, op, w)
}

// addAdminMutationWirer is registerAdminMutationWirer over an explicit
// registry, so the guards are testable without the package map.
func addAdminMutationWirer(registry map[api.AdminMutationOp]adminMutationWirer, op api.AdminMutationOp, w adminMutationWirer) {
	if api.AdminMutationComputeEnvVar(op) == "" {
		panic("eshu-api: admin mutation wirer for unknown operation " + string(op))
	}
	if w == nil {
		panic("eshu-api: nil admin mutation wirer for " + string(op))
	}
	if _, dup := registry[op]; dup {
		panic("eshu-api: duplicate admin mutation wirer for " + string(op))
	}
	registry[op] = w
}

// applyAdminMutationLanes reads each op's flag once at boot (satellite
// eshu-hq/eshu-api#497, S3) and wires the lanes in table order, in two
// passes.
//
//   - Pass one reads every flag and switches each lane. The ops that are
//     on, have a registered wirer, and have an auth context go to
//     deps.Prepare in one call (skipped when there are none); a Prepare
//     error refuses the boot.
//   - Pass two runs per ON op. OFF (default) calls nothing; the route
//     keeps its write-through. A nil deps.AuthContext or no registered
//     wirer leaves the lane unconfigured without calling the wirer.
//   - A wirer error refuses the boot. A missing list, or a nil handler,
//     leaves the lane unconfigured. A handler wires the lane.
//
// Unconfigured ON lanes answer the local 503 (never a forward) and log
// one error line each; a merely missing piece never refuses the boot
// (precedent applyDeltaUnionCompute).
func applyAdminMutationLanes(srv *api.Server, getenv func(string) string, wirers map[api.AdminMutationOp]adminMutationWirer, deps adminMutationBootDeps, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if deps.Getenv == nil {
		deps.Getenv = getenv
	}
	if deps.Log == nil {
		deps.Log = log
	}
	srv.WithAdminMutationAuthContext(deps.AuthContext)
	var on, wirable []api.AdminMutationOp
	for _, op := range api.AdminMutationOps() {
		enabled := api.AdminMutationComputeEnabled(op, getenv)
		srv.WithAdminMutationCompute(op, enabled)
		if !enabled {
			continue
		}
		on = append(on, op)
		if (deps.AuthContext != nil || deps.UnifiedAuth != nil) && wirers[op] != nil {
			wirable = append(wirable, op)
		}
	}
	if len(wirable) > 0 && deps.Prepare != nil {
		if err := deps.Prepare(wirable); err != nil {
			flags := make([]string, len(wirable))
			names := make([]string, len(wirable))
			for i, op := range wirable {
				flags[i], names[i] = api.AdminMutationComputeEnvVar(op), string(op)
			}
			return fmt.Errorf("eshu-api: admin mutation %s (%s): %w",
				strings.Join(names, ", "), strings.Join(flags, ", "), err)
		}
	}
	for _, op := range on {
		if err := wireAdminMutationLane(srv, op, wirers[op], deps, log); err != nil {
			return err
		}
	}
	return nil
}

// wireAdminMutationLane is pass two for one ON op.
func wireAdminMutationLane(srv *api.Server, op api.AdminMutationOp, wirer adminMutationWirer, deps adminMutationBootDeps, log *slog.Logger) error {
	flag := api.AdminMutationComputeEnvVar(op)
	var missing []string
	if deps.AuthContext == nil && deps.UnifiedAuth == nil {
		missing = append(missing, "shared auth context (coreserve library consume)")
	}
	if wirer == nil {
		missing = append(missing, "operation handler (no wirer registered in this build)")
	}
	if len(missing) == 0 {
		handler, wirerMissing, err := wirer(deps)
		if err != nil {
			return fmt.Errorf("eshu-api: admin mutation %s (%s): %w", op, flag, err)
		}
		missing = wirerMissing
		if len(missing) == 0 && handler == nil {
			missing = []string{"operation handler (wirer returned none)"}
		}
		if len(missing) == 0 {
			// Route-level s.requireAuthGate already runs coreserve.WrapCoreAuth
			// once under unified auth, so pass handler directly without double-wrapping.
			srv.WithAdminMutationHandler(op, handler)
			log.Info("admin mutation lane wired", "operation", string(op), "flag", flag)
			return nil
		}
	}
	log.Error("admin mutation lane is on but unconfigured",
		"operation", string(op),
		"flag", flag,
		"missing", strings.Join(missing, ", "))
	return nil
}
