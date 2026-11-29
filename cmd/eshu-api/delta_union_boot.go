// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strings"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// graphBackendEnvVar is the deployment graph-backend setting the graph
// read loader takes as input: the opt-in is honored only on neo4j. It
// is read only while the delta-union flag is on.
const graphBackendEnvVar = "ESHU_GRAPH_BACKEND"

// applyDeltaUnionCompute reads the delta-union compute flag once at
// boot (satellite eshu-hq/eshu-api#169, R2b) and wires the lane.
//
//   - OFF (default): only the flag is read; graphread is never loaded
//     or opened and the route keeps its core forward.
//   - ON: the graph-read config loads; any config error refuses the
//     boot. With the graph opt-in absent or the admin reader unset the
//     lane stays unconfigured (the core-shaped 503, never a forward) and
//     one error-level line names the missing half. With both present
//     the lazy runner opens (no dial: a graph outage never blocks the
//     API) and the pinned apilib checker composes the reader and the
//     runner behind the lane's admission decorator.
//
// active is the admin reader (nil when ESHU_API_ADMIN_READ_DSN is
// unset) and adminMaxConns its per-replica pool ceiling. The boot
// refuses an admission below api.MinDeltaUnionAdmission and an admin
// pool not larger than the admission, so two checks can never take
// every reader connection from the sibling lanes. Precedent:
// applyAuthCompute refuses invalid values while live and changes
// nothing while dark.
//
// It returns the opened graph runner so the boot owner can close it at
// drain (eshu-hq/eshu-api#499); the runner is nil whenever the lane is
// dark, unconfigured, or refused.
func applyDeltaUnionCompute(srv *api.Server, getenv func(string) string, active apilibadmin.DeltaUnionActiveSource, adminMaxConns int, log *slog.Logger) (*graphread.Runner, error) {
	on := api.DeltaUnionComputeEnabled(getenv)
	srv.WithDeltaUnionCompute(on)
	if !on {
		return nil, nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cfg, enabled, err := graphread.LoadConfig(getenv, getenv(graphBackendEnvVar))
	if err != nil {
		return nil, fmt.Errorf("eshu-api: delta-union compute: %w", err)
	}
	var missing []string
	if !enabled {
		missing = append(missing, "graph read ("+graphread.EnvURI+")")
	}
	if active == nil {
		missing = append(missing, "admin reader ("+adminread.AdminReadDSNEnv+")")
	}
	if len(missing) != 0 {
		log.Error("delta-union compute is on but the lane is unconfigured",
			"flag", api.DeltaUnionComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil, nil
	}
	admission := api.DeltaUnionAdmission(cfg.ConcurrencyCap)
	if admission < api.MinDeltaUnionAdmission {
		return nil, fmt.Errorf("eshu-api: delta-union compute: admission %d (graph cap %d) is below %d; raise %s",
			admission, cfg.ConcurrencyCap, api.MinDeltaUnionAdmission, graphread.EnvMaxConns)
	}
	if adminMaxConns <= admission {
		return nil, fmt.Errorf("eshu-api: delta-union compute: admin reader pool %d must exceed the admission %d",
			adminMaxConns, admission)
	}
	runner, err := graphread.Open(cfg)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: delta-union compute: %w", err)
	}
	srv.WithDeltaUnionStore(&apilibadmin.DeltaUnionCompletenessChecker{Active: active, Graph: runner}, admission)
	log.Info("delta-union compute lane wired",
		"admission", admission,
		"graph_pool", cfg.PoolSize,
		"admin_pool", adminMaxConns,
		"request_budget_ms", api.DeltaUnionRequestBudget.Milliseconds())
	return runner, nil
}
