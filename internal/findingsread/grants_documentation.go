// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// documentationGrants is the grant census of the documentation read
// family (eshu-hq/eshu-api#213–#218, docs/decisions/documentation-census.md
// "Statements and columns" and "Grant manifest"), taken from the store
// SQL the pinned coreserve mux runs for the six
// GET /api/v0/documentation/* handlers at the pinned parent (see
// grants_documentation_pin_test.go). The pin paths are under
// internal/query/ there.
//
// Thirteen statement shapes (Q1–Q13) read three tables. The column set
// is every column any of them references anywhere in its body —
// projection, JOIN, WHERE, ORDER BY, GROUP BY — for the shared-key
// (AllScopes) caller the local lane serves:
//
//   - fact_records: the findings, facts, target, source-only,
//     packet, and aggregate reads project and filter fact_id,
//     fact_kind, generation_id, is_tombstone, observed_at, payload,
//     scope_id, and the three source columns (source_system,
//     source_uri, source_record_id) the facts and target pages return.
//   - ingestion_scopes: the active-generation binding (scope_id,
//     active_generation_id), the empty-scope label (status), the
//     repository-scope lookup on facts?repo= (source_key, payload),
//     the findings page's scope payload, and, since eshu#12265
//     (527a1f832f68), the fleet-wide facts/search CROSS JOIN LATERAL
//     read (documentation_repository_scope.go), which filters, orders,
//     and projects scope_kind to drive unanchored q/source_system/
//     space_key/document_class reads from the documentation and
//     repository scopes.
//   - scope_generations: the generation label and the source-only
//     counts (scope_id, generation_id, status).
//
// A missing grant can be silent here: the repository-scope lookup
// swallows its own error (documentation_repository_scope.go), so a
// revoked ingestion_scopes.source_key turns facts?repo= into a
// different 200, not a failure. The boot probe judges every column of
// this manifest, and the live proof compares bodies, not statuses.
//
// No statement calls a function that needs EXECUTE (only built-ins:
// jsonb_build_object, jsonb_build_array, jsonb_typeof, COALESCE,
// NULLIF, LOWER, substr, length, COUNT), and the pinned migrations
// (001_ingestion_scopes.sql, 002_scope_generations.sql,
// 003_fact_records.sql) define no view or row-level security over these
// tables. The documentation routes have no graph leg.
var documentationGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone",
			"observed_at", "payload", "scope_id", "source_record_id", "source_system", "source_uri",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind", "source_key", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// DocumentationGrants returns the documentation family's census rows
// alone, a subset of Grants. The live proof sweeps these columns for
// necessity. It returns a deep copy.
func DocumentationGrants() []coreserve.AdminMutationGrant { return cloneGrants(documentationGrants) }
