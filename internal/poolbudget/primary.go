// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package poolbudget

// Live primary-line inputs. They are census constants, not environment
// knobs, and this is their only source: every primary-line consumer
// (the authwrite library pools, the adminwrite writer pools, the
// delta-union reader pool, the collector-failure reader pool, the
// supply-chain reader pool, the supply-chain suppression writer
// pool, the code-flow reader pool, the code-content reader pool,
// the status reader pool, the impact reader pool, the repositories
// reader pool, the findings reader pool, the package-registry reader
// pool, and the content reader pool) sizes against PrimaryLine, and
// the boot validates their summed per-replica demand. At the sibling
// defaults that sum is
// 26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 = 55 per
// replica (PrimaryDefaultDemand), twenty-two over the 33 share below.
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
// PrimarySurgeReplicas), 33 today. All fourteen primary-line consumers
// (authwrite, adminwrite, the delta-union reader, the collector-failure
// reader, the supply-chain reader, the supply-chain suppression
// writer, the code-flow reader, the code-content reader, the status
// reader, the impact reader, the repositories reader, the findings
// reader, the package-registry reader, and the content reader —
// 26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 = 55 at
// their defaults, PrimaryDefaultDemand) split it, so the full set at
// defaults does not fit.
func PrimaryPerReplicaShare() int {
	return (PrimaryServerMaxConnections - PrimaryStandingFleet - PrimaryHeadroom) /
		(PrimaryMaxReplicas + PrimarySurgeReplicas)
}

// PrimaryDefaultDemand is the summed per-replica demand of the
// fourteen primary-line consumers at their defaults, in boot order:
// authwrite 26, adminwrite 4, delta-union reader 3, then 2 each for
// the collector-failure reader, supply-chain reader, supply-chain
// suppression writer, code-flow reader, code-content reader, status
// reader, impact reader, repositories reader, findings reader,
// package-registry reader, and content reader. The defaults live in
// the consumer packages (which import this one), so this is the
// census record, pinned by test, not a live sum.
func PrimaryDefaultDemand() int {
	return 26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2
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
