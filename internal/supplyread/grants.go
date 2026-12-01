// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the L-ADV + L-CIMG grant census of the reader role
// (satellite eshu-hq/eshu-api#295, #296, #310, #297, #298, #299),
// taken from the store SQL of advisory.CatalogStore,
// advisory.EvidenceStore, and the container-image identity stores at the pinned
// parent (see grants_pin_test.go). coreserve v0.5.0 exports no
// advisory-read manifest, so the rows are dest-authored — but in
// core's own grant vocabulary: rendering goes through
// coreserve.AdminMutationGrant.Statement, so no GRANT text is
// copied. The boot probe is dest-owned (probe.go): the pinned
// coreserve probe refuses these columns as unshaped input.
//
// The exact SELECT set, per route:
//
//   - GET advisories (#295), live query (catalog_sql.go,
//     catalog_filtered_sql.go, ghsa_newest_copy_sql.go, and the shared
//     rollup projection fragments): fact_records (fact_id, fact_kind,
//     generation_id, is_tombstone, payload, scope_id),
//     ingestion_scopes (active_generation_id, scope_id),
//     scope_generations (generation_id, scope_id, status). The
//     serve wiring resolves the rollup read on by default, so the
//     readiness probe and rollup query (catalog_rollup_sql.go, the
//     rollup store's StateReadyCheckSQL) add
//     advisory_catalog_rollup_state (backfill_complete,
//     contract_version, singleton), advisory_catalog_rollup
//     (advisory_key, cve_id, cvss_score, ecosystems, ghsa_id, kev,
//     package_ids, published_at, severity_label, sources), and
//     advisory_catalog_rollup_packages (advisory_key, token_lower).
//   - GET advisories/evidence (#296) and GET
//     vulnerabilities/{advisory_id} (#310), legacy query
//     (evidence_sql.go, evidence_sql_package_legs.go,
//     ghsa_newest_copy_sql.go): fact_records adds observed_at,
//     schema_version, source_confidence. The impact-finding anchors
//     for repository, service, and workload scopes are
//     fact_records rows of fact_kind
//     reducer_supply_chain_impact_finding, so no further table joins.
//     A non-canonical repository_id selector resolves through the
//     library's content catalog read (MatchRepositories), adding
//     ingestion_scopes (payload, scope_kind).
//
// The winners read (ReadFromWinners, ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ)
// mirrors the operator's gate: the boot forwards that one gate (and
// the catalog-rollup gate) to the library mux from dest's own
// environment (arbiter A1 on #295; cmd/eshu-api/supplychain_boot.go),
// so an anchored evidence call may read the per-support table
// exactly as core-as-configured does. Its exact SELECT set:
//   - supply_chain_impact_finding_supports (evidence_supports.go,
//     ListEvidenceFromSupportsQuery derived from evidence_sql.go:
//     the repository probe and the active-generation scan read
//     fact_id, payload, scope_id, generation_id, joining the probe
//     on repository_id): fact_id, generation_id, payload,
//     repository_id, scope_id.
//   - supply_chain_impact_finding_supports_backfill (the readiness
//     predicate SupplyChainImpactSupportsReady, supplyChainImpact-
//     SupportsReadySQL in supply_chain_impact_supports_backfill.go:
//     marker_name = $1, completed_at IS NOT NULL, contract_version
//     = $2 and contract_version > $2): completed_at,
//     contract_version, marker_name.
//   - supply_chain_impact_finding_supports_dirty (the same readiness
//     predicate's NOT EXISTS (SELECT 1 FROM ..._dirty), which names
//     no column: under column grants the EXISTS still needs SELECT
//     on at least one column — settled empirically on PG18 (denied
//     with none, served with the primary key alone)): scope_id.
//
// supply_chain_impact_canonical_winners is never granted: the
// evidence leg reads the per-support table, and no route this seam
// wires reads the canonical-winners table (that is the impact
// findings leg, a different leaf).
//
// L-CIMG (#297/#298/#299) extends the same role. All three stores
// (container_image_identities.go, container_image_identity_
// aggregates.go, container_image_identity_v3_sql.go) read only the
// view container_image_identity_current_supports (support.* plus
// every winner/grouped column the list payload builds), defined in
// migration 092a WITH (security_invoker = true): the reader needs
// SELECT on the view's own columns AND on every underlying column
// the view definition touches, settled empirically on PG18 (view
// privilege alone and table privileges alone both deny). The exact
// underlying set, from 092a's two arms and 092's tables:
//   - container_image_identity_current_supports (the view itself):
//     all 33 projected columns.
//   - container_image_identity_supports (the active-set arm):
//     every column — the view projects each one.
//   - container_image_identity_scope_state: activation_epoch,
//     active_generation_id, active_set_id, cause, collector_kind,
//     fencing_token, ingested_at, observed_at,
//     published_claim_epoch, scope_id, source_confidence,
//     source_fact_key, source_system.
//   - fact_records (the legacy-fact arm) adds collector_kind,
//     fencing_token, ingested_at, source_fact_key, source_system
//     to the L-ADV set.
//   - ingestion_scopes and scope_generations join on columns the
//     L-ADV rows already grant. The #297 handler additionally runs
//     the collector-readiness probe on an empty page
//     (collector_list_readiness_postgres.go, collectorConfigured-
//     Query: collector_instances collector_kind, enabled,
//     deactivated_at) and resolves source_repository_id through the
//     same content catalog read L-ADV grants
//     (ingestion_scopes payload, scope_kind).
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as
// the collector-failure reader lane grants them. That last row is
// future-proofing only — nothing on this lane reads
// eshu_schema_migrations; it is held so a later pin whose probe
// shapes these columns can adopt core's probe without
// re-provisioning. The dest probe itself needs only USAGE (its
// presence reads ride pg_catalog).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "advisory_catalog_rollup", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"advisory_key", "cve_id", "cvss_score", "ecosystems", "ghsa_id", "kev", "package_ids", "published_at", "severity_label", "sources"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "advisory_catalog_rollup_packages", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"advisory_key", "token_lower"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "advisory_catalog_rollup_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"backfill_complete", "contract_version", "singleton"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_instances", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "deactivated_at", "enabled"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_current_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_id", "canonical_writes", "cause", "collector_kind", "digest", "evidence_fact_ids", "fencing_token", "generation_id", "identity_id", "identity_strength", "image_ref", "ingested_at", "missing_evidence", "observed_at", "outcome", "published_claim_epoch", "reason", "repository_id", "scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "source_system", "support_id", "workload_ids"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_scope_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activation_epoch", "active_generation_id", "active_set_id", "cause", "collector_kind", "fencing_token", "ingested_at", "observed_at", "published_claim_epoch", "scope_id", "source_confidence", "source_fact_key", "source_system"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_writes", "digest", "evidence_fact_ids", "identity_strength", "image_ref", "missing_evidence", "outcome", "reason", "repository_id", "service_ids", "set_id", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "support_id", "workload_ids"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_system"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "generation_id", "payload", "repository_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports_backfill", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"completed_at", "contract_version", "marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports_dirty", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"scope_id"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the supply-chain
// store SQL reads (both landed leaves, L-ADV and L-CIMG). The boot
// probes the role against exactly these rows —
// Probe checks censusColumns (the table/column pairs flattened from
// this manifest) and nothing else; the schema-probe rows the fixture
// also grants (AdminMutationSchemaProbeGrants) are not probed here.
// The live fixture builds the role from this manifest plus those
// probe rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
