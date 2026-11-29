// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"log/slog"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// applyCollectorFailuresCompute reads the collector-failures compute
// flag once at boot (satellite eshu-hq/eshu-api#322) and wires the lane.
//
//   - OFF (default): only the flag is read and the route keeps its core
//     forward; the store is never attached.
//   - ON without the admin reader (store nil): one error-level line
//     names the missing reader and the lane stays unconfigured, so calls
//     answer the apilib not-configured 503 and never forward. The boot
//     continues: a reader gap never blocks the API.
//   - ON with the reader: the lane serves locally from it.
//
// store is the admin reader as a nil interface when
// ESHU_API_ADMIN_READ_DSN is unset, never a typed-nil store. The lane
// shares that reader's pool; it opens no pool of its own.
func applyCollectorFailuresCompute(srv *api.Server, getenv func(string) string, store apilibadmin.CollectorFailureStore, log *slog.Logger) {
	on := api.CollectorFailuresQueryComputeEnabled(getenv)
	srv.WithCollectorFailuresCompute(on)
	if !on {
		return
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if store == nil {
		log.Error("collector-failures compute is on but the lane is unconfigured",
			"flag", api.CollectorFailuresQueryComputeEnvVar,
			"missing", "admin reader ("+adminread.AdminReadDSNEnv+")")
		return
	}
	srv.WithCollectorFailureStore(store)
	log.Info("collector-failures compute lane wired",
		"flag", api.CollectorFailuresQueryComputeEnvVar,
		"request_budget_ms", api.CollectorFailuresRequestBudget.Milliseconds())
}
