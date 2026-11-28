// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import "fmt"

// Ops-qa pool arithmetic for the dedicated graph-read pool. The figures
// are the arbiter-ruled allowance for this lane, not measured server
// limits: PoolSize x (MaxReplicas + SurgeReplicas) <= FleetConnCeiling,
// that is 4 x (1 + 1) = 8 connections at ops-qa scale.
const (
	// DefaultMaxConns is the per-replica pool size and concurrency cap.
	DefaultMaxConns = 4
	// BudgetMaxReplicas is the steady-state eshu-api replica count.
	BudgetMaxReplicas = 1
	// BudgetSurgeReplicas is the rollout surge above BudgetMaxReplicas.
	BudgetSurgeReplicas = 1
	// FleetConnCeiling is the fleet-wide Bolt connection allowance:
	// DefaultMaxConns x (BudgetMaxReplicas + BudgetSurgeReplicas).
	FleetConnCeiling = 8
)

// Budget is the connection arithmetic for the graph-read pool, in the
// shape of adminread.ReaderBudget: it fails closed rather than letting an
// oversized value reach the driver, whose own default pool is 100.
type Budget struct {
	// PoolSize is the per-replica driver pool ceiling.
	PoolSize int
	// ConcurrencyCap is the per-replica cap on in-flight statements, not a
	// route cap: the checker reads repositories serially, so one request
	// holds at most one slot at a time. It must equal PoolSize so a
	// statement either holds a slot (and a connection is available) or is
	// refused fast; nothing queues on the driver.
	ConcurrencyCap int
	// MaxReplicas is the steady-state replica count.
	MaxReplicas int
	// SurgeReplicas is the extra pods a rollout may add.
	SurgeReplicas int
	// FleetCeiling is the fleet-wide connection allowance.
	FleetCeiling int
}

// ReaderBudget builds the ops-qa budget for a per-replica pool size, with
// the concurrency cap set equal to it.
func ReaderBudget(poolSize int) Budget {
	return Budget{
		PoolSize:       poolSize,
		ConcurrencyCap: poolSize,
		MaxReplicas:    BudgetMaxReplicas,
		SurgeReplicas:  BudgetSurgeReplicas,
		FleetCeiling:   FleetConnCeiling,
	}
}

// Formula publishes the arithmetic Validate enforces.
func (b Budget) Formula() string {
	return "PoolSize x (MaxReplicas + SurgeReplicas) <= FleetCeiling, and ConcurrencyCap == PoolSize"
}

// Total is the fleet-wide connection demand this budget implies.
func (b Budget) Total() int {
	return b.PoolSize * (b.MaxReplicas + b.SurgeReplicas)
}

// Validate fails closed on any budget that overflows the ceiling, rests on
// a malformed input, or leaves the cap and the pool out of step.
func (b Budget) Validate() error {
	if b.PoolSize <= 0 {
		return fmt.Errorf("graphread: pool size must be positive, got %d", b.PoolSize)
	}
	if b.ConcurrencyCap != b.PoolSize {
		return fmt.Errorf("graphread: concurrency cap %d must equal pool size %d", b.ConcurrencyCap, b.PoolSize)
	}
	if b.MaxReplicas < 0 || b.SurgeReplicas < 0 {
		return fmt.Errorf("graphread: negative replica counts (max=%d surge=%d)", b.MaxReplicas, b.SurgeReplicas)
	}
	if b.FleetCeiling <= 0 {
		return fmt.Errorf("graphread: fleet ceiling unknown, refusing to size the pool")
	}
	if total := b.Total(); total > b.FleetCeiling {
		return fmt.Errorf("graphread: pool demand %d exceeds fleet ceiling %d (%s)", total, b.FleetCeiling, b.Formula())
	}
	return nil
}
