// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloudread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege 7-table grant manifest of the shared cloud
// reader role (epic eshu-hq/eshu-api#69), censused from every Postgres
// statement executed behind:
//
//   - GET /api/v0/cloud/inventory (#202):
//     fact_records, ingestion_scopes, and scope_generations.
//   - GET /api/v0/cloud/resources (#203) and GET /api/v0/cloud/resources/summary:
//     cloud_resource_origin_inputs (9 columns, #12444 stamped origin read
//     model), graph_node_owner (uid, winning_row),
//     graph_node_owner_backfill_state (backfill_key, #12438/#12444 stamped
//     summary gate), fact_records, ingestion_scopes, and scope_generations.
//   - GET /api/v0/cloud/dns-records (#12224):
//     dns_records_current (all 20 columns), ingestion_scopes (adding status),
//     and scope_generations.
//   - GET /api/v0/cloud/ssm-host-inventory (#204):
//     fact_records (all 18 columns, including domain_family for partition
//     pruning since eshu#12927), ingestion_scopes, and scope_generations.
//   - POST /api/v0/cloud/runtime-drift/findings (#370):
//     fact_records and ingestion_scopes.
//
// Probe semantics are at-least only on sufficiency, not on
// destructive or uncensused privilege (#709); zero views, zero SQL
// functions, and zero write privileges are included.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cloud_resource_origin_inputs", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"config_repo_id", "fact_id", "generation_id", "is_tombstone",
			"leg", "management_origin", "match_key", "observed_at", "scope_id",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "dns_records_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"account_id", "alias_target_dns_name", "alias_target_hosted_zone_id",
			"generation_id", "hosted_zone_id", "hosted_zone_name",
			"is_fingerprinted", "normalized_record_name", "owning_repo_id",
			"provider", "record_name", "record_type", "record_uid",
			"region", "scope_id", "target_cloud_resource_uid", "targets",
			"ttl", "updated_at", "zone_cloud_resource_uid",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id",
			"ingested_at", "is_tombstone", "observed_at", "payload", "schema_version",
			"scope_id", "source_confidence", "source_fact_key", "source_record_id",
			"source_system", "source_uri", "stable_fact_key",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "graph_node_owner", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"uid", "winning_row"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "graph_node_owner_backfill_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"backfill_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id", "scope_kind", "source_key", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on public
// plus one column-level SELECT row per table the four cloud handlers read.
// The boot probes the role against exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
