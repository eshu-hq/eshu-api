// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type tableGrantSpec struct {
	schema  string
	table   string
	columns []string
}

var freshnessTableSpecs = []tableGrantSpec{
	{
		schema: "public",
		table:  "changed_since_key_state",
		columns: []string{
			"fact_category",
			"fact_kind",
			"scope_id",
			"stable_fact_key",
		},
	},
	{
		schema: "public",
		table:  "changed_since_link_deltas",
		columns: []string{
			"classification",
			"current_fact_kind",
			"current_state",
			"current_tombstoned",
			"fact_category",
			"generation_id",
			"prior_fact_kind",
			"prior_generation_id",
			"prior_state",
			"scope_id",
			"stable_fact_key",
		},
	},
	{
		schema: "public",
		table:  "changed_since_links",
		columns: []string{
			"content_entities_keys",
			"delta_rows",
			"digest_version",
			"facts_keys",
			"files_keys",
			"generation_id",
			"link_kind",
			"prior_generation_id",
			"scope_id",
		},
	},
	{
		schema: "public",
		table:  "changed_since_scope_cursor",
		columns: []string{
			"digest_version",
			"scope_id",
			"state_activation_seq",
			"state_generation_id",
		},
	},
	{
		schema: "public",
		table:  "fact_records",
		columns: []string{
			"fact_id",
			"fact_kind",
			"generation_id",
			"is_tombstone",
			"observed_at",
			"payload",
			"scope_id",
			"stable_fact_key",
		},
	},
	{
		schema: "public",
		table:  "fact_work_items",
		columns: []string{
			"failure_class",
			"failure_details",
			"failure_message",
			"generation_id",
			"scope_id",
			"status",
			"updated_at",
			"work_item_id",
		},
	},
	{
		schema: "public",
		table:  "generation_retention_events",
		columns: []string{
			"generation_id_hash",
			"generation_observed_at",
			"scope_id_hash",
		},
	},
	{
		schema: "public",
		table:  "ingestion_scopes",
		columns: []string{
			"active_generation_id",
			"collector_kind",
			"observed_at",
			"scope_id",
			"scope_kind",
			"source_key",
			"source_system",
		},
	},
	{
		schema: "public",
		table:  "scope_generations",
		columns: []string{
			"activated_at",
			"freshness_hint",
			"generation_id",
			"ingested_at",
			"is_delta",
			"observed_at",
			"scope_id",
			"status",
			"superseded_at",
			"trigger_kind",
		},
	},
	{
		schema: "public",
		table:  "service_evidence_snapshots",
		columns: []string{
			"evidence_family",
			"generation_id",
			"is_tombstone",
			"payload_hash",
			"service_evidence_key",
		},
	},
	{
		schema: "public",
		table:  "service_materialization_generations",
		columns: []string{
			"activated_at",
			"generation_id",
			"observed_at",
			"scope_id",
			"service_id",
			"status",
		},
	},
}

// Grants returns a fresh copy of the least-privilege schema and
// column-level SELECT grants required by ReaderRole.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, 0, 1+len(freshnessTableSpecs))
	out = append(out, coreserve.AdminMutationGrant{
		Kind:      coreserve.AdminMutationObjectSchema,
		Schema:    "public",
		Privilege: coreserve.AdminMutationPrivilegeUsage,
	})
	for _, spec := range freshnessTableSpecs {
		out = append(out, coreserve.AdminMutationGrant{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    spec.schema,
			Table:     spec.table,
			Columns:   slices.Clone(spec.columns),
			Privilege: coreserve.AdminMutationPrivilegeSelect,
		})
	}
	return out
}

func censusColumns() (schemas, tables, columns []string) {
	for _, spec := range freshnessTableSpecs {
		for _, col := range spec.columns {
			schemas = append(schemas, spec.schema)
			tables = append(tables, spec.table)
			columns = append(columns, col)
		}
	}
	return schemas, tables, columns
}
