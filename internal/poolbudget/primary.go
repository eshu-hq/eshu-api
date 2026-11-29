// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package poolbudget

// Live primary-line inputs. They are census constants, not environment
// knobs, and this is their only source: every primary-line pool family
// (the adminwrite writer pools and the authwrite library pools) sizes
// against PrimaryLine, and the boot validates their summed per-replica
// demand once.
//
// Provenance, recorded so the next census can replace the numbers:
//   - 1000 is the QA primary's max_connections after the eshu#11301
//     knob change (iac#767, QA overlay only). No live SHOW
//     max_connections backs it, and the ops-prod line is unknown.
//   - 873 is the worst-case standing fleet from the eshu#11301 census,
//     taken before the knob change and not re-censused since.
//   - 10 reserved plus a 50 floor come from the auth-G2 arbiter ruling
//     summary on eshu-hq/eshu-api#69.
//
// A read-only census is required before any primary-line pool is
// enabled live.
const (
	// PrimaryServerMaxConnections is the primary's max_connections.
	PrimaryServerMaxConnections = 1000
	// PrimaryStandingFleet is the worst-case connection demand of every
	// other primary consumer (core-api and the rest of the fleet). It
	// fills Budget.CoreAPIBudget on this line.
	PrimaryStandingFleet = 873
	// PrimaryReservedConnections is the server's reserved superuser
	// slots.
	PrimaryReservedConnections = 10
	// PrimaryFloorConnections is the free-connection floor kept for ops.
	PrimaryFloorConnections = 50
	// PrimaryHeadroom is the reserved slots plus the floor.
	PrimaryHeadroom = PrimaryReservedConnections + PrimaryFloorConnections
	// PrimaryMaxReplicas is the steady-state eshu-api replica count.
	PrimaryMaxReplicas = 1
	// PrimarySurgeReplicas is the rollout surge above PrimaryMaxReplicas.
	PrimarySurgeReplicas = 1
)

// PrimaryPerReplicaShare is the largest summed per-replica demand the
// live primary line admits: (PrimaryServerMaxConnections -
// PrimaryStandingFleet - PrimaryHeadroom) / (PrimaryMaxReplicas +
// PrimarySurgeReplicas), 33 today. Every primary-line pool family (the
// authwrite library pools and the adminwrite writer pools) splits it.
func PrimaryPerReplicaShare() int {
	return (PrimaryServerMaxConnections - PrimaryStandingFleet - PrimaryHeadroom) /
		(PrimaryMaxReplicas + PrimarySurgeReplicas)
}

// PrimaryLine returns the live primary-line budget for a per-replica
// connection demand. Callers pass the sum of every primary-line pool
// ceiling they open, so the families stay jointly budgeted.
func PrimaryLine(perReplicaConns int) Budget {
	return Budget{
		ServerMaxConnections: PrimaryServerMaxConnections,
		CoreAPIBudget:        PrimaryStandingFleet,
		Headroom:             PrimaryHeadroom,
		MaxReplicas:          PrimaryMaxReplicas,
		SurgeReplicas:        PrimarySurgeReplicas,
		PerReplicaMaxConns:   perReplicaConns,
	}
}
