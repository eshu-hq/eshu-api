// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
)

// adminMutationBootDeps is what a leaf wirer receives at boot. Getenv
// and Log default to the boot getenv and logger. AuthContext injects
// core's shared auth context; nil leaves every lane unconfigured. S2,
// S4, and S7 add their fields here (writer pool, audit appender, schema
// probe).
type adminMutationBootDeps struct {
	Getenv      func(string) string
	Log         *slog.Logger
	AuthContext func(context.Context) context.Context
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
// eshu-hq/eshu-api#497, S3) and wires the lanes in table order.
//
//   - OFF (default): only that flag is read and nothing is called; the
//     route keeps its write-through.
//   - ON: the lane switches on. A nil deps.AuthContext or no registered
//     wirer leaves it unconfigured without calling the wirer, so no
//     pool opens for a lane that cannot serve.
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
	for _, op := range api.AdminMutationOps() {
		on := api.AdminMutationComputeEnabled(op, getenv)
		srv.WithAdminMutationCompute(op, on)
		if !on {
			continue
		}
		flag := api.AdminMutationComputeEnvVar(op)
		var missing []string
		if deps.AuthContext == nil {
			missing = append(missing, "shared auth context (coreserve library consume)")
		}
		wirer := wirers[op]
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
				srv.WithAdminMutationHandler(op, handler)
				log.Info("admin mutation lane wired", "operation", string(op), "flag", flag)
				continue
			}
		}
		log.Error("admin mutation lane is on but unconfigured",
			"operation", string(op),
			"flag", flag,
			"missing", strings.Join(missing, ", "))
	}
	return nil
}
