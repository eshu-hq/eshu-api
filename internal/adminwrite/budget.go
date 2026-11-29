// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import "github.com/eshu-hq/eshu-api/internal/sessionstore"

// Pool ceilings per operation. The floor is 2 because a pool of 1
// serializes an operation per replica and would deadlock any handler that
// takes a second connection while it holds one.
const (
	// DefaultMaxConns is the ceiling used when MAX_CONNS is not given.
	DefaultMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
)

// Primary-line budget inputs. They are census constants, not environment
// knobs. The only recorded worked example is the sessionstore least
// privilege migration (internal/sessionstore/migrations/
// 002_session_least_privilege_roles.sql, lines 15-18): server 100, core-api
// 40, headroom 10, one replica plus one surge pod. They are not a measured
// writer census row; the owner sizes the real line before any enablement.
const (
	// PrimaryServerMaxConnections is the primary's max_connections.
	PrimaryServerMaxConnections = 100
	// PrimaryCoreAPIBudget reserves connections for core-api on the primary.
	PrimaryCoreAPIBudget = 40
	// PrimaryHeadroom reserves connections for ops.
	PrimaryHeadroom = 10
	// PrimaryMaxReplicas is the steady-state eshu-api replica count.
	PrimaryMaxReplicas = 1
	// PrimarySurgeReplicas is the rollout surge above PrimaryMaxReplicas.
	PrimarySurgeReplicas = 1
)

// PrimaryBudget returns the primary-line budget for a per-replica
// connection demand. The wiring adds the other primary-line pools to
// perReplicaConns before it validates.
func PrimaryBudget(perReplicaConns int) sessionstore.PoolBudget {
	return sessionstore.PoolBudget{
		ServerMaxConnections: PrimaryServerMaxConnections,
		CoreAPIBudget:        PrimaryCoreAPIBudget,
		Headroom:             PrimaryHeadroom,
		MaxReplicas:          PrimaryMaxReplicas,
		SurgeReplicas:        PrimarySurgeReplicas,
		PerReplicaMaxConns:   perReplicaConns,
	}
}
