// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packageregistryread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the grant census of the package-registry reader role (epic
// eshu-hq/eshu-api#69, vehicle PR for #248-#254), taken from the
// Postgres SQL the pinned coreserve mux runs behind the seven D4
// package-registry GETs at the pinned parent (see grants_pin_test.go).
// coreserve v0.8.2 exports no package-registry-read manifest, so the
// rows are dest-authored — but in core's own grant vocabulary:
// rendering goes through coreserve.AdminMutationGrant.Statement, so no
// GRANT text is copied. The boot probe is dest-owned (probe.go): the
// pinned coreserve probe refuses these columns as unshaped input.
//
// The exact SELECT set, per store (pin paths are under
// internal/query/ at the pinned parent):
//
//   - Correlation read (package/registry/correlations.go,
//     listPackageRegistryCorrelationsQuery, behind the correlations
//     route and, twice per request, the dependency-chains route):
//     fact_records (domain_family, fact_id, fact_kind, schema_version,
//     payload, scope_id, generation_id, is_tombstone) joined to
//     ingestion_scopes (scope_id, active_generation_id) and
//     scope_generations (scope_id, generation_id, status). The
//     payload subfields (package_id, repository_id,
//     relationship_kind, candidate_repository_ids) and the
//     package_ids and relationship_kinds array filters are JSONB
//     path reads, so the payload column is the only grant they need.
//   - Vulnerability-hint read (package/registry/vulnerability_hints_store.go,
//     listPackageVulnerabilityHintsQuery, core #12729, added at the
//     coreserve v0.9.22 sync; one statement per non-empty packages
//     page): fact_records (domain_family, fact_id, fact_kind, schema_version,
//     payload, scope_id, generation_id, is_tombstone) joined to
//     ingestion_scopes (scope_id, active_generation_id) and
//     scope_generations (scope_id, generation_id, status). The hint
//     fields and the per-package match are JSONB reads of payload. It
//     reads only columns the correlation read already needs, so it
//     adds no grant row.
//   - Collector readiness (collector_list_readiness_postgres.go,
//     collectorConfiguredQuery, behind the four package
//     registry reads that gate a list on a configured collector:
//     packages, versions, dependencies, and correlations;
//     dependency-chains has no readiness caller and the count and
//     inventory routes never touch PG):
//     collector_instances (collector_kind, enabled, deactivated_at).
//   - Repository selector catalog (content_reader_repository_catalog.go
//     MatchRepositories, reached from selector/selector.go
//     ResolveExactForAccess behind the correlations and
//     dependency-chains routes for any repository_id value that is
//     not a canonical id; added by the #248 leaf, unchanged by #250):
//     ingestion_scopes (scope_id, scope_kind, payload).
//     The id, name, path, local_path, remote_url, and repo_slug
//     subfields are JSONB path reads of payload. The library builds
//     this Content store from the same pool (serve_router.go), so the
//     shared key reaches it whenever the pool is present.
//
// Probe semantics are at-least only on sufficiency, not on
// destructive or uncensused privilege (#709): the probe judges
// that every census privilege is present and files held excess
// incompatible naming it.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as
// the sibling reader lanes grant them; nothing on this lane reads
// eshu_schema_migrations, it is future-proofing only.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_instances", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "deactivated_at", "enabled"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "schema_version", "scope_id"},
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
// public plus one column-level SELECT row per table the package
// registry family's store SQL reads. The boot probes the role
// against exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
