// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// secretsIAMGrants is the grant census of the secrets/IAM read family
// (eshu-hq/eshu-api#269–#273, docs/decisions/secrets-iam-census.md
// "Tables, columns, privileges"), taken from the store SQL the pinned
// coreserve mux runs for the five GET /api/v0/secrets-iam/* handlers at
// the pinned parent (see grants_secretsiam_pin_test.go). The pin paths
// are under internal/query/secrets/ there.
//
// Every statement of the family shares one join (trust_chain.go,
// posture_stores.go, summary.go):
//
//	fact_records AS fact
//	JOIN ingestion_scopes AS scope
//	  ON scope.scope_id = fact.scope_id
//	 AND scope.active_generation_id = fact.generation_id
//	JOIN scope_generations AS generation
//	  ON generation.scope_id = fact.scope_id
//	 AND generation.generation_id = fact.generation_id
//	WHERE fact.fact_kind = $1 AND fact.is_tombstone = FALSE
//	  AND generation.status = 'active'
//
// The four list statements project fact.fact_id and fact.payload and
// filter on fact.scope_id, fact.fact_id, and payload->> keys; the
// posture-summary rollup groups a payload->> key and filters on
// fact.scope_id. So the column set below covers all five routes,
// including every column used only in WHERE, JOIN, ORDER BY, or GROUP
// BY. No statement calls a function that needs EXECUTE (only COALESCE,
// NULLIF, COUNT, and ->>), and the pinned migrations
// (001_ingestion_scopes.sql, 002_scope_generations.sql,
// 003_fact_records.sql) define no view or row-level security over these
// tables. The posture-summary graph leg reads Neo4j, not this role.
var secretsIAMGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// SecretsIAMGrants returns the secrets/IAM family's census rows alone, a
// subset of Grants. The live proof sweeps these columns for necessity.
// It returns a deep copy.
func SecretsIAMGrants() []coreserve.AdminMutationGrant { return cloneGrants(secretsIAMGrants) }
