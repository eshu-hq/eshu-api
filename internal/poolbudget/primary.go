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
// pool, the content reader pool, the semantic search reader pool, the
// work-item evidence reader pool, the service-catalog reader pool, the
// manifest reader pool, the correlations reader pool, the incident
// reader pool, the codeowners reader pool, the compare reader pool,
// and the services, cloud, evidence, infra, replatforming, cicd,
// freshness, and entity reader pools) sizes against PrimaryLine, and
// the boot validates their summed per-replica demand. At the sibling
// defaults that sum is
// 26 + 28 + 3 + 27*2 = 111
// per replica (PrimaryDefaultDemand), counting all 13 adminwrite
// operations plus the audit pool (13*2 + 2 = 28), fitting inside the
// 124 share below with 13 connections per replica to spare (974 of
// 1000 server connections across 1 + 1 replicas).
//
// Provenance (ops-qa read-only re-census, 2026-12-05, eshu-hq/eshu-api#69,
// replacing the pre-cap eshu#11301 standing-fleet number of 873; follows
// docs/public/reference/postgres-connection-budget.md by configured pool
// maxima, resizing no pool):
//   - 1000 is the live ops-qa primary max_connections (SHOW max_connections
//     = 1000; SHOW superuser_reserved_connections = 3; live client backends
//     = 119; ops-prod is not censused here).
//   - 692 is the worst-case standing fleet on ops-qa (excl. eshu-extracted-api):
//     56 active eshu-cx-* extensions x 6 (ESHU_POSTGRES_MAX_OPEN_CONNS=6;
//     4 parked at replicas=0 contribute 0)                         = 336
//     4 single-pool core workloads at default 30 (cicd-run-collector,
//     webhook-intake-host, workflow-coordinator, StatefulSet/eshu)
//     plus 1 ingester work-wake-projector LISTEN conn              = 121
//     3 reader/writer-split serving workloads at 30/2 = 15 writer half
//     (eshu-api, eshu-core, eshu-mcp-server; read DSN targets standby
//     eshu-postgresql-read-0) + eshu-core commit listener (:8089) 15 =  60
//     5 resolution-engine workloads: maintenance 36 + 18 (staged-audits
//     pgaccess writer half) + 1 (secret-lines lock pool) = 55;
//     vuln-impact 24 + 12 (lsn-fenced pgaccess writer half) + 1
//     (work-wake-reducer) = 37; cloud-infra/code-search/correlation
//     3 x (16 + 1 work-wake-reducer) = 51                          = 143
//     eshu-workflow-claim-plane (pgxpool on workflow_claims DB, uncapped
//     max(4, NumCPU); 4 on current 2-vCPU node, 32 worst case on
//     untainted 8xlarge NodePool)                                  =  32
//   - 10 reserved (covers superuser_reserved_connections=3, postgres
//     metrics sidecar, operator psql) plus a 50 free-slot floor come
//     from the auth-G2 arbiter ruling summary on eshu-hq/eshu-api#69.
const (
	// PrimaryServerMaxConnections is the primary's max_connections.
	PrimaryServerMaxConnections = 1000
	// PrimaryStandingFleet is the worst-case connection demand of every
	// other primary consumer (core-api and the rest of the fleet). It
	// fills Budget.CoreAPIBudget on this line.
	PrimaryStandingFleet = 692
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
	// ManifestReadDefaultMaxConns is the default per-replica pool ceiling
	// of the eighteenth primary-line consumer (internal/manifestread, #268).
	ManifestReadDefaultMaxConns = 2
	// CorrelationsReadDefaultMaxConns is the default per-replica ceiling
	// of the nineteenth primary-line consumer (internal/correlationsread,
	// shared by the kubernetes #244 and observability #246 Wave 2 lanes).
	CorrelationsReadDefaultMaxConns = 2
	// IncidentReadDefaultMaxConns is the default per-replica pool ceiling
	// of the twentieth primary-line consumer (internal/incidentread, #233).
	IncidentReadDefaultMaxConns = 2
	// CodeownersReadConns is the default per-replica pool ceiling of
	// the twenty-first primary-line consumer (internal/codeownersread, #205).
	CodeownersReadConns = 2
	// CompareReadConns is the default per-replica pool ceiling of
	// the twenty-second primary-line consumer (internal/compareread, #399).
	CompareReadConns = 2
	// ServicesReadConns is the default per-replica pool ceiling of
	// the twenty-third primary-line consumer
	// (internal/servicesread, #277/#278/#279/#281).
	ServicesReadConns = 2
	// CloudReadDefaultMaxConns is the default per-replica pool ceiling
	// of the twenty-fourth primary-line consumer (internal/cloudread).
	CloudReadDefaultMaxConns = 2
	// EvidenceReadDefaultMaxConns is the default per-replica pool ceiling
	// of the twenty-fifth primary-line consumer (internal/evidenceread).
	EvidenceReadDefaultMaxConns = 2
	// InfraReadDefaultMaxConns is the default per-replica pool ceiling
	// of the twenty-sixth primary-line consumer (internal/infraread).
	InfraReadDefaultMaxConns = 2
	// ReplatformingReadConns is the default per-replica pool ceiling
	// of the twenty-seventh primary-line consumer
	// (internal/replatformingread, #256/#435/#436/#437).
	ReplatformingReadConns = 2
	// CicdReadConns is the default per-replica pool ceiling of the
	// twenty-eighth primary-line consumer
	// (internal/cicdread, #199/#200/#201).
	CicdReadConns = 2
	// FreshnessReadConns is the default per-replica pool ceiling
	// of the twenty-ninth primary-line consumer
	// (internal/freshnessread, #226/#227/#228).
	FreshnessReadConns = 2
	// EntityReadConns is the default per-replica pool ceiling of the
	// thirtieth and final primary-line consumer
	// (internal/entityread, #220/#408).
	EntityReadConns = 2
	// ReadDefaultMaxConns is the default ceiling of the cohesive
	// read pool (internal/pgpools, #889).
	ReadDefaultMaxConns = 12
	// AuthWriteDefaultMaxConns is the default ceiling of the
	// cohesive auth writer pool (internal/pgpools, #889).
	AuthWriteDefaultMaxConns = 6
	// AdminWriteDefaultMaxConns is the default ceiling of the
	// cohesive admin writer pool (internal/pgpools, #889).
	AdminWriteDefaultMaxConns = 4
	// AuditWriteDefaultMaxConns is the default ceiling of the
	// optional cohesive audit pool (internal/pgpools, #889).
	AuditWriteDefaultMaxConns = 2
)

// PrimaryPerReplicaShare is the largest summed per-replica demand the
// live primary line admits: (PrimaryServerMaxConnections -
// PrimaryStandingFleet - PrimaryHeadroom) / (PrimaryMaxReplicas +
// PrimarySurgeReplicas), 124 today. All thirty primary-line
// consumers (authwrite, adminwrite, the delta-union reader, the
// collector-failure reader, the supply-chain reader, the supply-chain
// suppression writer, the code-flow reader, the code-content reader,
// the status reader, the impact reader, the repositories reader, the
// findings reader, the package-registry reader, the content reader, the
// semantic search reader, the work-item evidence reader, the
// service-catalog reader, the manifest reader, the correlations reader,
// the incident reader, the codeowners reader, the compare reader, the
// services reader, the cloud reader, the evidence reader, the infra
// reader, the replatforming reader, the cicd reader, the freshness
// reader, and the entity reader —
// 26 + 28 + 3 + 27*2 = 111
// at their defaults, PrimaryDefaultDemand) split it, so the full set at
// defaults fits with 13 per replica to spare.
func PrimaryPerReplicaShare() int {
	return (PrimaryServerMaxConnections - PrimaryStandingFleet - PrimaryHeadroom) /
		(PrimaryMaxReplicas + PrimarySurgeReplicas)
}

// PrimaryDefaultDemand is the summed per-replica demand of the
// cohesive pools (internal/pgpools, #889) at their defaults:
// read 12 + auth writer 6 + admin writer 4 = 22, inside the 24
// ceiling #889 sets and far inside the 124 share. Phase 1 lands
// this target beside the still-live legacy demand
// (LegacyPrimaryDefaultDemand); Phase 3 of #889 removes the legacy
// function and constants when the boot finishes migrating.
func PrimaryDefaultDemand() int {
	return ReadDefaultMaxConns + AuthWriteDefaultMaxConns + AdminWriteDefaultMaxConns
}

// PrimaryDefaultDemandWithAudit is PrimaryDefaultDemand plus the
// optional audit pool: 22 + 2 = 24, still <= 24 per replica.
func PrimaryDefaultDemandWithAudit() int {
	return PrimaryDefaultDemand() + AuditWriteDefaultMaxConns
}

// LegacyPrimaryDefaultDemand is the summed per-replica demand of
// the thirty legacy primary-line consumers at their defaults:
// authwrite 26, adminwrite 28, delta-union 3, then 2 each for the
// remaining readers and the suppression writer, 111 in all. It is
// the live boot demand until Phase 2 of #889 rewires the boot onto
// the cohesive pools, and Phase 3 deletes it with the legacy
// constants above.
func LegacyPrimaryDefaultDemand() int {
	return 26 + 28 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 +
		ManifestReadDefaultMaxConns + CorrelationsReadDefaultMaxConns +
		IncidentReadDefaultMaxConns + CodeownersReadConns + CompareReadConns +
		ServicesReadConns + CloudReadDefaultMaxConns +
		EvidenceReadDefaultMaxConns + InfraReadDefaultMaxConns +
		ReplatformingReadConns + CicdReadConns + FreshnessReadConns + EntityReadConns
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
