// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the L-ADV + L-CIMG + L-IMPACT + L-SBOM + L-SECALERT
// grant census of the reader role (satellite eshu-hq/eshu-api#295,
// #296, #310, #297, #298, #299, #300, #301, #302, #303, #304,
// #305, #306, #307, #308, #309; L-SBOM adds zero columns — see
// below), taken from the store SQL of advisory.CatalogStore,
// advisory.EvidenceStore, the container-image identity stores,
// the impact stores, the SBOM-attestation attachment stores, and
// the security-alert reconciliation and collection-state stores
// at the pinned parent (see grants_pin_test.go). coreserve v0.6.2 exports no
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
// Through L-ADV, supply_chain_impact_canonical_winners was never
// granted: the evidence leg reads the per-support table and no
// route the seam then wired read the winners table. L-IMPACT below
// is the leaf that reaches it.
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
// L-IMPACT (#300/#301/#302/#303) extends the same role for the
// impact FindingStore, AggregateStore, GroupedInventoryStore,
// ExplanationStore (the FindingStore value again), and
// ReadinessStore the serve wiring builds from the same reader
// (serve_adapters_data.go newCoreSupplyChainHandler), plus the
// handler-level cloud owner-ledger probe. Per-gate reachability
// (read_route.go routeFor; the census is the union over both gate
// states, as L-ADV already unions its evidence legs):
//
//   - Winners gate OFF (legacy): fact_records through the
//     canonical-facts CTEs, joined to ingestion_scopes
//     (adds source_key, status) and scope_generations. The
//     protected-source predicate SQL text rides every legacy
//     statement (finding_authority_sql.go, substituted closed).
//     The branches the planner cannot fold away are
//     privilege-checked on every legacy call (settled live on
//     PG18 by the necessity sweep): the
//     scanner_image_result_* association/classification tables,
//     the static-authority revisions and evidence tables,
//     scanner_authority_epochs, the running-image source-vector
//     tables, tenants/workspaces/tenant_scope_grants, and
//     eshu_security.role_policy_state (USAGE on that schema plus
//     its five predicate columns). The advisory-vector chain
//     (scanner_advisory_* registrations, generations, receipts,
//     bindings and grants, scanner_image_result_publications and
//     reuse receipts) sits only in the derived branch the
//     substitution closes with a literal false and in the static
//     branch short-circuited by its literal true, so the planner
//     eliminates those relations before the privilege check and
//     they are NOT granted — every one of their columns served
//     byte-identically revoked in the sweep. collector_instances
//     adds claims_enabled, configuration, instance_id for the
//     surviving fragments and the readiness scanner
//     authorization.
//   - Winners gate ON: supply_chain_impact_canonical_winners IS
//     reachable through these handlers (findings_queries.go,
//     aggregates_winners_queries.go, grouped_inventory_sql.go)
//     and is granted below — the arbiter's evidence-leg exclusion
//     does not carry to this leaf, whose routes are the ones the
//     gate was built for. The watermark probe adds
//     supply_chain_impact_winners_materialization
//     (materialized_at, shard_count, shard_id, singleton: v0.6.2
//     shards the watermark per eshu#11940, migration 383).
//     Granted (scoped) and image-ref calls and
//     the precise supplement read the per-support table instead;
//     its grant arms and image CTE select *, so
//     supply_chain_impact_finding_supports widens from the
//     L-ADV five columns to every column. Explain reads supports
//     under the same readiness predicate whenever the gate is on;
//     with the gate off it reads the legacy facts. Since the
//     v0.8.1 parent (migrations 408/409) both tables carry
//     owner_scope_id, and every scoped arm matches it first and
//     falls back to the old scope column (winner_scope_id on
//     winners, scope_id on supports) only where the owner is
//     empty (findings_queries.go, aggregates_winners_queries.go,
//     grouped_inventory_sql.go, grouped_inventory_supports.go,
//     findings_supports_queries.go, explain_supports.go), so
//     owner_scope_id is granted on both: the winners predicate
//     names it, and the supports select * needs every column.
//   - Either gate: graph_node_owner (uid, winning_row) is the cloud
//     runtime probe's owner ledger. Kubernetes namespace environment
//     attribution (runtime filter, grouped inventory group_by=environment,
//     and digest hydration; eshu#12920/#12947) reads 9 columns of
//     kubernetes_live_objects_current (see grants_readmodels.go) joined
//     to ingestion_scopes and scope_generations. When Graph is wired on
//     the supply-chain mux (v0.9.14 DevSecOps dual-store security routes),
//     the kubernetes runtime probe also reads graph_node_owner and
//     fact_records (all 18 columns, including domain_family since
//     migration 513/524, via SELECT fact.* in
//     selectSupplyChainImpactRuntimeEnvironmentEvidenceQuery).
//     Readiness adds the package-consumption key tables and
//     markers, vulnerability_source_states (+ packages),
//     workflow_runs, ingestion_scopes.collector_kind (#12288), and
//     the container-image current view columns L-CIMG already grants.
//
// v0.9.14 DevSecOps security routes (#840: GET /api/v0/security/posture,
// GET /api/v0/security/cve/{cve_id}/correlation,
// GET /api/v0/security/remediation/top-actions):
//   - collector_instances adds last_observed_at and workflow_work_items
//     adds collector_instance_id for CollectorReadinessSummarySQL.
//   - content_file_secret_lines (finding_kind, language, line_number,
//     line_text, relative_path, repo_id, suppressed),
//     content_file_secret_lines_state (singleton, state), and
//     content_files (content, language, relative_path, repo_id) for
//     ContentReader.InvestigateHardcodedSecrets.
//
// L-SECALERT (#307/#308/#309) extends the same role. The primary
// paths add ZERO new columns: the list (alerts/queries.go
// listQuery), the aggregates (alerts/aggregate_queries.go), and
// the provider-scope lookup (alerts/store.go
// providerRepositoryScopesQuery) read fact_records (fact_id,
// source_confidence, payload, observed_at, ingested_at,
// generation_id, scope_id, fact_kind, is_tombstone) joined to
// ingestion_scopes (scope_id, active_generation_id) and
// scope_generations (scope_id, generation_id, status) — all
// granted above. The lookup runs only on the catalog-match==1
// branch when the matched entry yields no slug-derived scope,
// never on the 0-match graph-fallback path
// (repository_selector.go); the shard grant disjuncts
// (alerts/grant_scope.go) read only fact.scope_id. The
// conditional addition is the empty-answer
// classifier (SecurityAlertCollectionState, invoked only on an
// empty first page / zero count / empty first inventory page via
// securityAlertEmptyAnswerVerdict), whose store
// (security_alert_collection_state_postgres.go) reads:
//   - collector_instances (configuration, collector_kind,
//     enabled, deactivated_at, instance_id) — already granted.
//   - workflow_work_items (work_item_id, collector_kind,
//     scope_id, updated_at, status, last_failure_class,
//     last_failure_terminal) — the latest-work-item lateral.
//   - scope_generations adds payload (the committed generation's
//     target set), ingested_at (its ordering), and
//     freshness_hint (the retirement probe).
//   - security_alert_target_read_states (generation_id,
//     unread_total, unread_reasons) and
//     security_alert_unread_repositories (generation_id,
//     repository, reason) — the unread leg.
//   - fact_work_items (scope_id, domain, status) — the reducer
//     queue depth, read only for a collection-healthy verdict.
//
// The grant-slug catalog read behind a scoped unanchored verdict
// (security_alert_grant_scope.go) rides the already-granted
// ingestion_scopes catalog columns and never executes for the
// shared-key class this lane serves (unscoped access).
//
// L-SBOM (#304/#305/#306) extends the same role with ZERO new
// columns, re-verified live against this manifest as-is: the list
// (sbom_attestation_attachments.go) and the GROUPING SETS count
// plus inventory (sbom_attestation_attachment_aggregates.go) read
// fact_records (fact_id, source_confidence, payload, scope_id,
// generation_id, fact_kind, is_tombstone) joined to
// ingestion_scopes (scope_id, active_generation_id) and
// scope_generations (scope_id, generation_id, status) — all
// granted above; the missing-evidence leg reads the
// already-granted container_image_identity_current_supports view
// (digest, canonical_writes, outcome, source_repository_ids,
// workload_ids, service_ids) on the FULL invoker underlay L-CIMG
// grants (a security-invoker view needs every underlying column
// its definition touches, not just the six this leaf projects);
// only empty list pages attach collector readiness from
// collector_instances (collector_kind, enabled, deactivated_at
// and siblings already granted) — the count and inventory empty
// answers carry no readiness envelope; a non-canonical
// repository_id resolves through the already-granted catalog read
// on ingestion_scopes (payload, scope_kind, scope_id). No row
// below changes for this leaf.
//
// The role also holds AdminMutationSchemaProbeGrants (USAGE plus
// SELECT on eshu_schema_migrations); the dest probe checks only
// censusColumns via pg_catalog.
var baseGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "eshu_security", Privilege: coreserve.AdminMutationPrivilegeUsage},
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
		Columns: []string{"claims_enabled", "collector_kind", "configuration", "deactivated_at", "enabled", "instance_id", "last_observed_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_file_secret_lines", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"finding_kind", "language", "line_number", "line_text", "relative_path", "repo_id", "suppressed"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_file_secret_lines_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"singleton", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"content", "language", "relative_path", "repo_id"},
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
		Columns: []string{"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "graph_node_owner", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"uid", "winning_row"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "collector_kind", "payload", "scope_id", "scope_kind", "source_key", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "package_manifest_consumption_key_backfill_markers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "package_manifest_consumption_key_dirty_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "package_manifest_consumption_keys", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"ecosystem", "fact_id", "generation_id", "package_name", "repository_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "package_registry_identity_keys", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"ecosystem", "fact_id", "generation_id", "package_id", "package_name", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "eshu_security", Table: "role_policy_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active", "database_identity", "database_oid", "policy_revision", "singleton"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_authority_epochs", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active", "authority_epoch", "authority_key", "authority_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_result_advisory_dependencies", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"advisory_generation_id", "advisory_scope_id", "authority_epoch", "authority_id", "authority_kind", "publication_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_result_evidence_associations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"authority_epoch", "authority_id", "authority_kind", "evidence_class", "evidence_fact_id", "finding_fact_id", "publication_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_result_fact_associations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"finding_fact_id", "publication_id", "scan_generation_id", "scan_scope_id", "tenant_id", "workspace_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_result_fact_classifications", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"finding_fact_id", "lifecycle", "source_class"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_scan_fact_associations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "fencing_token", "payload_sha256", "result_receipt_id", "scan_generation_id", "scan_scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_scan_results", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"binding_id", "claim_fencing_token", "claim_id", "claim_owner_id", "completed_authority_vector", "result_receipt_id", "scan_generation_id", "scan_scope_id", "work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_target_attempts", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"binding_id", "claim_fencing_token", "claim_id", "claim_owner_id", "completed_authority_vector", "scan_scope_id", "status", "work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_target_sources", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"binding_id", "canonical_observation_id", "pinned_database_identity", "pinned_producer_grant_epoch", "pinned_registry_epoch", "pinned_role_policy_revision", "pinned_scope_grant_epoch", "pinned_source_activation_epoch", "pinned_source_instance_epoch", "pinned_tenant_epoch", "pinned_workspace_epoch", "policy_revision_hash", "registry", "registry_domain_config_sha256", "repository", "runtime_digest", "runtime_digest_kind", "runtime_image_reference", "scan_scope_id", "scanner_collector_instance_id", "source_collector_instance_id", "source_generation_id", "source_scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_image_targets", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"authorization_domain", "authorization_namespace", "manifest_digest", "scan_scope_id", "subject_class", "tenant_id", "workspace_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_running_image_active_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activation_epoch", "active", "producer_instance_id", "published_generation_id", "source_scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_running_image_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"observation_class", "principal_oid", "producer_grant_epoch", "producer_instance_id", "publication_epoch", "source_generation_id", "source_scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_running_image_observations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"observation_class", "observation_id", "producer_class", "producer_instance_id", "registry", "repository", "runtime_digest", "runtime_digest_kind", "runtime_image_reference", "source_generation_id", "source_scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_running_image_producer_grants", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active", "grant_epoch", "observation_class", "principal_oid", "producer_class", "producer_instance_id", "source_scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_static_impact_finding_authority_revisions", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"advisory_dependency_count", "finding_fact_id", "finding_payload_sha256", "impact_fencing_token", "impact_generation_id", "impact_scope_id", "pinned_database_identity", "pinned_role_policy_revision"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scanner_static_impact_public_advisory_evidence", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activation_epoch", "evidence_fact_id", "evidence_payload_sha256", "finding_fact_id", "generation_receipt_id", "impact_fencing_token", "registration_epoch", "registration_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"freshness_hint", "generation_id", "ingested_at", "payload", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "security_alert_target_read_states", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "unread_reasons", "unread_total"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "security_alert_unread_repositories", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "reason", "repository"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_canonical_winners", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem", "finding_id", "image_ref", "impact_status", "match_reason", "observed_version", "owner_scope_id", "package_id", "payload", "priority_bucket", "priority_score", "repository_id", "severity_bucket", "source_confidence", "subject_digest", "suppression_expires_at", "suppression_state", "winner_fact_id", "winner_scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem", "fact_id", "finding_id", "generation_id", "has_payload_finding_id", "image_ref", "impact_status", "key_presence", "known_exploited", "match_reason", "observed_version", "owner_scope_id", "package_id", "payload", "priority_bucket", "priority_score", "repository_id", "scope_id", "severity_bucket", "source_confidence", "stable_fact_key", "subject_digest", "suppression_state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports_backfill", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"completed_at", "contract_version", "marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_finding_supports_dirty", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "supply_chain_impact_winners_materialization", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"materialized_at", "shard_count", "shard_id", "singleton"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "tenant_scope_grants", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"effective_at", "expires_at", "policy_revision_hash", "scope_id", "subject_class", "tenant_id", "tombstoned_at", "workspace_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "tenants", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"policy_revision_hash", "status", "tenant_id", "tombstoned_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "vulnerability_source_state_packages", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_instance_id", "ecosystem", "package_name", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "vulnerability_source_states", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_instance_id", "ecosystem", "freshness_state", "last_attempt_at", "last_error_class", "last_success_at", "next_retry_at", "result_count", "scope_id", "source", "terminal_status", "updated_at", "warning_count", "window_end", "window_start"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_runs", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"requested_collector", "requested_scope_set", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_instance_id", "collector_kind", "last_failure_class", "last_failure_terminal", "scope_id", "status", "updated_at", "work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workspaces", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"policy_revision_hash", "status", "tenant_id", "tombstoned_at", "workspace_id"},
	},
}

// grants is the union of baseGrants, cloudPostureGrants (migration-482 Wave
// 3 tables, see grants_cloudposture.go), and readModelGrants (migration 466
// kubernetes_live_objects_current and migration 497 read-model tables, see
// grants_readmodels.go).
var grants = slices.Concat(baseGrants, cloudPostureGrants, readModelGrants)

// Grants returns the reader role's least-privilege manifest: USAGE on
// public and eshu_security plus one column-level SELECT row per
// table the supply-chain store SQL reads (the landed leaves L-ADV,
// L-CIMG, L-IMPACT, L-SBOM, and L-SECALERT). The boot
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
