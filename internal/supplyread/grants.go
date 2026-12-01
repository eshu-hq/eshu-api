// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the L-ADV grant census of the reader role (satellite
// eshu-hq/eshu-api#295, #296, #310), taken from the store SQL of
// advisory.CatalogStore and advisory.EvidenceStore at the pinned
// parent (see grants_pin_test.go). coreserve v0.4.1 exports no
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
// The winners read (ReadFromWinners) is off in the dest mux: the boot
// passes Getenv nil exactly as the pilot does, so the library
// resolves its default read models (rollup on, winners off) and the
// supply_chain_impact_finding_supports table the winners leg reads
// stays ungranted and unreachable. Granting it is a later leaf's
// census row, with the gate wiring that makes it reachable.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as
// the collector-failure reader lane grants them, so a later pin
// whose probe shapes these columns can adopt core's probe without
// re-provisioning; the dest probe itself needs only USAGE (its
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
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the L-ADV store SQL
// reads. The boot probes the role against it (unioned with the probe's
// own rows) and the live fixture builds the role from it alone. It
// returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
