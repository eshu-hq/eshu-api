// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// statusGraphPoolCloser is the drain closer name of the graph
// pool the status lane opens itself (PR5). An adapter derived
// from the delta-union runner registers no closer: that pool
// closes with the delta-union lane's graph_read closer.
const statusGraphPoolCloser = "status_graph_read"

// statusGraphProbeTimeout bounds the boot graph probe. It
// exceeds the graph runner's own per-statement read timeout
// (graphread.ReadTimeout) so the probe verdict is the runner's,
// not the probe context's.
const statusGraphProbeTimeout = 15 * time.Second

// statusGraphProbeRole is the probe log role value of the
// graph, sibling to the reader's statusProbeRole.
const statusGraphProbeRole = "status graph"

// statusGraphSource returns the probed graph the status library
// mux serves its graph-backed leaves from, or the missing
// pieces, or an error that refuses the boot. The boot hands the
// lane one memoized source, so the pool opens and probes once.
type statusGraphSource func() (localquery.GraphQuery, []string, error)

// statusGraphRuntime builds the status graph once per boot: the
// shared-or-own status runner and its boot probe. The function
// fields are the production seams; tests replace them on their
// own runtime. It mirrors statusReaderRuntime.
type statusGraphRuntime struct {
	b      *boot
	getenv func(string) string
	log    *slog.Logger
	// shared is the already-open graph source the boot peeked
	// after the delta-union lane wired: the status adapter then
	// derives from its delta runner (one driver, one Bolt budget)
	// instead of opening a second pool. Nil opens a dedicated pool.
	shared *graphread.Source

	load  func(func(string) string, string) (graphread.Config, bool, error)
	open  func(graphread.Config) (*graphread.StatusRunner, error)
	probe func(context.Context, localquery.GraphQuery) error

	built   bool
	query   localquery.GraphQuery
	runner  *graphread.StatusRunner // the owned pool, once opened
	missing []string
	err     error
}

// newStatusGraphRuntime returns a runtime over the production
// seams. It must be built after the delta-union lane, whose
// already-open source it may share.
func newStatusGraphRuntime(b *boot, getenv func(string) string, shared *graphread.Source, log *slog.Logger) *statusGraphRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &statusGraphRuntime{
		b: b, getenv: getenv, shared: shared, log: log,
		load:  graphread.LoadConfig,
		open:  graphread.OpenStatus,
		probe: probeStatusGraph,
	}
}

// source is the memoized statusGraphSource.
func (rt *statusGraphRuntime) source() (localquery.GraphQuery, []string, error) {
	if !rt.built {
		rt.built = true
		rt.query, rt.missing, rt.err = rt.build()
	}
	return rt.query, rt.missing, rt.err
}

// build runs the graph boot steps in order:
//
//  1. Load the graph-read configuration (ESHU_API_GRAPH_READ_*,
//     honored only on the neo4j backend). Invalid input refuses
//     the boot — a half-written graph credential set is an
//     operator error, the delta-union precedent; no graph
//     variables at all is the graph leaves' missing piece and
//     opens nothing.
//  2. Derive the status adapter from the shared source's delta
//     runner when the delta-union lane opened the pool
//     (Source.DeltaRunner().StatusRunner), else open a dedicated
//     status runner from the same config (one Bolt budget either
//     way: graphread.Budget validates the pool against the fleet
//     ceiling; the PostgreSQL primary line never sees a graph
//     term).
//  3. Probe once with the allowlisted repository count. Only a
//     passing probe serves: any failure is a missing piece, so
//     the graph leaves answer the local 503 until the next
//     restart while the graph-free leaves keep serving, and a
//     dedicated pool that failed its probe closes again instead
//     of joining the drain.
func (rt *statusGraphRuntime) build() (localquery.GraphQuery, []string, error) {
	cfg, enabled, err := rt.load(rt.getenv, rt.getenv(graphBackendEnvVar))
	if err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	var query localquery.GraphQuery
	if rt.shared != nil {
		// One driver, one Bolt budget with the delta-union lane:
		// the derived adapter shares the pool and its Close is
		// a no-op, so no closer joins the drain here.
		query = rt.shared.DeltaRunner().StatusRunner()
	} else {
		runner, err := rt.open(cfg)
		if err != nil {
			return nil, nil, err
		}
		rt.runner = runner
		query = runner
	}
	if missing := rt.probeMissing(query); len(missing) > 0 {
		if rt.runner != nil {
			_ = rt.runner.Close(context.Background())
			rt.runner = nil
		}
		return nil, missing, nil
	}
	if rt.runner != nil {
		runner := rt.runner
		rt.b.opened(statusGraphPoolCloser, func(ctx context.Context) { _ = runner.Close(ctx) })
	}
	rt.log.Info("status graph pool configured",
		"per_replica_conns", cfg.PoolSize,
		"shared_with_delta_union", rt.shared != nil)
	return query, nil, nil
}

// probeMissing runs the bounded boot probe and applies the
// sibling lane-gate policy: a pass serves; any failure returns
// one missing piece with a closed reason, never driver text,
// a host, or a credential.
func (rt *statusGraphRuntime) probeMissing(query localquery.GraphQuery) []string {
	ctx, cancel := context.WithTimeout(context.Background(), statusGraphProbeTimeout)
	defer cancel()
	start := time.Now()
	err := rt.probe(ctx, query)
	elapsed := time.Since(start)
	if err == nil {
		rt.log.Info("status graph probe passed",
			"role", statusGraphProbeRole, "verdict", "compatible", "duration_ms", elapsed.Milliseconds())
		return nil
	}
	reason := statusGraphProbeReason(err)
	rt.log.Warn("status graph probe failed; graph-backed reads left unconfigured",
		"role", statusGraphProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
	return []string{fmt.Sprintf("graph probe for the %s: failed (reason=%s)", statusGraphProbeRole, reason)}
}

// probeStatusGraph is the production probe: one allowlisted
// repository count through the adapter itself, which proves the
// credential, database, read session, and statement in one read.
// A count statement that answers no row is a failed probe, never
// a silent zero.
func probeStatusGraph(ctx context.Context, query localquery.GraphQuery) error {
	row, err := query.RunSingle(ctx, graphread.StatusRepositoryCountCypher, nil)
	if err != nil {
		return err
	}
	if row == nil {
		return errors.New("graphread: status graph probe returned no row")
	}
	return nil
}

// statusGraphProbeReason returns the closed reason label a
// probe failure carries (the graphread accessors), or "failed".
func statusGraphProbeReason(err error) string {
	var reasoned interface{ GraphReason() string }
	if errors.As(err, &reasoned) && reasoned.GraphReason() != "" {
		return reasoned.GraphReason()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	return "failed"
}

// statusLaneGraph asks source for the graph of the ON lane and
// returns it, or the missing pieces, or the boot refusal. It
// never returns a nil graph without a missing piece.
func statusLaneGraph(source statusGraphSource) (localquery.GraphQuery, []string, error) {
	if source == nil {
		return nil, []string{"status graph (no source in this build)"}, nil
	}
	query, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && query == nil {
		missing = []string{"status graph (source returned none)"}
	}
	return query, missing, nil
}
