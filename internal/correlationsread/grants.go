// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package correlationsread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant census of the shared correlations
// reader role (epic eshu-hq/eshu-api#69 Wave 2: kubernetes #244 and
// observability #246; records docs/decisions/kubernetes-census.md and
// docs/decisions/observability-census.md), taken from the Postgres SQL
// the pinned coreserve.NewCoreServeMux runs for both routes at the
// pinned parent (see grants_pin_test.go). coreserve v0.8.2 exports no
// correlations-read manifest, so the rows are dest-authored in core's
// grant vocabulary: Statement renders each row, so no GRANT text is
// copied.
//
// The exact SELECT set (paths under internal/query/ at the pinned
// parent):
//
//   - Kubernetes correlations (#244, kubernetes/correlations.go,
//     listKubernetesCorrelationsQuery /
//     listKubernetesCorrelationsScopedQuery):
//     fact_records (fact_id, fact_kind, generation_id, is_tombstone,
//     payload, scope_id) joined to ingestion_scopes
//     (active_generation_id, scope_id) and scope_generations
//     (generation_id, scope_id, status).
//   - Observability coverage correlations (#246,
//     observability/coverage/correlations.go,
//     listObservabilityCoverageCorrelationsQuery /
//     listObservabilityCoverageCorrelationsScopedQuery):
//     identical 3 tables and 11 columns. Handler.Content is populated by
//     serve_router.go but never read by handler.go, so zero content_*
//     tables are touched (settled live by TestCorrelationsLive).
//
// Neither query reads schema_version, collector_instances, or any
// function; the payload filter predicates (including observability's
// fact.payload->'source_classes' ? $10 JSONB existence check) require
// only SELECT on fact_records.payload (pg_catalog.jsonb).
var grants = []coreserve.AdminMutationGrant{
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

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the kubernetes and
// observability correlation queries read (3 tables, 11 columns). The
// boot probes the role against exactly these rows (Probe), and the live
// fixtures build the role from exactly these rows. It returns a deep
// copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
