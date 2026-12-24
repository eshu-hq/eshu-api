# Reference: Postgres roles for eshu-api

`eshu-api` connects to Postgres through three cohesive least-privilege
roles, plus one optional append-only audit role
(`eshu-hq/eshu-api#889`). Deployment charts (see `eshu-hq/eshu-deploy#88`)
provision the logins below and apply the `GRANT` blocks on this page.
The blocks are rendered from the grant censuses in `internal/pgpools`
by `pgpools.RenderRoleSQL`; `TestPostgresRolesDocMatchesRender` in that
package fails when this page and the censuses drift apart, so never edit
a block by hand without changing the census in the same commit.

## Roles and connection budget

| Postgres role | Pool env vars | Default ceiling | Purpose |
| --- | --- | --- | --- |
| `eshu_api_read` | `ESHU_API_READ_DSN`, `ESHU_API_READ_MAX_CONNS` | 12 | SELECT-only reads for every query lane |
| `eshu_api_auth_write` | `ESHU_API_AUTH_WRITE_DSN`, `ESHU_API_AUTH_WRITE_MAX_CONNS` | 6 | Identity and auth tables (sessions, credentials, providers, roles) |
| `eshu_api_admin_write` | `ESHU_API_ADMIN_WRITE_DSN`, `ESHU_API_ADMIN_WRITE_MAX_CONNS` | 4 | Admin mutations and supply-chain suppressions |
| `eshu_api_audit_write` (optional) | `ESHU_API_AUDIT_WRITE_DSN`, `ESHU_API_AUDIT_WRITE_MAX_CONNS` | 2 | Append-only governance audit writes, isolated from both writers |

Default per-replica budget: 12 + 6 + 4 = **22 connections**, or **24**
with the optional audit pool. The total is always at most 24 at the
defaults, down from 121 connections across the 56 legacy per-lane
pools, and always inside the primary-line share the boot enforces.
Minimum ceilings: `ESHU_API_READ_MAX_CONNS` accepts no value below 4
(the findings IaC dead-code concurrency floor), and each writer
ceiling accepts no value below 2.

Each pool needs its **own login identity**: the boot refuses two DSNs
that resolve to the same user, because sharing one credential would
erase the boundary the separate roles exist to hold. Every connection
is primary-pinned — it refuses a superuser login, a standby, and a
read-only primary, and forces `search_path=public` — so provision
plain non-superuser `LOGIN` roles on the primary and let the DSN name
the role as its user. Suggested shape (passwords and connection
limits are the chart's choice):

```text
CREATE ROLE eshu_api_read LOGIN;
CREATE ROLE eshu_api_auth_write LOGIN;
CREATE ROLE eshu_api_admin_write LOGIN;
CREATE ROLE eshu_api_audit_write LOGIN;  -- only with audit isolation
```

Apply the grants after the core schema migrations have created the
tables, functions, and sequences they name. `GRANT` is idempotent, so
re-apply the full page on upgrade; revoking grants an old release held
is a separate, deliberate step this page does not automate.

## Least-privilege invariants

The boot probes judge each connected role against exactly these
censuses and leave a role's lanes unconfigured on any missing or
excess privilege:

- `eshu_api_read` holds **zero write grants**: no `INSERT`, `UPDATE`,
  or `DELETE` on any table.
- `eshu_api_auth_write` holds **zero privileges on core pipeline
  tables** (for example `fact_records`, `fact_work_items`,
  `ingestion_scopes`, `content_files`).
- `eshu_api_admin_write` holds **zero write privileges on auth
  tables** (for example `identity_users`, `browser_sessions`,
  `identity_local_credentials`).
- **No role** holds `UPDATE` or `DELETE` on
  `governance_audit_events`: audit rows are append-only everywhere.
- `eshu_api_audit_write` holds nothing beyond schema `USAGE`, the
  audit append, and the schema-migration ledger read in its block.

## Optional audit isolation

The writer blocks below render the default three-role deployment, in
which audit appends ride the writer that produced them: each writer
block includes the `governance_audit_events` append grants. When you
set `ESHU_API_AUDIT_WRITE_DSN`, audit appends move to
`eshu_api_audit_write` and the probes judge both writers **without**
the append grants. So under audit isolation, omit exactly these lines
from the writer grants (and apply the audit block instead):

- from `eshu_api_auth_write`: the `GRANT INSERT` line on
  `governance_audit_events`;
- from `eshu_api_admin_write`: the `GRANT INSERT` line and the
  `GRANT SELECT ("event_id")` line on `governance_audit_events`.

## `eshu_api_read`

Rendered by `RenderRoleSQL(Read, "eshu_api_read", false)`.

```sql
GRANT USAGE ON SCHEMA "eshu_security" TO "eshu_api_read";
GRANT SELECT ("active", "database_identity", "database_oid", "policy_revision", "singleton") ON TABLE "eshu_security"."role_policy_state" TO "eshu_api_read";
GRANT EXECUTE ON FUNCTION "public"."eshu_content_substring_indexes_valid"() TO "eshu_api_read";
GRANT EXECUTE ON FUNCTION "public"."eshu_require_content_lower_trgm_index_ready"() TO "eshu_api_read";
GRANT EXECUTE ON FUNCTION "public"."eshu_require_content_substring_indexes_ready"() TO "eshu_api_read";
GRANT USAGE ON SCHEMA "public" TO "eshu_api_read";
GRANT SELECT ("created_at", "decision_id", "detail", "evidence_id", "evidence_kind", "source_handle") ON TABLE "public"."admission_decision_evidence" TO "eshu_api_read";
GRANT SELECT ("anchor_id", "anchor_kind", "candidate_id", "candidate_kind", "canonical_write", "confidence_basis", "confidence_bucket", "confidence_score", "decided_at", "decision_id", "domain", "domain_state", "freshness_cause", "freshness_observed_at", "freshness_state", "generation_id", "payload_version", "recommended_action", "redaction_reason", "redaction_state", "scope_id", "source_handles", "state", "updated_at") ON TABLE "public"."admission_decisions" TO "eshu_api_read";
GRANT SELECT ("advisory_key", "cve_id", "cvss_score", "ecosystems", "ghsa_id", "kev", "package_ids", "published_at", "severity_label", "sources") ON TABLE "public"."advisory_catalog_rollup" TO "eshu_api_read";
GRANT SELECT ("advisory_key", "token_lower") ON TABLE "public"."advisory_catalog_rollup_packages" TO "eshu_api_read";
GRANT SELECT ("backfill_complete", "contract_version", "singleton") ON TABLE "public"."advisory_catalog_rollup_state" TO "eshu_api_read";
GRANT SELECT ("not_before", "received_at", "status") ON TABLE "public"."aws_freshness_triggers" TO "eshu_api_read";
GRANT SELECT ("account_id", "api_call_count", "budget_exhausted", "collector_instance_id", "commit_status", "credential_failed", "failure_class", "failure_message", "generation_id", "last_completed_at", "last_observed_at", "last_started_at", "last_successful_at", "region", "relationship_count", "resource_count", "scope_id", "service_kind", "status", "tag_observation_count", "throttle_count", "updated_at", "warning_count") ON TABLE "public"."aws_scan_status" TO "eshu_api_read";
GRANT SELECT ("fact_category", "fact_kind", "scope_id", "stable_fact_key") ON TABLE "public"."changed_since_key_state" TO "eshu_api_read";
GRANT SELECT ("classification", "current_fact_kind", "current_state", "current_tombstoned", "fact_category", "generation_id", "prior_fact_kind", "prior_generation_id", "prior_state", "scope_id", "stable_fact_key") ON TABLE "public"."changed_since_link_deltas" TO "eshu_api_read";
GRANT SELECT ("content_entities_keys", "delta_rows", "digest_version", "facts_keys", "files_keys", "generation_id", "link_kind", "prior_generation_id", "scope_id") ON TABLE "public"."changed_since_links" TO "eshu_api_read";
GRANT SELECT ("attempt_activation_seq", "attempt_count", "digest_version", "last_failure_class", "next_attempt_at", "poisoned_activation_seq", "poisoned_at", "scope_id", "state_activation_seq", "state_generation_id", "updated_at") ON TABLE "public"."changed_since_scope_cursor" TO "eshu_api_read";
GRANT SELECT ("branch", "commit_sha", "deployment_id", "environment", "environment_url", "fact_id", "log_url", "observed_at", "original_environment", "production_environment", "provider", "provider_created_at", "provider_updated_at", "repository_id", "scope_id", "status", "status_id", "task", "transient_environment") ON TABLE "public"."cicd_deployments_current" TO "eshu_api_read";
GRANT SELECT ("actor", "branch", "commit_sha", "environment", "event", "fact_id", "observed_at", "provider", "provider_repository_id", "provider_updated_at", "repository_id", "result", "run_attempt", "run_id", "run_number", "scope_id", "started_at", "status", "triggering_actor", "url", "workflow_id", "workflow_name", "workflow_path") ON TABLE "public"."cicd_runs_current" TO "eshu_api_read";
GRANT SELECT ("account_id", "alias", "environment", "fencing_token", "generation_id", "observed_at", "org_unit_id", "org_unit_path", "provider", "scope_id", "status", "tags", "updated_at") ON TABLE "public"."cloud_account_metadata_current" TO "eshu_api_read";
GRANT SELECT ("config_repo_id", "fact_id", "generation_id", "is_tombstone", "leg", "management_origin", "match_key", "observed_at", "scope_id") ON TABLE "public"."cloud_resource_origin_inputs" TO "eshu_api_read";
GRANT SELECT ("account_id", "aws_service", "category", "check_id", "console_url", "dedup_key", "description", "error_count", "fencing_token", "generation_id", "last_updated_at", "name", "observed_at", "ok_count", "pillars", "provider", "recommendation_arn", "recommended_action", "region", "scope_id", "source", "status", "suppressed_count", "updated_at", "warning_count") ON TABLE "public"."cloud_trusted_advisor_checks_current" TO "eshu_api_read";
GRANT SELECT ("account_id", "aws_service", "check_id", "correlation_anchors", "dedup_key", "exclusion_status", "fencing_token", "generation_id", "is_excluded", "last_updated_at", "metadata", "observed_at", "provider", "recommendation_arn", "region", "resource_arn", "resource_id", "resource_type", "scope_id", "source", "status", "target_resource_id", "updated_at") ON TABLE "public"."cloud_trusted_advisor_resources_current" TO "eshu_api_read";
GRANT SELECT ("account_id", "archived_count", "cve_id", "dedup_key", "epss_score", "exploit_available", "fencing_token", "finding_id", "finding_type", "first_seen_at", "fix_available", "fixed_version", "generation_id", "image_digest", "image_tags", "installed_version", "last_seen_at", "observed_at", "package_name", "platform", "provider", "record_state", "region", "remediation_action", "repository_name", "resource_arn", "resource_id", "resource_type", "scope_id", "severity_label", "severity_score", "source_service", "title", "updated_at") ON TABLE "public"."cloud_vulnerability_findings" TO "eshu_api_read";
GRANT SELECT ("account_id", "critical_count", "critical_with_exploit_and_fix_count", "eol_status", "exposure_tier", "fencing_token", "fix_app_dep", "fix_kernel_reboot", "fix_os_update", "generation_id", "high_count", "image_digest", "image_tags", "informational_count", "last_scanned_at", "low_count", "medium_count", "no_fix_yet", "observed_at", "open_internet_ports", "platform", "provider", "public_exploit_count", "region", "repository_name", "resource_arn", "resource_id", "resource_type", "scan_status", "scan_status_reason", "scope_id", "source_service", "total_findings_count", "truncated", "updated_at") ON TABLE "public"."cloud_vulnerability_posture_current" TO "eshu_api_read";
GRANT SELECT ("account_id", "captured_at", "cve_id", "exploit_available", "finding_key", "fix_available", "fixed_version", "generation_id", "image_digest", "installed_version", "last_scanned_at", "package_name", "platform", "provider", "region", "resource_active", "resource_id", "resource_type", "scan_status", "scope_id", "severity_label", "snapshot_date", "source_service", "truncated") ON TABLE "public"."cloud_vulnerability_snapshots" TO "eshu_api_read";
GRANT SELECT ("entity_id", "fp_exact", "fp_renamed", "repo_id", "token_count") ON TABLE "public"."code_function_fingerprint" TO "eshu_api_read";
GRANT SELECT ("generation_id", "repository_id", "scope_id", "truncated", "verdict_schema_epoch") ON TABLE "public"."code_reachability_repository_watermarks" TO "eshu_api_read";
GRANT SELECT ("confidence", "depth", "entity_id", "evidence", "generation_id", "min_resolution_method", "observed_at", "repository_id", "root_entity_id", "root_kinds", "scope_id", "state", "updated_at") ON TABLE "public"."code_reachability_rows" TO "eshu_api_read";
GRANT SELECT ("entity_id", "generation_id", "repository_id", "root_kind", "scope_id", "verdict") ON TABLE "public"."code_root_verdicts" TO "eshu_api_read";
GRANT SELECT ("collector_instance_id", "collector_kind", "evidence_source", "generation_id", "last_ingested_at", "last_observed_at", "observation_count", "scope_id", "source_system") ON TABLE "public"."collector_evidence_summary" TO "eshu_api_read";
GRANT SELECT ("collector_kind", "failure_class", "last_dead_lettered_at", "replay_count", "source_system", "status") ON TABLE "public"."collector_generation_dead_letters" TO "eshu_api_read";
GRANT SELECT ("bootstrap", "claims_enabled", "collector_kind", "configuration", "deactivated_at", "display_name", "enabled", "extension_hosted", "instance_id", "last_observed_at", "mode", "projection_current", "scan_interval_ns", "updated_at") ON TABLE "public"."collector_instances" TO "eshu_api_read";
GRANT SELECT ("acknowledged_at", "actor_class", "collector_instance_id", "collector_kind", "correlation_id", "failure_at", "failure_class", "reason", "scope_id", "work_item_id") ON TABLE "public"."collector_terminal_failure_acknowledgements" TO "eshu_api_read";
GRANT SELECT ("activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_id", "canonical_writes", "cause", "collector_kind", "digest", "evidence_fact_ids", "fencing_token", "generation_id", "identity_id", "identity_strength", "image_ref", "ingested_at", "missing_evidence", "observed_at", "outcome", "published_claim_epoch", "reason", "repository_id", "scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "source_system", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_current_supports" TO "eshu_api_read";
GRANT SELECT ("activation_epoch", "active_generation_id", "active_set_id", "cause", "collector_kind", "fencing_token", "ingested_at", "observed_at", "published_claim_epoch", "scope_id", "source_confidence", "source_fact_key", "source_system") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_read";
GRANT SELECT ("base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_writes", "digest", "evidence_fact_ids", "identity_strength", "image_ref", "missing_evidence", "outcome", "reason", "repository_id", "service_ids", "set_id", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_supports" TO "eshu_api_read";
GRANT SELECT ("end_line", "entity_id", "entity_name", "entity_type", "indexed_at", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line") ON TABLE "public"."content_entities" TO "eshu_api_read";
GRANT SELECT ("reference_kind", "reference_value", "relative_path", "repo_id") ON TABLE "public"."content_file_references" TO "eshu_api_read";
GRANT SELECT ("finding_kind", "language", "line_number", "line_text", "relative_path", "repo_id", "suppressed") ON TABLE "public"."content_file_secret_lines" TO "eshu_api_read";
GRANT SELECT ("singleton", "state") ON TABLE "public"."content_file_secret_lines_state" TO "eshu_api_read";
GRANT SELECT ("artifact_type", "commit_sha", "content", "content_hash", "content_lower", "indexed_at", "language", "line_count", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_read";
GRANT SELECT ("singleton", "state") ON TABLE "public"."content_substring_index_state" TO "eshu_api_read";
GRANT SELECT ("marker_name") ON TABLE "public"."cross_scope_completion_upgrade_markers" TO "eshu_api_read";
GRANT SELECT ("account_id", "alias_target_dns_name", "alias_target_hosted_zone_id", "generation_id", "hosted_zone_id", "hosted_zone_name", "is_fingerprinted", "normalized_record_name", "owning_repo_id", "provider", "record_name", "record_type", "record_uid", "region", "scope_id", "target_cloud_resource_uid", "targets", "ttl", "updated_at", "zone_cloud_resource_uid") ON TABLE "public"."dns_records_current" TO "eshu_api_read";
GRANT SELECT ("gate_class", "gate_unit_id", "generation_id", "ready", "scope_id") ON TABLE "public"."domain_readiness_gates" TO "eshu_api_read";
GRANT SELECT ("document_count", "generation_id", "projection_revision", "scope_id", "state") ON TABLE "public"."eshu_search_document_projection_state" TO "eshu_api_read";
GRANT SELECT ("document", "document_id", "document_length", "generation_id", "repo_id", "scope_id", "source_kind") ON TABLE "public"."eshu_search_index_documents" TO "eshu_api_read";
GRANT SELECT ("average_document_length", "document_count", "generation_id", "scope_id") ON TABLE "public"."eshu_search_index_stats" TO "eshu_api_read";
GRANT SELECT ("document_id", "generation_id", "scope_id", "term", "term_frequency", "term_key") ON TABLE "public"."eshu_search_index_terms" TO "eshu_api_read";
GRANT SELECT ("build_state", "created_at", "document_id", "embedding_content_hash", "embedding_dimensions", "embedding_model_id", "failure_class", "generation_id", "last_success_at", "provider_profile_id", "scope_id", "source_class", "updated_at", "vector_index_version") ON TABLE "public"."eshu_search_vector_metadata" TO "eshu_api_read";
GRANT SELECT ("build_fence", "embedding_model_id", "generation_id", "projection_revision", "provider_profile_id", "scope_id", "source_class", "state", "vector_index_version") ON TABLE "public"."eshu_search_vector_scope_state" TO "eshu_api_read";
GRANT SELECT ("created_at", "document_id", "embedding_content_hash", "embedding_dimensions", "embedding_model_id", "generation_id", "provider_profile_id", "scope_id", "source_class", "updated_at", "vector_index_version", "vector_values") ON TABLE "public"."eshu_search_vector_values" TO "eshu_api_read";
GRANT SELECT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_read";
GRANT SELECT ("created_at", "failure_class", "generation_id", "operator_note", "prior_admission_wait_attempts", "replay_attempt_baseline", "replay_event_id", "scope_id", "work_item_id") ON TABLE "public"."fact_replay_events" TO "eshu_api_read";
GRANT SELECT ("admission_wait_attempts", "attempt_count", "claim_until", "conflict_domain", "conflict_key", "container_image_identity_claim_epoch", "container_image_identity_v2_authorized_status", "container_image_identity_v2_required", "container_image_identity_v3_authorized_status", "container_image_identity_v3_required", "created_at", "cross_scope_completion_ack_epoch", "cross_scope_interest_ack_epoch", "cross_scope_interest_unbounded", "cross_scope_producer_relevant", "cross_scope_replay_required", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "interested_digests", "interested_image_refs", "interested_repository_ids", "last_attempt_at", "last_requeue_reason", "lease_owner", "next_attempt_at", "payload", "provenance_edge_identity_upgrade_required", "reopened_at", "replay_attempt_baseline", "scope_id", "source_paced_waits", "stage", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_read";
GRANT SELECT ("generation_id_hash", "generation_observed_at", "scope_id_hash") ON TABLE "public"."generation_retention_events" TO "eshu_api_read";
GRANT SELECT ("actor_class", "decision", "event_type", "occurred_at", "reason_code", "scope_class") ON TABLE "public"."governance_audit_events" TO "eshu_api_read";
GRANT SELECT ("uid", "winning_row") ON TABLE "public"."graph_node_owner" TO "eshu_api_read";
GRANT SELECT ("backfill_key") ON TABLE "public"."graph_node_owner_backfill_state" TO "eshu_api_read";
GRANT SELECT ("acceptance_unit_id", "generation_id", "keyspace", "phase", "scope_id", "source_run_id") ON TABLE "public"."graph_projection_phase_state" TO "eshu_api_read";
GRANT SELECT ("artifact_name", "artifact_path", "confidence", "evidence", "family", "finding", "generation_id", "limitations", "observed_at", "reachability", "repo_id", "scope_id", "updated_at") ON TABLE "public"."iac_reachability_rows" TO "eshu_api_read";
GRANT SELECT ("setup_completed_at", "tenant_id", "workspace_id") ON TABLE "public"."identity_bootstrap_credentials" TO "eshu_api_read";
GRANT SELECT ("brand_preset", "display_label", "provider_config_id", "provider_kind", "status", "tenant_id", "tombstoned_at") ON TABLE "public"."identity_provider_configs" TO "eshu_api_read";
GRANT SELECT ("require_sso", "tenant_id") ON TABLE "public"."identity_sign_in_policies" TO "eshu_api_read";
GRANT SELECT ("alert_count", "created_at", "escalation_policy_id", "escalation_policy_name", "incident_id", "incident_number", "incident_updated_at", "observed_at", "provider", "resolved_at", "sanitized_html_url", "scope_id", "service_id", "service_name", "severity", "status", "team_ids", "team_names", "title", "triggered_by_rule", "triggering_alerts", "urgency") ON TABLE "public"."incidents_current" TO "eshu_api_read";
GRANT SELECT ("data_type", "entity_id", "entity_name", "environment", "generation_id", "kind", "label", "provider", "relative_path", "repo_id", "resource_category", "resource_service", "resource_type", "service_kind") ON TABLE "public"."infra_resource_entities" TO "eshu_api_read";
GRANT SELECT ("marked_at", "repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_read";
GRANT SELECT ("active_generation_id", "collector_kind", "observed_at", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_read";
GRANT SELECT ("api_version", "argocd_app", "cluster_id", "desired_replicas", "environment", "generation_id", "group_version_resource", "hostnames", "image_refs", "kind", "labels", "lb_hostnames", "name", "namespace", "node_instance_type", "node_name", "object_id", "observed_at", "owning_repo_id", "pod_phase", "ready_replicas", "scope_id", "service_account", "workload_id") ON TABLE "public"."kubernetes_live_objects_current" TO "eshu_api_read";
GRANT SELECT ("asset_id", "asset_kind", "cluster_name", "datasource_uids", "environment", "folder_title", "labels", "metadata_summary", "name", "namespace", "observed_at", "provider", "provider_object_uid", "referenced_metrics", "sanitized_url", "scope_id", "service_name", "severity", "source_class", "source_instance_id", "state", "tags", "title") ON TABLE "public"."observability_assets_current" TO "eshu_api_read";
GRANT SELECT ("marker_name") ON TABLE "public"."package_manifest_consumption_key_backfill_markers" TO "eshu_api_read";
GRANT SELECT ("scope_id") ON TABLE "public"."package_manifest_consumption_key_dirty_scopes" TO "eshu_api_read";
GRANT SELECT ("ecosystem", "fact_id", "generation_id", "package_name", "repository_id", "scope_id") ON TABLE "public"."package_manifest_consumption_keys" TO "eshu_api_read";
GRANT SELECT ("ecosystem", "fact_id", "generation_id", "package_id", "package_name", "scope_id") ON TABLE "public"."package_registry_identity_keys" TO "eshu_api_read";
GRANT SELECT ("description", "entity_id", "entity_kind", "escalation_policy_id", "escalation_policy_name", "metadata_summary", "name", "observed_at", "provider", "sanitized_html_url", "scope_id", "service_id", "service_name", "service_type", "supporting_service_id", "team_ids", "team_names", "vendor_id", "vendor_name") ON TABLE "public"."pagerduty_entities_current" TO "eshu_api_read";
GRANT SELECT ("created_at", "decision_id", "detail", "evidence_id", "evidence_kind", "fact_id") ON TABLE "public"."projection_decision_evidence" TO "eshu_api_read";
GRANT SELECT ("confidence_reason", "confidence_score", "created_at", "decision_id", "decision_type", "provenance_summary", "repository_id", "source_run_id", "subject", "work_item_id") ON TABLE "public"."projection_decisions" TO "eshu_api_read";
GRANT SELECT ("decided_at", "domain", "fact_id", "fact_kind", "failure_class", "generation_id", "missing_field", "scope_id") ON TABLE "public"."reducer_input_invalid_facts" TO "eshu_api_read";
GRANT SELECT ("work_item_id") ON TABLE "public"."reducer_waiting_items" TO "eshu_api_read";
GRANT SELECT ("generation_id", "run_id", "scope", "status") ON TABLE "public"."relationship_generations" TO "eshu_api_read";
GRANT SELECT ("entity_count", "entity_indexed_at", "entity_types", "file_count", "file_indexed_at", "languages", "repo_id") ON TABLE "public"."repository_content_coverage_summaries" TO "eshu_api_read";
GRANT SELECT ("head_sha", "indexed_at", "is_default", "name", "observed_at", "ref_kind", "repo_id") ON TABLE "public"."repository_refs" TO "eshu_api_read";
GRANT SELECT ("requested_at", "scope_id") ON TABLE "public"."repository_reindex_requests" TO "eshu_api_read";
GRANT SELECT ("phase", "readmitted_at", "repo_id", "requested_at", "retired_at", "retirement_id", "scope_id", "state") ON TABLE "public"."repository_retirements" TO "eshu_api_read";
GRANT SELECT ("classified_at", "evaluated_at", "last_listed_at", "liveness_window_seconds", "scope_id", "selector_id", "state", "state_cycle_count", "state_since", "successor_slug", "upstream_classification") ON TABLE "public"."repository_selection_observations" TO "eshu_api_read";
GRANT SELECT ("confidence", "details", "evidence_count", "generation_id", "rationale", "relationship_type", "resolution_source", "resolved_id", "source_entity_id", "source_repo_id", "target_entity_id", "target_repo_id") ON TABLE "public"."resolved_relationships" TO "eshu_api_read";
GRANT SELECT ("ingester", "reindex_request_requested_at") ON TABLE "public"."runtime_ingester_control" TO "eshu_api_read";
GRANT SELECT ("component_id", "component_key", "component_type", "cpe", "dependency_scope", "document_id", "ecosystem", "fact_id", "licenses", "observed_at", "package_id", "package_name", "purl", "repository_ids", "scope_id", "subject_digest", "supplier_name", "version", "workload_ids") ON TABLE "public"."sbom_components_current" TO "eshu_api_read";
GRANT SELECT ("active", "authority_epoch", "authority_key", "authority_kind") ON TABLE "public"."scanner_authority_epochs" TO "eshu_api_read";
GRANT SELECT ("advisory_generation_id", "advisory_scope_id", "authority_epoch", "authority_id", "authority_kind", "publication_id") ON TABLE "public"."scanner_image_result_advisory_dependencies" TO "eshu_api_read";
GRANT SELECT ("authority_epoch", "authority_id", "authority_kind", "evidence_class", "evidence_fact_id", "finding_fact_id", "publication_id") ON TABLE "public"."scanner_image_result_evidence_associations" TO "eshu_api_read";
GRANT SELECT ("finding_fact_id", "publication_id", "scan_generation_id", "scan_scope_id", "tenant_id", "workspace_id") ON TABLE "public"."scanner_image_result_fact_associations" TO "eshu_api_read";
GRANT SELECT ("finding_fact_id", "lifecycle", "source_class") ON TABLE "public"."scanner_image_result_fact_classifications" TO "eshu_api_read";
GRANT SELECT ("fact_id", "fact_kind", "fencing_token", "payload_sha256", "result_receipt_id", "scan_generation_id", "scan_scope_id") ON TABLE "public"."scanner_image_scan_fact_associations" TO "eshu_api_read";
GRANT SELECT ("binding_id", "claim_fencing_token", "claim_id", "claim_owner_id", "completed_authority_vector", "result_receipt_id", "scan_generation_id", "scan_scope_id", "work_item_id") ON TABLE "public"."scanner_image_scan_results" TO "eshu_api_read";
GRANT SELECT ("binding_id", "claim_fencing_token", "claim_id", "claim_owner_id", "completed_authority_vector", "scan_scope_id", "status", "work_item_id") ON TABLE "public"."scanner_image_target_attempts" TO "eshu_api_read";
GRANT SELECT ("binding_id", "canonical_observation_id", "pinned_database_identity", "pinned_producer_grant_epoch", "pinned_registry_epoch", "pinned_role_policy_revision", "pinned_scope_grant_epoch", "pinned_source_activation_epoch", "pinned_source_instance_epoch", "pinned_tenant_epoch", "pinned_workspace_epoch", "policy_revision_hash", "registry", "registry_domain_config_sha256", "repository", "runtime_digest", "runtime_digest_kind", "runtime_image_reference", "scan_scope_id", "scanner_collector_instance_id", "source_collector_instance_id", "source_generation_id", "source_scope_id") ON TABLE "public"."scanner_image_target_sources" TO "eshu_api_read";
GRANT SELECT ("authorization_domain", "authorization_namespace", "manifest_digest", "scan_scope_id", "subject_class", "tenant_id", "workspace_id") ON TABLE "public"."scanner_image_targets" TO "eshu_api_read";
GRANT SELECT ("activation_epoch", "active", "producer_instance_id", "published_generation_id", "source_scope_id") ON TABLE "public"."scanner_running_image_active_scopes" TO "eshu_api_read";
GRANT SELECT ("observation_class", "principal_oid", "producer_grant_epoch", "producer_instance_id", "publication_epoch", "source_generation_id", "source_scope_id", "status") ON TABLE "public"."scanner_running_image_generations" TO "eshu_api_read";
GRANT SELECT ("observation_class", "observation_id", "producer_class", "producer_instance_id", "registry", "repository", "runtime_digest", "runtime_digest_kind", "runtime_image_reference", "source_generation_id", "source_scope_id") ON TABLE "public"."scanner_running_image_observations" TO "eshu_api_read";
GRANT SELECT ("active", "grant_epoch", "observation_class", "principal_oid", "producer_class", "producer_instance_id", "source_scope_id") ON TABLE "public"."scanner_running_image_producer_grants" TO "eshu_api_read";
GRANT SELECT ("advisory_dependency_count", "finding_fact_id", "finding_payload_sha256", "impact_fencing_token", "impact_generation_id", "impact_scope_id", "pinned_database_identity", "pinned_role_policy_revision") ON TABLE "public"."scanner_static_impact_finding_authority_revisions" TO "eshu_api_read";
GRANT SELECT ("activation_epoch", "evidence_fact_id", "evidence_payload_sha256", "finding_fact_id", "generation_receipt_id", "impact_fencing_token", "registration_epoch", "registration_id") ON TABLE "public"."scanner_static_impact_public_advisory_evidence" TO "eshu_api_read";
GRANT SELECT ("activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha", "freshness_hint", "generation_id", "ingested_at", "is_delta", "observed_at", "payload", "scope_id", "source_commit_sha", "status", "superseded_at", "trigger_kind") ON TABLE "public"."scope_generations" TO "eshu_api_read";
GRANT SELECT ("embedding_model_id", "materialized_at", "provider_profile_id", "source_class", "vector_index_version") ON TABLE "public"."search_vector_build_materialization" TO "eshu_api_read";
GRANT SELECT ("generation_id", "unread_reasons", "unread_total") ON TABLE "public"."security_alert_target_read_states" TO "eshu_api_read";
GRANT SELECT ("generation_id", "reason", "repository") ON TABLE "public"."security_alert_unread_repositories" TO "eshu_api_read";
GRANT SELECT ("alert_kind", "coverage_state", "generation_id", "incomplete_reasons", "observed_at", "provider", "scope_id", "truncated") ON TABLE "public"."security_scanning_alert_coverage_current" TO "eshu_api_read";
GRANT SELECT ("alert_key", "alert_kind", "category", "closed_at", "commit_sha", "cwes", "dismissed_reason", "end_line", "fact_id", "file_path", "location_type", "multi_repo", "observed_at", "provider", "provider_alert_id", "provider_alert_number", "provider_created_at", "provider_repository_id", "provider_updated_at", "publicly_leaked", "push_protection_bypassed", "ref", "repository_id", "repository_name", "resolution", "rule_id", "rule_name", "rule_severity", "scope_id", "secret_type", "secret_type_display_name", "severity", "source_url", "start_line", "state", "tool_name", "tool_version", "validity") ON TABLE "public"."security_scanning_alerts_current" TO "eshu_api_read";
GRANT SELECT ("acl_state", "actor_class", "budget_metadata", "failure_class", "guard_reason", "guard_state", "policy_reason", "policy_state", "provider_kind", "provider_profile_class", "provider_profile_id", "source_class", "status", "updated_at") ON TABLE "public"."semantic_extraction_jobs" TO "eshu_api_read";
GRANT SELECT ("evidence_family", "generation_id", "is_tombstone", "payload_hash", "service_evidence_key") ON TABLE "public"."service_evidence_snapshots" TO "eshu_api_read";
GRANT SELECT ("activated_at", "generation_id", "observed_at", "scope_id", "service_id", "status") ON TABLE "public"."service_materialization_generations" TO "eshu_api_read";
GRANT SELECT ("acceptance_unit_id", "generation_id", "scope_id", "source_run_id") ON TABLE "public"."shared_projection_acceptance" TO "eshu_api_read";
GRANT SELECT ("acceptance_unit_id", "completed_at", "created_at", "generation_id", "is_refresh_intent", "payload", "projection_domain", "reopened_at", "repository_id", "scope_id", "source_run_id") ON TABLE "public"."shared_projection_intents" TO "eshu_api_read";
GRANT SELECT ("lease_expires_at", "lease_owner", "projection_domain") ON TABLE "public"."shared_projection_partition_leases" TO "eshu_api_read";
GRANT SELECT ("as_of", "computed_at", "model_key", "pass_duration_ms", "row_count", "rows", "schema_version", "source_sha256") ON TABLE "public"."status_summary_snapshots" TO "eshu_api_read";
GRANT SELECT ("advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem", "finding_id", "image_ref", "impact_status", "match_reason", "observed_version", "owner_scope_id", "package_id", "payload", "priority_bucket", "priority_score", "repository_id", "severity_bucket", "source_confidence", "subject_digest", "suppression_expires_at", "suppression_state", "winner_fact_id", "winner_scope_id") ON TABLE "public"."supply_chain_impact_canonical_winners" TO "eshu_api_read";
GRANT SELECT ("advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem", "fact_id", "finding_id", "generation_id", "has_payload_finding_id", "image_ref", "impact_status", "key_presence", "known_exploited", "match_reason", "observed_version", "owner_scope_id", "package_id", "payload", "priority_bucket", "priority_score", "repository_id", "scope_id", "severity_bucket", "source_confidence", "stable_fact_key", "subject_digest", "suppression_state") ON TABLE "public"."supply_chain_impact_finding_supports" TO "eshu_api_read";
GRANT SELECT ("partial_causes", "partial_evidence", "partial_since", "scope_id") ON TABLE "public"."supply_chain_impact_scope_pass_state" TO "eshu_api_read";
GRANT SELECT ("materialized_at", "shard_count", "shard_id", "singleton") ON TABLE "public"."supply_chain_impact_winners_materialization" TO "eshu_api_read";
GRANT SELECT ("effective_at", "expires_at", "policy_revision_hash", "scope_id", "subject_class", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."tenant_scope_grants" TO "eshu_api_read";
GRANT SELECT ("policy_revision_hash", "status", "tenant_id", "tombstoned_at") ON TABLE "public"."tenants" TO "eshu_api_read";
GRANT SELECT ("generation_id", "line_number", "module_name", "normalized_source", "raw_version", "relative_path", "repo_id", "scope_id", "source", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch") ON TABLE "public"."terraform_module_declarations" TO "eshu_api_read";
GRANT SELECT ("constraints", "generation_id", "hash_count", "line_number", "provider_alias", "provider_name", "provider_source", "raw_version", "relative_path", "repo_id", "scope_id", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch") ON TABLE "public"."terraform_provider_declarations" TO "eshu_api_read";
GRANT SELECT ("alias_name", "auth_method", "bound_namespaces", "bound_service_account_join_keys", "capabilities", "configured_roles", "engine_type", "entity_key", "entity_kind", "entity_name", "fact_id", "generation_id", "group_name", "kv_path", "metadata", "mount_path", "namespace", "observed_at", "policy_name", "policy_names", "role_name", "rule_count", "rules", "scope_id", "vault_cluster_id") ON TABLE "public"."vault_inventory_current" TO "eshu_api_read";
GRANT SELECT ("collector_instance_id", "ecosystem", "package_name", "scope_id") ON TABLE "public"."vulnerability_source_state_packages" TO "eshu_api_read";
GRANT SELECT ("collector_instance_id", "ecosystem", "freshness_state", "last_attempt_at", "last_error_class", "last_success_at", "next_retry_at", "result_count", "scope_id", "source", "terminal_status", "updated_at", "warning_count", "window_end", "window_start") ON TABLE "public"."vulnerability_source_states" TO "eshu_api_read";
GRANT SELECT ("decision", "event_kind", "provider", "pull_request_number", "pull_request_title", "pull_request_url", "received_at", "ref", "repository_full_name", "status", "target_sha", "trigger_id") ON TABLE "public"."webhook_refresh_triggers" TO "eshu_api_read";
GRANT SELECT ("components", "created_at", "epic_key", "external_links", "fact_id", "fix_versions", "generation_id", "issue_links", "issue_type", "labels", "linked_repository_ids", "observed_at", "parent_key", "priority", "project_key", "project_name", "provider", "provider_work_item_id", "resolution", "resolved_at", "scope_id", "source_url", "sprint_name", "sprint_state", "status", "subtask_keys", "summary", "updated_at", "work_item_key") ON TABLE "public"."work_items_current" TO "eshu_api_read";
GRANT SELECT ("domain", "engaged", "engaged_at", "signal") ON TABLE "public"."workflow_claim_pacing" TO "eshu_api_read";
GRANT SELECT ("claimed_at", "lease_expires_at", "status", "work_item_id") ON TABLE "public"."workflow_claims" TO "eshu_api_read";
GRANT SELECT ("status", "updated_at") ON TABLE "public"."workflow_run_completeness" TO "eshu_api_read";
GRANT SELECT ("requested_collector", "requested_scope_set", "status", "updated_at") ON TABLE "public"."workflow_runs" TO "eshu_api_read";
GRANT SELECT ("collector_instance_id", "collector_kind", "created_at", "last_failure_class", "last_failure_operation", "last_failure_terminal", "scope_id", "source_system", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."workflow_work_items" TO "eshu_api_read";
GRANT SELECT ("policy_revision_hash", "status", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."workspaces" TO "eshu_api_read";
```

## `eshu_api_auth_write`

Rendered by `RenderRoleSQL(AuthWrite, "eshu_api_auth_write", true)`:
the `governance_audit_events` insert is the audit append folded in
for the default three-role deployment (see above).

```sql
GRANT USAGE ON SCHEMA "public" TO "eshu_api_auth_write";
GRANT INSERT ("absolute_expires_at", "all_scopes", "allowed_permission_data_classes", "allowed_permission_features", "allowed_repository_ids", "allowed_scope_ids", "created_at", "csrf_token_hash", "external_auth_stale_after", "external_auth_validated_at", "external_group_hashes", "external_provider_config_id", "external_subject_id_hash", "idle_expires_at", "issued_at", "last_seen_at", "permission_catalog_enforced", "policy_revision_hash", "revoked_at", "role_ids", "session_hash", "subject_class", "subject_id_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."browser_sessions" TO "eshu_api_auth_write";
GRANT SELECT ("absolute_expires_at", "all_scopes", "allowed_permission_data_classes", "allowed_permission_features", "allowed_repository_ids", "allowed_scope_ids", "csrf_token_hash", "external_auth_stale_after", "external_auth_validated_at", "external_group_hashes", "external_provider_config_id", "external_subject_id_hash", "idle_expires_at", "issued_at", "last_seen_at", "permission_catalog_enforced", "policy_revision_hash", "revoked_at", "role_ids", "session_hash", "subject_class", "subject_id_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."browser_sessions" TO "eshu_api_auth_write";
GRANT UPDATE ("absolute_expires_at", "all_scopes", "allowed_permission_data_classes", "allowed_permission_features", "allowed_repository_ids", "allowed_scope_ids", "csrf_token_hash", "external_auth_stale_after", "external_auth_validated_at", "external_group_hashes", "external_provider_config_id", "external_subject_id_hash", "idle_expires_at", "issued_at", "last_seen_at", "permission_catalog_enforced", "policy_revision_hash", "revoked_at", "role_ids", "subject_class", "subject_id_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."browser_sessions" TO "eshu_api_auth_write";
GRANT INSERT ("actor_class", "actor_id_hash", "correlation_id", "decision", "event_id", "event_type", "occurred_at", "persisted_at", "policy_revision_hash", "reason_code", "scope_class", "scope_id_hash", "service_principal_id", "tenant_id", "workspace_id") ON TABLE "public"."governance_audit_events" TO "eshu_api_auth_write";
GRANT SELECT ("actor_class", "actor_id_hash", "correlation_id", "decision", "event_id", "event_type", "occurred_at", "policy_revision_hash", "reason_code", "scope_class", "scope_id_hash", "service_principal_id", "tenant_id", "workspace_id") ON TABLE "public"."governance_audit_events" TO "eshu_api_auth_write";
GRANT SELECT ("consumed_at", "envelope_present", "key_id", "sealed_credential", "setup_completed_at", "subject_id_hash", "tenant_id", "workspace_id") ON TABLE "public"."identity_bootstrap_credentials" TO "eshu_api_auth_write";
GRANT UPDATE ("consumed_at", "sealed_credential", "setup_completed_at", "subject_id_hash", "username_hash") ON TABLE "public"."identity_bootstrap_credentials" TO "eshu_api_auth_write";
GRANT INSERT ("break_glass_code_hash", "created_at", "disabled_at", "enabled_at", "expires_at", "policy_revision_hash", "reason_code", "recovery_id", "status", "subject_id_hash", "tenant_id", "updated_at", "used_at", "workspace_id") ON TABLE "public"."identity_break_glass_windows" TO "eshu_api_auth_write";
GRANT SELECT ("break_glass_code_hash", "disabled_at", "enabled_at", "expires_at", "policy_revision_hash", "reason_code", "recovery_id", "status", "subject_id_hash", "tenant_id", "updated_at", "used_at", "workspace_id") ON TABLE "public"."identity_break_glass_windows" TO "eshu_api_auth_write";
GRANT UPDATE ("break_glass_code_hash", "disabled_at", "enabled_at", "expires_at", "policy_revision_hash", "reason_code", "status", "updated_at", "used_at") ON TABLE "public"."identity_break_glass_windows" TO "eshu_api_auth_write";
GRANT SELECT ("disabled_at", "external_identity_id", "external_subject_id_hash", "group_claims_hash", "provider_config_id", "status", "tombstoned_at", "user_id") ON TABLE "public"."identity_external_subjects" TO "eshu_api_auth_write";
GRANT INSERT ("consumed_at", "created_at", "expires_at", "issued_at", "provider_config_id", "redirect_uri_hash", "return_to_path", "state_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."identity_github_login_states" TO "eshu_api_auth_write";
GRANT SELECT ("consumed_at", "expires_at", "issued_at", "provider_config_id", "redirect_uri_hash", "return_to_path", "state_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."identity_github_login_states" TO "eshu_api_auth_write";
GRANT UPDATE ("consumed_at", "updated_at") ON TABLE "public"."identity_github_login_states" TO "eshu_api_auth_write";
GRANT INSERT ("accepted_at", "accepted_by_user_id", "created_at", "expires_at", "invite_code_hash", "invite_id", "invitee_handle_hash", "inviter_subject_id_hash", "policy_revision_hash", "revoked_at", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at", "workspace_id") ON TABLE "public"."identity_invitations" TO "eshu_api_auth_write";
GRANT SELECT ("accepted_at", "created_at", "expires_at", "invite_code_hash", "invite_id", "invitee_handle_hash", "inviter_subject_id_hash", "policy_revision_hash", "revoked_at", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at", "workspace_id") ON TABLE "public"."identity_invitations" TO "eshu_api_auth_write";
GRANT UPDATE ("accepted_at", "accepted_by_user_id", "expires_at", "invite_code_hash", "invitee_handle_hash", "inviter_subject_id_hash", "policy_revision_hash", "revoked_at", "role_id", "status", "tombstoned_at", "updated_at") ON TABLE "public"."identity_invitations" TO "eshu_api_auth_write";
GRANT DELETE ON TABLE "public"."identity_local_auth_attempts" TO "eshu_api_auth_write";
GRANT INSERT ("failed_attempts", "last_failed_at", "locked_until", "updated_at", "user_id") ON TABLE "public"."identity_local_auth_attempts" TO "eshu_api_auth_write";
GRANT SELECT ("failed_attempts", "last_failed_at", "locked_until", "updated_at", "user_id") ON TABLE "public"."identity_local_auth_attempts" TO "eshu_api_auth_write";
GRANT UPDATE ("failed_attempts", "last_failed_at", "locked_until", "updated_at") ON TABLE "public"."identity_local_auth_attempts" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "credential_id", "expires_at", "must_change_password", "password_algorithm", "password_hash", "password_parameters_hash", "revoked_at", "rotated_at", "status", "user_id") ON TABLE "public"."identity_local_credentials" TO "eshu_api_auth_write";
GRANT SELECT ("must_change_password", "password_hash", "revoked_at", "rotated_at", "status", "user_id") ON TABLE "public"."identity_local_credentials" TO "eshu_api_auth_write";
GRANT UPDATE ("revoked_at", "status") ON TABLE "public"."identity_local_credentials" TO "eshu_api_auth_write";
GRANT INSERT ("assignment_source", "created_at", "effective_at", "expires_at", "policy_revision_hash", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at", "user_id", "workspace_id") ON TABLE "public"."identity_membership_roles" TO "eshu_api_auth_write";
GRANT SELECT ("assignment_source", "effective_at", "expires_at", "policy_revision_hash", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at", "user_id", "workspace_id", "xmax") ON TABLE "public"."identity_membership_roles" TO "eshu_api_auth_write";
GRANT UPDATE ("assignment_source", "effective_at", "expires_at", "policy_revision_hash", "status", "tombstoned_at", "updated_at") ON TABLE "public"."identity_membership_roles" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "factor_id", "factor_kind", "last_used_at", "public_key_hash", "revoked_at", "secret_credential_handle", "status", "user_id", "verified_at") ON TABLE "public"."identity_mfa_factors" TO "eshu_api_auth_write";
GRANT SELECT ("created_at", "factor_id", "factor_kind", "revoked_at", "secret_credential_handle", "status", "user_id") ON TABLE "public"."identity_mfa_factors" TO "eshu_api_auth_write";
GRANT UPDATE ("last_used_at", "revoked_at", "status", "verified_at") ON TABLE "public"."identity_mfa_factors" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "factor_id", "recovery_code_hash", "revoked_at", "status", "used_at", "user_id") ON TABLE "public"."identity_mfa_recovery_codes" TO "eshu_api_auth_write";
GRANT SELECT ("recovery_code_hash", "revoked_at", "status", "used_at", "user_id") ON TABLE "public"."identity_mfa_recovery_codes" TO "eshu_api_auth_write";
GRANT UPDATE ("revoked_at", "status", "used_at") ON TABLE "public"."identity_mfa_recovery_codes" TO "eshu_api_auth_write";
GRANT INSERT ("consumed_at", "created_at", "expires_at", "issued_at", "nonce_hash", "provider_config_id", "redirect_uri_hash", "return_to_path", "state_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."identity_oidc_login_states" TO "eshu_api_auth_write";
GRANT SELECT ("consumed_at", "expires_at", "issued_at", "nonce_hash", "provider_config_id", "redirect_uri_hash", "return_to_path", "state_hash", "tenant_id", "updated_at", "workspace_id") ON TABLE "public"."identity_oidc_login_states" TO "eshu_api_auth_write";
GRANT UPDATE ("consumed_at", "updated_at") ON TABLE "public"."identity_oidc_login_states" TO "eshu_api_auth_write";
GRANT INSERT ("activated_at", "configuration", "configuration_hash", "created_at", "credential_handle", "metadata_handle", "metadata_hash", "provider_config_id", "revision_id", "sealed_secret", "status", "superseded_at") ON TABLE "public"."identity_provider_config_revisions" TO "eshu_api_auth_write";
GRANT SELECT ("activated_at", "configuration", "created_at", "provider_config_id", "revision_id", "sealed_secret", "status", "superseded_at") ON TABLE "public"."identity_provider_config_revisions" TO "eshu_api_auth_write";
GRANT UPDATE ("activated_at", "status", "superseded_at") ON TABLE "public"."identity_provider_config_revisions" TO "eshu_api_auth_write";
GRANT INSERT ("active_revision_id", "brand_preset", "client_id_hash", "created_at", "credential_handle", "display_label", "duplicate_of_provider_config_id", "entity_id_hash", "issuer_hash", "metadata_url_hash", "provider_config_id", "provider_key_hash", "provider_kind", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."identity_provider_configs" TO "eshu_api_auth_write";
GRANT SELECT ("active_revision_id", "brand_preset", "client_id_hash", "created_at", "display_label", "issuer_hash", "provider_config_id", "provider_key_hash", "provider_kind", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."identity_provider_configs" TO "eshu_api_auth_write";
GRANT UPDATE ("active_revision_id", "brand_preset", "client_id_hash", "display_label", "issuer_hash", "provider_key_hash", "provider_kind", "status", "tenant_id", "updated_at") ON TABLE "public"."identity_provider_configs" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "effective_at", "expires_at", "external_group_hash", "mapping_source", "policy_revision_hash", "provider_config_id", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at", "workspace_id") ON TABLE "public"."identity_provider_group_role_mappings" TO "eshu_api_auth_write";
GRANT SELECT ("effective_at", "expires_at", "external_group_hash", "mapping_source", "policy_revision_hash", "provider_config_id", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at", "workspace_id", "xmax") ON TABLE "public"."identity_provider_group_role_mappings" TO "eshu_api_auth_write";
GRANT UPDATE ("effective_at", "expires_at", "mapping_source", "policy_revision_hash", "status", "tombstoned_at", "updated_at") ON TABLE "public"."identity_provider_group_role_mappings" TO "eshu_api_auth_write";
GRANT INSERT ("action", "created_at", "data_class", "effective_at", "expires_at", "feature", "grant_id", "policy_revision_hash", "repository_id_hash", "role_id", "scope_class", "scope_id_hash", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."identity_role_grants" TO "eshu_api_auth_write";
GRANT SELECT ("action", "data_class", "effective_at", "expires_at", "feature", "grant_id", "role_id", "scope_class", "status", "tenant_id", "tombstoned_at") ON TABLE "public"."identity_role_grants" TO "eshu_api_auth_write";
GRANT SELECT ("effective_at", "expires_at", "repo_id", "role_id", "scope_id", "status", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."identity_role_repository_targets" TO "eshu_api_auth_write";
GRANT SELECT ("effective_at", "expires_at", "role_id", "scope_id", "status", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."identity_role_scope_targets" TO "eshu_api_auth_write";
GRANT INSERT ("built_in", "created_at", "policy_revision_hash", "role_id", "role_key_hash", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."identity_roles" TO "eshu_api_auth_write";
GRANT SELECT ("built_in", "policy_revision_hash", "role_id", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."identity_roles" TO "eshu_api_auth_write";
GRANT UPDATE ("built_in", "policy_revision_hash", "status", "tombstoned_at", "updated_at") ON TABLE "public"."identity_roles" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "expires_at", "issued_at", "provider_config_id", "relay_state_hash", "request_id_hash", "return_to_path", "status", "updated_at") ON TABLE "public"."identity_saml_authn_requests" TO "eshu_api_auth_write";
GRANT SELECT ("consumed_at", "expires_at", "provider_config_id", "relay_state_hash", "request_id_hash", "return_to_path", "status") ON TABLE "public"."identity_saml_authn_requests" TO "eshu_api_auth_write";
GRANT UPDATE ("consumed_at", "status", "updated_at") ON TABLE "public"."identity_saml_authn_requests" TO "eshu_api_auth_write";
GRANT INSERT ("expires_at", "observed_at", "provider_config_id", "replay_hash", "status") ON TABLE "public"."identity_saml_replay_keys" TO "eshu_api_auth_write";
GRANT SELECT ("provider_config_id", "replay_hash") ON TABLE "public"."identity_saml_replay_keys" TO "eshu_api_auth_write";
GRANT SELECT ("effective_at", "expires_at", "policy_revision_hash", "role_id", "service_principal_id", "status", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."identity_service_principal_roles" TO "eshu_api_auth_write";
GRANT SELECT ("disabled_at", "owner_user_id", "service_principal_id", "status", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."identity_service_principals" TO "eshu_api_auth_write";
GRANT INSERT ("absolute_timeout_seconds", "allow_local_user_creation", "idle_timeout_seconds", "policy_revision_hash", "require_mfa_for_all_users", "require_sso", "sso_admin_verified_at", "sso_admin_verified_provider_config_id", "tenant_id", "updated_at") ON TABLE "public"."identity_sign_in_policies" TO "eshu_api_auth_write";
GRANT SELECT ("absolute_timeout_seconds", "allow_local_user_creation", "idle_timeout_seconds", "policy_revision_hash", "require_mfa_for_all_users", "require_sso", "sso_admin_verified_at", "sso_admin_verified_provider_config_id", "tenant_id", "updated_at") ON TABLE "public"."identity_sign_in_policies" TO "eshu_api_auth_write";
GRANT UPDATE ("absolute_timeout_seconds", "allow_local_user_creation", "idle_timeout_seconds", "policy_revision_hash", "require_mfa_for_all_users", "require_sso", "sso_admin_verified_at", "sso_admin_verified_provider_config_id", "updated_at") ON TABLE "public"."identity_sign_in_policies" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "disabled_at", "effective_at", "expires_at", "membership_source", "policy_revision_hash", "status", "tenant_id", "tombstoned_at", "updated_at", "user_id", "workspace_id") ON TABLE "public"."identity_tenant_memberships" TO "eshu_api_auth_write";
GRANT SELECT ("disabled_at", "effective_at", "expires_at", "membership_source", "policy_revision_hash", "status", "tenant_id", "tombstoned_at", "updated_at", "user_id", "workspace_id") ON TABLE "public"."identity_tenant_memberships" TO "eshu_api_auth_write";
GRANT UPDATE ("disabled_at", "effective_at", "membership_source", "policy_revision_hash", "status", "tombstoned_at", "updated_at") ON TABLE "public"."identity_tenant_memberships" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "display_handle_hash", "display_label", "expires_at", "issued_at", "last_used_at", "policy_revision_hash", "revoked_at", "service_principal_id", "status", "tenant_id", "token_class", "token_hash", "token_id", "updated_at", "user_id", "workspace_id") ON TABLE "public"."identity_token_metadata" TO "eshu_api_auth_write";
GRANT SELECT ("display_handle_hash", "display_label", "expires_at", "issued_at", "policy_revision_hash", "revoked_at", "service_principal_id", "status", "tenant_id", "token_class", "token_hash", "token_id", "user_id", "workspace_id") ON TABLE "public"."identity_token_metadata" TO "eshu_api_auth_write";
GRANT UPDATE ("last_used_at", "revoked_at", "status", "updated_at") ON TABLE "public"."identity_token_metadata" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "disabled_at", "profile_handle_hash", "status", "subject_id_hash", "tombstoned_at", "updated_at", "user_id") ON TABLE "public"."identity_users" TO "eshu_api_auth_write";
GRANT SELECT ("disabled_at", "status", "subject_id_hash", "tombstoned_at", "user_id") ON TABLE "public"."identity_users" TO "eshu_api_auth_write";
GRANT UPDATE ("disabled_at", "profile_handle_hash", "status", "subject_id_hash", "updated_at") ON TABLE "public"."identity_users" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "display_handle_hash", "policy_revision_hash", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."tenants" TO "eshu_api_auth_write";
GRANT SELECT ("display_handle_hash", "policy_revision_hash", "status", "tenant_id", "tombstoned_at", "updated_at") ON TABLE "public"."tenants" TO "eshu_api_auth_write";
GRANT UPDATE ("display_handle_hash", "policy_revision_hash", "status", "tombstoned_at", "updated_at") ON TABLE "public"."tenants" TO "eshu_api_auth_write";
GRANT INSERT ("created_at", "display_handle_hash", "policy_revision_hash", "status", "tenant_id", "tombstoned_at", "updated_at", "workspace_id") ON TABLE "public"."workspaces" TO "eshu_api_auth_write";
GRANT SELECT ("display_handle_hash", "policy_revision_hash", "status", "tenant_id", "tombstoned_at", "updated_at", "workspace_id") ON TABLE "public"."workspaces" TO "eshu_api_auth_write";
GRANT UPDATE ("display_handle_hash", "policy_revision_hash", "status", "tombstoned_at", "updated_at") ON TABLE "public"."workspaces" TO "eshu_api_auth_write";
```

## `eshu_api_admin_write`

Rendered by `RenderRoleSQL(AdminWrite, "eshu_api_admin_write", true)`,
with the same audit-append folding as the auth writer.

```sql
GRANT USAGE ON SCHEMA "public" TO "eshu_api_admin_write";
GRANT USAGE ON SEQUENCE "public"."container_image_identity_activation_epoch_seq" TO "eshu_api_admin_write";
GRANT INSERT ("created_at", "idempotency_key", "request_fingerprint", "status") ON TABLE "public"."admin_replay_requests" TO "eshu_api_admin_write";
GRANT SELECT ("created_at", "idempotency_key", "replayed_count", "request_fingerprint", "status", "work_item_ids") ON TABLE "public"."admin_replay_requests" TO "eshu_api_admin_write";
GRANT UPDATE ("completed_at", "created_at", "reason_code", "replayed_count", "status", "work_item_ids") ON TABLE "public"."admin_replay_requests" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."code_fingerprint_band" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."code_fingerprint_band" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."code_function_fingerprint" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."code_function_fingerprint" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."collector_generation_dead_letters" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."collector_generation_dead_letters" TO "eshu_api_admin_write";
GRANT SELECT ("claims_enabled", "collector_kind", "deactivated_at", "enabled", "extension_hosted", "instance_id", "projection_current", "scan_interval_ns") ON TABLE "public"."collector_instances" TO "eshu_api_admin_write";
GRANT INSERT ("acknowledged_at", "actor_class", "actor_id_hash", "collector_instance_id", "collector_kind", "correlation_id", "failure_at", "failure_class", "reason", "scope_id", "work_item_id") ON TABLE "public"."collector_terminal_failure_acknowledgements" TO "eshu_api_admin_write";
GRANT SELECT ("acknowledged_at", "actor_class", "actor_id_hash", "collector_instance_id", "collector_kind", "correlation_id", "failure_at", "failure_class", "reason", "scope_id", "work_item_id") ON TABLE "public"."collector_terminal_failure_acknowledgements" TO "eshu_api_admin_write";
GRANT UPDATE ("acknowledged_at", "actor_class", "actor_id_hash", "correlation_id", "failure_at", "failure_class", "reason", "work_item_id") ON TABLE "public"."collector_terminal_failure_acknowledgements" TO "eshu_api_admin_write";
GRANT INSERT ("bumped_at", "bumped_xid", "repo_id", "version") ON TABLE "public"."config_artifact_content_versions" TO "eshu_api_admin_write";
GRANT SELECT ("bumped_at", "bumped_xid", "repo_id", "version") ON TABLE "public"."config_artifact_content_versions" TO "eshu_api_admin_write";
GRANT UPDATE ("bumped_at", "bumped_xid", "version") ON TABLE "public"."config_artifact_content_versions" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."config_artifact_fence_pending" TO "eshu_api_admin_write";
GRANT INSERT ("bumped_xid", "repo_id") ON TABLE "public"."config_artifact_fence_pending" TO "eshu_api_admin_write";
GRANT SELECT ("bumped_xid", "repo_id") ON TABLE "public"."config_artifact_fence_pending" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."config_artifact_paths" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."config_artifact_paths" TO "eshu_api_admin_write";
GRANT INSERT ("activation_epoch", "active_generation_id", "scope_id") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_admin_write";
GRANT SELECT ("activation_epoch", "active_generation_id", "scope_id") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_admin_write";
GRANT UPDATE ("activation_epoch", "active_generation_id", "active_set_id", "fencing_token", "published_claim_epoch", "source_fact_key", "updated_at") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."content_entities" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."content_entities" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."content_file_ref_delta_bases" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."content_file_ref_delta_bases" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."content_file_ref_deltas" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."content_file_ref_deltas" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."content_file_references" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."content_file_references" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."content_files" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."content_files" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."crossplane_satisfied_by_redrive_state" TO "eshu_api_admin_write";
GRANT SELECT ("xrd_scope_id") ON TABLE "public"."crossplane_satisfied_by_redrive_state" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."crossplane_satisfied_by_redrive_target_ledger" TO "eshu_api_admin_write";
GRANT SELECT ("target_scope_id") ON TABLE "public"."crossplane_satisfied_by_redrive_target_ledger" TO "eshu_api_admin_write";
GRANT SELECT ("checksum_sha256", "path", "variant") ON TABLE "public"."eshu_schema_migrations" TO "eshu_api_admin_write";
GRANT INSERT ("backfill_request_id", "created_at", "generation_id", "operator_note", "scope_id") ON TABLE "public"."fact_backfill_requests" TO "eshu_api_admin_write";
GRANT INSERT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_admin_write";
GRANT SELECT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_admin_write";
GRANT UPDATE ("collector_kind", "fact_kind", "fencing_token", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_admin_write";
GRANT INSERT ("created_at", "failure_class", "generation_id", "operator_note", "prior_admission_wait_attempts", "replay_attempt_baseline", "replay_event_id", "scope_id", "work_item_id") ON TABLE "public"."fact_replay_events" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."fact_work_items" TO "eshu_api_admin_write";
GRANT INSERT ("admission_wait_attempts", "attempt_count", "claim_until", "created_at", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "last_attempt_at", "lease_owner", "next_attempt_at", "payload", "scope_id", "source_paced_waits", "stage", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_admin_write";
GRANT SELECT ("admission_wait_attempts", "attempt_count", "claim_until", "container_image_identity_v2_required", "container_image_identity_v3_required", "created_at", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "last_requeue_reason", "lease_owner", "reopened_at", "replay_attempt_baseline", "scope_id", "stage", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_admin_write";
GRANT UPDATE ("admission_wait_attempts", "attempt_count", "claim_until", "container_image_identity_v2_authorized_status", "container_image_identity_v3_authorized_status", "cross_scope_replay_required", "failure_class", "failure_details", "failure_message", "last_requeue_reason", "lease_owner", "next_attempt_at", "reopened_at", "replay_attempt_baseline", "source_paced_waits", "status", "updated_at", "visible_at") ON TABLE "public"."fact_work_items" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."function_graph_ids" TO "eshu_api_admin_write";
GRANT SELECT ("repo") ON TABLE "public"."function_graph_ids" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."function_sources" TO "eshu_api_admin_write";
GRANT SELECT ("repo") ON TABLE "public"."function_sources" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."function_summaries" TO "eshu_api_admin_write";
GRANT SELECT ("repo") ON TABLE "public"."function_summaries" TO "eshu_api_admin_write";
GRANT INSERT ("actor_class", "actor_id_hash", "correlation_id", "decision", "event_id", "event_type", "occurred_at", "persisted_at", "policy_revision_hash", "reason_code", "scope_class", "scope_id_hash", "service_principal_id", "tenant_id", "workspace_id") ON TABLE "public"."governance_audit_events" TO "eshu_api_admin_write";
GRANT SELECT ("event_id") ON TABLE "public"."governance_audit_events" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."graph_projection_phase_state" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "keyspace", "scope_id") ON TABLE "public"."graph_projection_phase_state" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."identity_role_repository_targets" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."identity_role_scope_targets" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."infra_resource_entities" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."infra_resource_entities" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_admin_write";
GRANT INSERT ("marked_at", "repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_admin_write";
GRANT SELECT ("marked_at", "repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_admin_write";
GRANT UPDATE ("marked_at") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."ingestion_scopes" TO "eshu_api_admin_write";
GRANT INSERT ("active_generation_id", "collector_kind", "ingested_at", "observed_at", "parent_scope_id", "partition_key", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_admin_write";
GRANT SELECT ("active_generation_id", "collector_kind", "parent_scope_id", "partition_key", "payload", "scope_id", "scope_kind", "source_key", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_admin_write";
GRANT UPDATE ("active_generation_id", "ingested_at", "observed_at", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."package_manifest_consumption_key_dirty_scopes" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."package_manifest_consumption_key_dirty_scopes" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."package_manifest_consumption_keys" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "scope_id") ON TABLE "public"."package_manifest_consumption_keys" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."package_registry_identity_keys" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "scope_id") ON TABLE "public"."package_registry_identity_keys" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."projection_decision_evidence" TO "eshu_api_admin_write";
GRANT SELECT ("decision_id") ON TABLE "public"."projection_decision_evidence" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."projection_decisions" TO "eshu_api_admin_write";
GRANT SELECT ("decision_id", "repository_id") ON TABLE "public"."projection_decisions" TO "eshu_api_admin_write";
GRANT INSERT ("fence", "scope_id") ON TABLE "public"."projector_scope_claim_fences" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."projector_scope_claim_fences" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."reducer_readiness_waits" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."reducer_readiness_waits" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."reducer_waiting_items" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."reducer_waiting_items" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."relationship_candidates" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id") ON TABLE "public"."relationship_candidates" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."relationship_evidence_facts" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id") ON TABLE "public"."relationship_evidence_facts" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."relationship_generations" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "scope", "status") ON TABLE "public"."relationship_generations" TO "eshu_api_admin_write";
GRANT UPDATE ("status") ON TABLE "public"."relationship_generations" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."relationship_reference_candidate_keys" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "scope_id") ON TABLE "public"."relationship_reference_candidate_keys" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."repository_content_coverage_summaries" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."repository_content_coverage_summaries" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."repository_refs" TO "eshu_api_admin_write";
GRANT SELECT ("repo_id") ON TABLE "public"."repository_refs" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."repository_reindex_requests" TO "eshu_api_admin_write";
GRANT INSERT ("requested_at", "scope_id") ON TABLE "public"."repository_reindex_requests" TO "eshu_api_admin_write";
GRANT SELECT ("requested_at", "scope_id") ON TABLE "public"."repository_reindex_requests" TO "eshu_api_admin_write";
GRANT UPDATE ("requested_at") ON TABLE "public"."repository_reindex_requests" TO "eshu_api_admin_write";
GRANT INSERT ("actor_class", "actor_id_hash", "generation_ids_hash", "idempotency_key_hash", "phase", "reason_code", "reason_hash", "repo_id", "requested_at", "retirement_id", "scope_id", "scope_id_hash", "state", "updated_at") ON TABLE "public"."repository_retirements" TO "eshu_api_admin_write";
GRANT SELECT ("idempotency_key_hash", "phase", "readmitted_at", "repo_id", "retirement_id", "rows_deleted", "scope_id", "state") ON TABLE "public"."repository_retirements" TO "eshu_api_admin_write";
GRANT UPDATE ("phase", "retired_at", "rows_deleted", "state", "updated_at") ON TABLE "public"."repository_retirements" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."repository_selection_observations" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."repository_selection_observations" TO "eshu_api_admin_write";
GRANT INSERT ("ingester", "reindex_request_requested_at", "reindex_request_status", "updated_at") ON TABLE "public"."runtime_ingester_control" TO "eshu_api_admin_write";
GRANT SELECT ("ingester", "reindex_request_requested_at") ON TABLE "public"."runtime_ingester_control" TO "eshu_api_admin_write";
GRANT UPDATE ("reindex_request_claimed_at", "reindex_request_completed_at", "reindex_request_error", "reindex_request_requested_at", "reindex_request_status", "updated_at") ON TABLE "public"."runtime_ingester_control" TO "eshu_api_admin_write";
GRANT SELECT ("active", "advisory_scope_id", "collector_instance_id") ON TABLE "public"."scanner_advisory_public_registrations" TO "eshu_api_admin_write";
GRANT SELECT ("scan_scope_id", "work_item_id") ON TABLE "public"."scanner_image_target_attempts" TO "eshu_api_admin_write";
GRANT UPDATE ("finished_at", "status") ON TABLE "public"."scanner_image_target_attempts" TO "eshu_api_admin_write";
GRANT INSERT ("activated_at", "freshness_hint", "generation_id", "ingested_at", "is_delta", "observed_at", "payload", "scope_id", "source_commit_sha", "status", "superseded_at", "trigger_kind") ON TABLE "public"."scope_generations" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "ingested_at", "is_delta", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_admin_write";
GRANT UPDATE ("status", "superseded_at") ON TABLE "public"."scope_generations" TO "eshu_api_admin_write";
GRANT INSERT ("actor_class", "actor_id_hash", "captured_generation_ids", "collector_kind", "generation_ids_hash", "idempotency_key_hash", "next_attempt_at", "phase", "reason_code", "reason_hash", "requested_at", "retirement_id", "scope_id", "scope_id_hash", "state", "updated_at") ON TABLE "public"."scope_retirements" TO "eshu_api_admin_write";
GRANT SELECT ("attempt_count", "captured_generation_ids", "collector_kind", "graph_nodes_deleted", "graph_relationships_deleted", "graph_step_cursor", "idempotency_key_hash", "last_error_class", "phase", "requested_at", "retired_at", "retirement_id", "rows_deleted", "scope_id", "scope_id_hash", "state", "updated_at") ON TABLE "public"."scope_retirements" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."security_alert_reconciliation_keys" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "scope_id") ON TABLE "public"."security_alert_reconciliation_keys" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id") ON TABLE "public"."service_evidence_snapshots" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."service_materialization_generations" TO "eshu_api_admin_write";
GRANT SELECT ("generation_id", "scope_id") ON TABLE "public"."service_materialization_generations" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."shared_projection_acceptance" TO "eshu_api_admin_write";
GRANT SELECT ("acceptance_unit_id", "generation_id", "scope_id", "source_run_id", "updated_at") ON TABLE "public"."shared_projection_acceptance" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."shared_projection_intents" TO "eshu_api_admin_write";
GRANT SELECT ("acceptance_unit_id", "completed_at", "created_at", "generation_id", "intent_id", "projection_domain", "repository_id", "scope_id", "source_run_id") ON TABLE "public"."shared_projection_intents" TO "eshu_api_admin_write";
GRANT UPDATE ("completed_at", "reopened_at") ON TABLE "public"."shared_projection_intents" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."shared_projection_unroutable_intents" TO "eshu_api_admin_write";
GRANT SELECT ("repository_id", "scope_id") ON TABLE "public"."shared_projection_unroutable_intents" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."supply_chain_impact_asset_dirty_triggers" TO "eshu_api_admin_write";
GRANT SELECT ("asset_scope_id") ON TABLE "public"."supply_chain_impact_asset_dirty_triggers" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."supply_chain_impact_scope_pass_state" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."supply_chain_impact_scope_pass_state" TO "eshu_api_admin_write";
GRANT DELETE ON TABLE "public"."supply_chain_impact_write_admission" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."supply_chain_impact_write_admission" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."tenant_repository_grants" TO "eshu_api_admin_write";
GRANT SELECT ("scope_id") ON TABLE "public"."tenant_scope_grants" TO "eshu_api_admin_write";
GRANT SELECT ("baseline_run_id", "consecutive_high", "open", "page", "re_enable_eligible", "re_enable_samples", "revision", "sampled_at", "soft_quiet_streak") ON TABLE "public"."vulnerability_nvd_baseline_trip_latches" TO "eshu_api_admin_write";
GRANT UPDATE ("consecutive_high", "open", "page", "re_enable_eligible", "re_enable_samples", "revision", "sampled_at", "soft_quiet_streak", "updated_at") ON TABLE "public"."vulnerability_nvd_baseline_trip_latches" TO "eshu_api_admin_write";
GRANT SELECT ("attempt_count", "collector_instance_id", "collector_kind", "current_claim_id", "last_failure_class", "last_failure_operation", "scope_id", "status", "updated_at", "work_item_id") ON TABLE "public"."workflow_work_items" TO "eshu_api_admin_write";
GRANT UPDATE ("current_claim_id", "current_owner_id", "last_failure_class", "last_failure_message", "last_failure_operation", "last_failure_terminal", "lease_expires_at", "status", "updated_at") ON TABLE "public"."workflow_work_items" TO "eshu_api_admin_write";
```

## `eshu_api_audit_write` (optional)

Rendered by `RenderRoleSQL(AuditWrite, "eshu_api_audit_write", false)`.
Provision this role only when the deployment sets
`ESHU_API_AUDIT_WRITE_DSN`.

```sql
GRANT USAGE ON SCHEMA "public" TO "eshu_api_audit_write";
GRANT SELECT ("checksum_sha256", "path", "variant") ON TABLE "public"."eshu_schema_migrations" TO "eshu_api_audit_write";
GRANT INSERT ("actor_class", "actor_id_hash", "correlation_id", "decision", "event_id", "event_type", "occurred_at", "persisted_at", "policy_revision_hash", "reason_code", "scope_class", "scope_id_hash", "service_principal_id", "tenant_id", "workspace_id") ON TABLE "public"."governance_audit_events" TO "eshu_api_audit_write";
GRANT SELECT ("event_id") ON TABLE "public"."governance_audit_events" TO "eshu_api_audit_write";
```

See [Configuration](configuration.md) for what each DSN wires at boot
and [ADR-0004](../decisions/0004-consolidate-postgres-pools.md) for why
the 56 per-lane pools became these roles.
