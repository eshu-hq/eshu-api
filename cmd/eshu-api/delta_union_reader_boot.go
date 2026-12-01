// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// deltaUnionReadPoolCloser is the drain closer name of the delta-union
// reader pool (eshu-hq/eshu-api#169).
const deltaUnionReadPoolCloser = "delta_union_read_pool"

// deltaUnionReadSource returns the store the delta-union lane serves
// from, its per-replica pool ceiling, the missing pieces, or an error
// that refuses the boot. The boot hands the lane one memoized source, so
// the pool opens once.
type deltaUnionReadSource func() (*adminread.Store, int, []string, error)

// deltaUnionReaderRuntime builds the delta-union reader once per boot:
// the dedicated primary-pinned reader pool and the host store binding.
// The function fields are the production seams; tests replace them on
// their own runtime.
type deltaUnionReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	open     func(deltaunionread.Config) (*pgxpool.Pool, error)
	newStore func(adminread.Pool) *adminread.Store

	built   bool
	store   *adminread.Store
	conns   int
	missing []string
	err     error
}

// newDeltaUnionReaderRuntime returns a runtime over the production seams.
// It must be built after applyAdminMutationLanes, whose pools it budgets
// with.
func newDeltaUnionReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *deltaUnionReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &deltaUnionReaderRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		open:     deltaunionread.Open,
		newStore: adminread.NewStoreFromPool,
	}
}

// source is the memoized deltaUnionReadSource.
func (rt *deltaUnionReaderRuntime) source() (*adminread.Store, int, []string, error) {
	if !rt.built {
		rt.built = true
		rt.store, rt.conns, rt.missing, rt.err = rt.build()
	}
	return rt.store, rt.conns, rt.missing, rt.err
}

// build runs the reader boot steps in order:
//
//  1. Load the reader configuration. Invalid input refuses the boot; an
//     unset DSN is the lane's missing piece and opens nothing.
//  2. Validate the joint primary-line demand of the auth library pools,
//     the admin mutation pools, and the reader pool. Overflow refuses
//     the boot.
//  3. Open the pool lazily (no dial: a primary outage cannot block the
//     boot), record its closer, bind the host store, and publish the
//     per-replica ceiling for the collector lane's joint check.
func (rt *deltaUnionReaderRuntime) build() (*adminread.Store, int, []string, error) {
	cfg, err := deltaunionread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, 0, nil, err
	}
	if !cfg.Configured() {
		return nil, 0, []string{"reader pool (" + deltaunionread.DSNEnv + ")"}, nil
	}
	auth := authPerReplicaConns(rt.b.authPools)
	writers := 0
	if m := rt.b.adminMutation; m != nil {
		writers = m.perReplicaConns
	}
	total := poolbudget.SaturatingAdd(poolbudget.SaturatingAdd(auth, writers), cfg.MaxConns())
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, 0, nil, fmt.Errorf("primary-line pool budget (auth %d + adminwrite %d + delta-union reader %d per replica, share %d): %w",
			auth, writers, cfg.MaxConns(), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("delta-union reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())
	pool, err := rt.open(cfg)
	if err != nil {
		return nil, 0, nil, err
	}
	if pool == nil {
		return nil, 0, []string{"delta-union reader (open returned none)"}, nil
	}
	rt.b.opened(deltaUnionReadPoolCloser, func(context.Context) { pool.Close() })
	rt.b.deltaUnionPerReplicaConns = cfg.MaxConns()
	store := rt.newStore(pool)
	if store == nil {
		return nil, 0, []string{"delta-union reader (source returned none)"}, nil
	}
	return store, cfg.MaxConns(), nil, nil
}

// deltaUnionLaneStore asks source for the store of the ON lane and
// returns it with its ceiling, or the missing pieces, or the boot
// refusal. It never returns a nil store without a missing piece.
func deltaUnionLaneStore(source deltaUnionReadSource) (*adminread.Store, int, []string, error) {
	if source == nil {
		return nil, 0, []string{"delta-union reader (no source in this build)"}, nil
	}
	store, conns, missing, err := source()
	if err != nil {
		return nil, 0, nil, err
	}
	if len(missing) == 0 && store == nil {
		missing = []string{"delta-union reader (source returned none)"}
	}
	return store, conns, missing, err
}
