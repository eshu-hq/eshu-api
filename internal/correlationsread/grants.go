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
//     fact_records (domain_family, fact_id, fact_kind, generation_id,
//     is_tombstone, payload, scope_id) joined to ingestion_scopes
//     (active_generation_id, scope_id) and scope_generations
//     (generation_id, scope_id, status).
//
//   - Observability coverage correlations (#246,
//     observability/coverage/correlations.go,
//     listObservabilityCoverageCorrelationsQuery /
//     listObservabilityCoverageCorrelationsScopedQuery):
//     identical 3 tables and 12 columns. Handler.Content is populated by
//     serve_router.go but never read by handler.go, so zero content_*
//     tables are touched (settled live by TestCorrelationsLive).
//
//   - Kubernetes live resources (eshu#12232, go/coreserve v0.9.14,
//     kubernetes/resources_sql.go): GET kubernetes/resources and
//     kubernetes/resources/summary read
//     kubernetes_live_objects_current (migration 466). Every list and
//     identity read projects the 20 liveObjectColumns (object_id,
//     cluster_id, namespace, kind, api_version, name, labels,
//     desired_replicas, ready_replicas, pod_phase, image_refs,
//     service_account, node_name, hostnames, lb_hostnames,
//     owning_repo_id, workload_id, argocd_app, observed_at,
//     scope_id); matchPredicates adds the environment filter and
//     summaryGroupColumn adds the node_instance_type bucket, so the
//     row is those 22 columns. GET kubernetes/topology/{object_id}
//     reads the same row by object_id (BuildLookupLiveObjectsQuery)
//     before its graph hops. The repo_id filter matches owning_repo_id
//     in Postgres and, when the graph binder (enrich_target.go,
//     graph_grant.go) resolves repo object keys, ORs in those keys.
//     The table's other columns (generation_id, fencing_token,
//     group_version_resource, uid, available_replicas,
//     observation_source, metadata_summary, updated_at) are never
//     read and are not granted.
//
// Neither correlations query reads schema_version,
// collector_instances, or any function; the payload filter predicates (including observability's
// fact.payload->'source_classes' ? $10 JSONB existence check) require
// only SELECT on fact_records.payload (pg_catalog.jsonb).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "kubernetes_live_objects_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"api_version", "argocd_app", "cluster_id", "desired_replicas", "environment",
			"hostnames", "image_refs", "kind", "labels", "lb_hostnames", "name",
			"namespace", "node_instance_type", "node_name", "object_id", "observed_at",
			"owning_repo_id", "pod_phase", "ready_replicas", "scope_id",
			"service_account", "workload_id",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "observability_assets_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"asset_id", "asset_kind", "cluster_name", "datasource_uids", "environment",
			"folder_title", "labels", "metadata_summary", "name", "namespace",
			"observed_at", "provider", "provider_object_uid", "referenced_metrics",
			"sanitized_url", "scope_id", "service_name", "severity", "source_class",
			"source_instance_id", "state", "tags", "title",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the kubernetes and
// observability correlation queries read (5 tables, 57 columns:
// fact_records, ingestion_scopes, kubernetes_live_objects_current,
// observability_assets_current, and scope_generations). The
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
