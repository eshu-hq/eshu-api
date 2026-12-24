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
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// graphBackendEnvVar is the deployment graph-backend setting the graph
// read loader takes as input: the opt-in is honored only on neo4j. It
// is read only while the delta-union flag is on.
const graphBackendEnvVar = "ESHU_GRAPH_BACKEND"

// applyDeltaUnionCompute reads the delta-union compute flag once at
// boot (satellite eshu-hq/eshu-api#169, R2b) and wires the lane.
//
//   - OFF (default): only the flag is read and the route keeps its core
//     forward; source is never called, so nothing else is read or opened.
//   - ON: the graph-read config loads; any config error refuses the
//     boot. With the graph opt-in absent or the dedicated reader unset
//     the lane stays unconfigured (the core-shaped 503, never a forward)
//     and one error-level line names the missing halves. With both
//     present the lazy runner opens (no dial: a graph outage never blocks
//     the API) and the pinned apilib checker composes the dedicated
//     reader and the runner behind the lane's admission decorator.
//
// source is the boot's memoized dedicated reader
// (delta_union_reader_boot.go). It never names the shared admin reader:
// the lane serves only from its own primary-pinned pool
// (ESHU_API_DELTA_UNION_READ_DSN), never from ESHU_API_ADMIN_READ_DSN.
// deltaMaxConns is that pool's per-replica ceiling. The boot refuses an
// admission below api.MinDeltaUnionAdmission and a reader pool not
// larger than the admission, so two checks can never take every reader
// connection: admission 2 checks each hold at most one connection (the
// statements run and close sequentially), so 3 = 2 workers + 1
// recycle/validate headroom without queueing. Precedent:
// applyCollectorFailuresCompute refuses invalid values while live and
// changes nothing while dark.
//
// The graph runner now comes from the boot's shared graph source
// (graph_read_boot.go, ruling Q1.7): the first ON lane (delta or
// impact) loads the config and opens the one driver, and the
// graph_read closer is registered once by that open
// (eshu-hq/eshu-api#499 drain ownership moves with it). This
// lane's behavior is unchanged: same flag, same missing-piece
// line, same admission arithmetic over the same
// cfg.ConcurrencyCap, same refusal texts.
func applyDeltaUnionCompute(srv *api.Server, getenv func(string) string, source deltaUnionReadSource, graph *graphReadRuntime, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, deltaunionread.DSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	var cfg graphread.Config
	var enabled bool
	if hasGraph {
		var err error
		cfg, enabled, err = graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: delta-union compute: %w", err)
		}
	}
	var (
		store         *adminread.Store
		deltaMaxConns int
		laneMissing   []string
	)
	if hasDSN {
		var err error
		store, deltaMaxConns, laneMissing, err = deltaUnionLaneStore(source)
		if err != nil {
			return fmt.Errorf("eshu-api: delta-union compute: %w", err)
		}
	} else {
		laneMissing = []string{"reader pool (" + deltaunionread.DSNEnv + ")"}
	}
	var missing []string
	if !enabled {
		missing = append(missing, "graph read ("+graphread.EnvURI+")")
	}
	missing = append(missing, laneMissing...)
	if len(missing) != 0 {
		log.Error("delta-union compute lane is unconfigured",
			"lane", "delta_union",
			"missing", strings.Join(missing, ", "))
		return nil
	}
	admission := api.DeltaUnionAdmission(cfg.ConcurrencyCap)
	if admission < api.MinDeltaUnionAdmission {
		return fmt.Errorf("eshu-api: delta-union compute: admission %d (graph cap %d) is below %d; raise %s",
			admission, cfg.ConcurrencyCap, api.MinDeltaUnionAdmission, graphread.EnvMaxConns)
	}
	if deltaMaxConns <= admission {
		return fmt.Errorf("eshu-api: delta-union compute: delta-union reader pool %d must exceed the admission %d (raise %s)",
			deltaMaxConns, admission, deltaunionread.MaxConnsEnv)
	}
	graphSource, err := graph.open()
	if err != nil {
		return fmt.Errorf("eshu-api: delta-union compute: %w", err)
	}
	srv.WithDeltaUnionStore(&apilibadmin.DeltaUnionCompletenessChecker{Active: store, Graph: graphSource.DeltaRunner()}, admission)
	log.Info("delta-union compute lane wired",
		"admission", admission,
		"graph_pool", cfg.PoolSize,
		"delta_union_pool", deltaMaxConns,
		"request_budget_ms", api.DeltaUnionRequestBudget.Milliseconds())
	return nil
}
