// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifestread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant census of the manifest-dependencies
// reader role (epic eshu-hq/eshu-api#69, issue #268,
// GET /api/v0/repository/manifest-dependencies; record
// docs/decisions/repository-manifest-census.md), derived from the Postgres
// SQL executed by coreserve.NewCoreServeMux through
// manifest.NewPostgresManifestDependencyStore and
// postgres.FactStore.ListActiveRepositoryManifestDependencyFacts at the
// pinned parent (see grants_pin_test.go). coreserve v0.8.2 exports no
// manifest-read grant list, so the rows are dest-authored in core's grant
// vocabulary and rendered through AdminMutationGrant.Statement.
//
// Exact SELECT set across the seven SQL statements this route can execute
// inside one read-only repeatable-read delta-overlay snapshot:
//
//   - Active and derived base pages (manifest_dependency_read_sql.go
//     listActiveRepositoryManifestDependencyFactsQuery, rewritten by
//     delta_overlay_query.go deriveDeltaOverlayBaseQuery; scanned by
//     backfill/scan.go ScanFactEnvelopeWithPayloadSize):
//     fact_records (17 columns: collector_kind, domain_family, fact_id,
//     fact_kind, fencing_token, generation_id, is_tombstone, observed_at,
//     payload, schema_version, scope_id, source_confidence, source_fact_key,
//     source_record_id, source_system, source_uri, stable_fact_key;
//     domain_family joined at coreserve v0.9.24, where
//     manifest_dependency_read_sql.go prunes every leg on
//     fact.domain_family = 'code'),
//     ingestion_scopes (active_generation_id, scope_id), and
//     scope_generations (activated_at, delta_baseline_commit_sha,
//     delta_union_base_commit_sha, generation_id, is_delta, scope_id,
//     source_commit_sha, status).
//   - Delta-overlay target lookup (delta_overlay_query.go
//     deltaOverlayTargetsQuery): ingestion_scopes (active_generation_id,
//     scope_id) and scope_generations (activated_at,
//     delta_baseline_commit_sha, delta_union_base_commit_sha,
//     generation_id, is_delta, scope_id, source_commit_sha, status).
//   - Freshness lookup (active_repository_manifest_dependency.go
//     repositoryManifestFreshnessQuery): ingestion_scopes
//     (active_generation_id, scope_id) and scope_generations
//     (generation_id, observed_at, scope_id, status).
//   - Delta-union base resolution (delta_union_base.go
//     deltaUnionBaseQuery): scope_generations (activated_at,
//     generation_id, ingested_at, is_delta, scope_id, source_commit_sha,
//     status).
//   - Retention prune probe for superseded bases (delta_union_base.go
//     deltaUnionBasePrunedQuery): generation_retention_events
//     (generation_id_hash, scope_id_hash).
//   - Delta-overlay inputs read (delta_overlay_query.go
//     deltaOverlayInputsQuery): the same 17 fact_records columns.
//
// No custom Postgres function is called on this route, and
// eshu_schema_migrations is never read.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"collector_kind", "domain_family", "fact_id", "fact_kind",
			"fencing_token", "generation_id", "is_tombstone", "observed_at",
			"payload", "schema_version", "scope_id", "source_confidence",
			"source_fact_key", "source_record_id", "source_system", "source_uri",
			"stable_fact_key",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "generation_retention_events", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id_hash", "scope_id_hash"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha",
			"generation_id", "ingested_at", "is_delta", "observed_at",
			"scope_id", "source_commit_sha", "status",
		},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the manifest
// dependency store SQL reads. The boot probes the role against exactly
// these rows (Probe), and the live fixture builds the role from exactly
// these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
