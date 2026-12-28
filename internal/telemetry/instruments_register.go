// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"fmt"

	"go.opentelemetry.io/otel/metric"
)

type int64CounterSpec struct {
	target *metric.Int64Counter
	name   string
	desc   string
	unit   string
}

type int64GaugeSpec struct {
	target *metric.Int64Gauge
	name   string
	desc   string
	unit   string
}

type int64UpDownSpec struct {
	target *metric.Int64UpDownCounter
	name   string
	desc   string
	unit   string
}

type float64HistSpec struct {
	target  *metric.Float64Histogram
	name    string
	desc    string
	unit    string
	buckets []float64
}

type int64HistSpec struct {
	target  *metric.Int64Histogram
	name    string
	desc    string
	unit    string
	buckets []float64
}

var (
	bucketsScopedSearch              = []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
	bucketsContentSearch             = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	bucketsContentOverrun            = []float64{0, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	bucketsEcosystemGraph            = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
	bucketsGoFenceWait               = []float64{0.0005, 0.001, 0.005, 0.025, 0.1, 0.25, 0.5, 1, 1.5, 2, 2.5, 5}
	bucketsClaimDuration             = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
	bucketsIdentityReload            = []float64{0.005, 0.025, 0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120}
	bucketsLiveActivity              = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5}
	bucketsNeo4jQuery                = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	bucketsPostgresQuery             = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}
	bucketsDeltaUnionFacts           = []float64{10, 100, 1000, 10000, 50000, 100000, 250000}
	bucketsRelationshipBreakdownWait = []float64{0, 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
	bucketsRuntimeDecl               = []float64{0.002, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 1.5, 2.5, 5, 10}
	bucketsImpactPayloadBytes        = []float64{1e4, 1e5, 1e6, 4e6, 16e6, 64e6, 256e6, 1e9}
	bucketsImpactRead                = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 1.5, 2.5, 5, 10}
	bucketsManifestDepRead           = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
	bucketsManifestDepPages          = []float64{1, 2, 3, 5, 10, 20, 50, 100, 200, 500, 1000}
	bucketsSharedProjection          = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
	bucketsStatusSummaryReadAge      = []float64{0.5, 1, 2, 5, 10, 15, 20, 25, 33, 45, 60}
)

func counterSpecs(inst *Instruments) []int64CounterSpec {
	return []int64CounterSpec{
		{&inst.AdminReplayLedgerOutcomes, "eshu_dp_admin_replay_ledger_outcomes_total", "Admin replay-ledger claim outcomes by operation and outcome", "{claim}"},
		{&inst.AdvisoryCatalogReadRoute, "eshu_dp_advisory_catalog_read_route_total", "Advisory catalog query reads by route", ""},
		{&inst.AuthBootstrapCredentialGeneratedTotal, "eshu_dp_auth_bootstrap_credential_generated_total", "Bootstrap admin credential generation outcomes", ""},
		{&inst.AuthBootstrapSeedTotal, "eshu_dp_auth_bootstrap_seed_total", "Startup bootstrap identity seeding outcomes", ""},
		{&inst.AuthIdentityStoreUnavailable, "eshu_dp_auth_identity_store_unavailable_total", "Auth requests rejected because the identity store was unavailable", ""},
		{&inst.AuthRequireSSOLoginGateTotal, "eshu_dp_auth_require_sso_login_gate_total", "Local login attempts evaluated against require-SSO sign-in policy", ""},
		{&inst.AuthSecretOpenTotal, "eshu_dp_auth_secret_open_total", "Identity provider sealed-secret open outcomes", ""},
		{&inst.AuthSecretSealTotal, "eshu_dp_auth_secret_seal_total", "Auth secret seal outcomes", ""},
		{&inst.AuthSetupWizardTotal, "eshu_dp_auth_setup_wizard_total", "First-run setup wizard outcomes", ""},
		{&inst.AuthSignInPolicyGuardrailTotal, "eshu_dp_auth_sign_in_policy_guardrail_total", "Sign-in policy guardrail decisions", ""},
		{&inst.CICDRunCorrelations, "eshu_dp_ci_cd_run_correlations_total", "CI/CD run correlation reads and outcomes", ""},
		{&inst.CanonicalWrites, "eshu_dp_canonical_writes_total", "Canonical graph write outcomes", ""},
		{&inst.ChangedSinceLedgerReads, "eshu_dp_changed_since_ledger_reads_total", "Changed-since read attempts with the ledger-read switch on, by outcome", ""},
		{&inst.CollectorTerminalFailureAcknowledgements, "eshu_dp_collector_terminal_failure_acknowledgements_total", "Collector terminal-failure acknowledgement outcomes", "{acknowledgement}"},
		{&inst.ConfigArtifactCandidates, "eshu_dp_config_artifact_candidates_total", "Config artifact candidate selection outcomes", ""},
		{&inst.ConfigArtifactReads, "eshu_dp_config_artifact_reads_total", "Config artifact read outcomes by source and reason", ""},
		{&inst.ConfigArtifactShadowCompare, "eshu_dp_config_artifact_shadow_compare_total", "Config artifact shadow-compare outcomes", ""},
		{&inst.ConfigStateDriftRepoReopenOutcomes, "eshu_dp_config_state_drift_repo_reopen_outcomes_total", "Config state drift repository reopen outcomes", ""},
		{&inst.ConfigStateDriftRuntimeTriggerFailures, "eshu_dp_config_state_drift_runtime_trigger_failures_total", "Config state drift runtime trigger failures", ""},
		{&inst.ContentSearchNoProgress, "eshu_dp_content_search_no_progress_total", "Content search passes terminating with no progress", ""},
		{&inst.ContentSearchScoped, "eshu_dp_content_search_scoped_total", "Scoped content search outcomes", ""},
		{&inst.ContentSearchStepCancel, "eshu_dp_content_search_step_cancel_total", "Content search step cancellations", ""},
		{&inst.ContentSearchTailCancel, "eshu_dp_content_search_tail_cancel_total", "Content search tail cancellations", ""},
		{&inst.ContentSearchUnscoped, "eshu_dp_content_search_unscoped_total", "Unscoped content search outcomes", ""},
		{&inst.CorrelationDriftIntentsEnqueued, "eshu_dp_correlation_drift_intents_enqueued_total", "Correlation drift intents enqueued", ""},
		{&inst.CrossplaneRedrivePagesProcessed, "eshu_dp_crossplane_redrive_pages_processed_total", "Total keyset-paginated pages processed by Crossplane re-drive sweeps", ""},
		{&inst.CrossplaneRedriveSweeps, "eshu_dp_crossplane_redrive_sweeps_total", "Total cross-scope Crossplane SATISFIED_BY re-drive sweeps attempted by outcome", ""},
		{&inst.CrossplaneRedriveTargetsEnqueued, "eshu_dp_crossplane_redrive_targets_enqueued_total", "Total distinct target Claim scopes enqueued by Crossplane re-drive sweeps", ""},
		{&inst.DependencyListErrors, "eshu_dp_dependency_list_errors_total", "Dependency list query errors", ""},
		{&inst.DeploymentConfigQueryErrors, "eshu_dp_deployment_config_query_errors_total", "Deployment config query errors", ""},
		{&inst.DerivedScopeCommitsRefused, "eshu_dp_repository_retirement_derived_commits_refused_total", "Derived scope commits refused during repository retirement", "{commit}"},
		{&inst.DerivedScopesPurged, "eshu_dp_repository_retirement_derived_scopes_purged_total", "Derived scopes purged during repository retirement", "{scope}"},
		{&inst.DocumentationClaimCandidates, "eshu_dp_documentation_claim_candidates_extracted_total", "Total documentation claim candidates extracted by outcome", ""},
		{&inst.DocumentationClaimsSuppressed, "eshu_dp_documentation_claim_candidates_suppressed_total", "Total documentation claim candidates suppressed before exact finding emission", ""},
		{&inst.DocumentationDriftFindings, "eshu_dp_documentation_drift_findings_total", "Total documentation drift findings generated by outcome", ""},
		{&inst.DocumentationEntityMentions, "eshu_dp_documentation_entity_mentions_extracted_total", "Total documentation entity mentions extracted by resolution outcome", ""},
		{&inst.EcosystemDependencyGraphErrors, "eshu_dp_ecosystem_dependency_graph_errors_total", "Failed ecosystem dependency graph reads by closed scope", "{read}"},
		{&inst.EntityContextResolution, "eshu_dp_entity_context_resolution_total", "Entity context resolution outcomes", ""},
		{&inst.GoFenceAdvisoryLockTimeouts, "eshu_dp_go_fence_advisory_lock_timeouts_total", "Go-modules fence advisory lock timeouts", ""},
		{&inst.HardcodedSecretReads, "eshu_dp_hardcoded_secret_reads_total", "Hardcoded secret query reads", ""},
		{&inst.IdentityCacheFlightWaiterTotal, "eshu_dp_identity_cache_flight_waiter_total", "Identity cache singleflight waiter count", ""},
		{&inst.IdentityCacheHitTotal, "eshu_dp_identity_cache_hit_total", "Identity cache hits", ""},
		{&inst.IdentityCacheLoadRetryTotal, "eshu_dp_identity_cache_load_retry_total", "Identity cache load retries", ""},
		{&inst.IdentityCacheMissTotal, "eshu_dp_identity_cache_miss_total", "Identity cache misses", ""},
		{&inst.IdentityCachePassthroughTotal, "eshu_dp_identity_cache_passthrough_total", "Identity cache passthrough reads", ""},
		{&inst.IdentityCacheReloadTotal, "eshu_dp_identity_cache_reload_total", "Identity cache reloads", ""},
		{&inst.InfraInventoryReads, "eshu_dp_infra_inventory_reads_total", "Infrastructure inventory query reads", ""},
		{&inst.InfraSearchPath, "eshu_dp_infra_search_path_total", "Infrastructure search execution paths", ""},
		{&inst.InvariantViolations, "eshu_dp_runtime_invariant_violations_total", "Runtime invariant violations by assertion name", ""},
		{&inst.KubernetesCorrelations, "eshu_dp_kubernetes_correlations_total", "Kubernetes correlation query outcomes", ""},
		{&inst.LanguageQueryMetadataRows, "eshu_dp_language_query_metadata_rows_total", "Language query metadata rows scanned by path", ""},
		{&inst.LiveActivityQueryErrors, "eshu_dp_status_operations_live_activity_query_errors_total", "Status operations live activity query errors", ""},
		{&inst.ManifestDependencyListErrors, "eshu_dp_manifest_dependency_list_errors_total", "Manifest dependency list query errors", ""},
		{&inst.NVDBaselineControlTransitions, "eshu_dp_nvd_baseline_control_transitions_total", "Applied NVD baseline operator pause/resume control transitions", ""},
		{&inst.NVDBaselineTripTransitions, "eshu_dp_nvd_baseline_trip_transitions_total", "NVD baseline trip-line transitions", ""},
		{&inst.OIDCBearerValidationTotal, "eshu_dp_oidc_bearer_validation_total", "OIDC bearer token validation outcomes", ""},
		{&inst.OIDCLoginThrottled, "eshu_dp_oidc_login_throttled_total", "Throttled OIDC login attempts", ""},
		{&inst.OperatorRepositoryRetirements, "eshu_dp_repository_retirements_total", "Operator repository retirement operations", "{retirement}"},
		{&inst.OperatorRepositoryRetirementsPurged, "eshu_dp_repository_retirements_purged_total", "Operator repository retirements purged", "{retirement}"},
		{&inst.PackageManifestDependencyReadDeltaUnion, "eshu_dp_package_manifest_dependency_read_delta_union_total", "Delta-base union decisions of manifest dependency reads by read and outcome", ""},
		{&inst.ProjectorDeltaUnion, "eshu_dp_projector_delta_union_total", "Projector delta-union outcomes", ""},
		{&inst.QueryChangedSincePoisonedLinksErrors, "eshu_dp_query_changed_since_poisoned_links_errors_total", "Changed-since poisoned-links query errors", ""},
		{&inst.QueryImpactScopedPathsWithheld, "eshu_dp_query_impact_scoped_paths_withheld_total", "Impact paths withheld for scoped tokens", ""},
		{&inst.QueryInputInvalidFactsErrors, "eshu_dp_query_input_invalid_facts_errors_total", "Input-invalid facts query errors", ""},
		{&inst.QueryK8sSelectCandidateScanTruncated, "eshu_dp_query_k8s_select_candidate_scan_truncated_total", "Kubernetes select candidate scans truncated at bound", ""},
		{&inst.QueryOCIRegistryTruthTruncated, "eshu_dp_query_oci_registry_truth_truncated_total", "OCI registry truth queries truncated at bound", ""},
		{&inst.QueryReadCacheEvictions, "eshu_dp_query_read_cache_evictions_total", "Query read-cache entry evictions by family and reason", "{entry}"},
		{&inst.QueryReadCacheRequests, "eshu_dp_query_read_cache_requests_total", "Query read-cache request outcomes by family and outcome", "{request}"},
		{&inst.QueryScopeGrantInlineCapped, "eshu_dp_query_scope_grant_inline_capped_total", "Query scope grants capped inline", ""},
		{&inst.QueryScopedGrantDenied, "eshu_dp_query_scoped_grant_denied_total", "Query scoped-grant denials", ""},
		{&inst.QuerySecurityAlertEmptyAnswers, "eshu_dp_query_security_alert_empty_answers_total", "Security alert queries returning empty answers by coverage state", ""},
		{&inst.RecoveryDeltaActiveScopes, "eshu_dp_recovery_delta_active_scopes_total", "Recovery delta-active scopes inspected", ""},
		{&inst.RecoveryScopesSkipped, "eshu_dp_recovery_scopes_skipped_total", "Recovery scopes skipped", ""},
		{&inst.ReducerRequeueTotal, "eshu_dp_reducer_requeue_total", "Reducer work items requeued by closed reason", ""},
		{&inst.RepositoryFreshnessQueryErrors, "eshu_dp_repository_freshness_query_errors_total", "Failed repository freshness bounded composite Postgres reads", ""},
		{&inst.RuntimeDeclarationQueryExcluded, "eshu_dp_runtime_declaration_query_excluded_total", "Runtime declarations excluded from query responses", "{declaration}"},
		{&inst.ServiceCatalogCorrelations, "eshu_dp_service_catalog_correlations_total", "Service catalog correlation query outcomes", ""},
		{&inst.ServiceCatalogRuntimeRetrigger, "eshu_dp_service_catalog_runtime_retrigger_total", "Service catalog runtime retrigger outcomes", ""},
		{&inst.ServiceStorySectionWithheld, "eshu_dp_service_story_section_withheld_total", "Service story sections withheld for scoped callers", ""},
		{&inst.StatusSummaryReads, "eshu_dp_status_summary_read_total", "Status snapshot reads of the active-work summary by model_key, source, and reason", ""},
		{&inst.StatusSummaryScrapes, "eshu_dp_status_summary_scrape_total", "Runtime /metrics scrapes of the active-work summary by model_key, source, and reason", ""},
		{&inst.SupersededGenerationFence, "eshu_dp_superseded_generation_fence_total", "Superseded generation fence refusals", ""},
		{&inst.SupplyChainImpactActiveEvidenceBranchRows, "eshu_dp_supply_chain_impact_active_evidence_branch_rows_total", "Supply-chain impact active-evidence branch rows loaded", ""},
		{&inst.SupplyChainImpactActiveEvidenceGuardRows, "eshu_dp_supply_chain_impact_active_evidence_foreign_key_guard_rows_total", "Supply-chain impact active-evidence foreign-key guard rows", ""},
		{&inst.SupplyChainImpactFanOut, "eshu_dp_supply_chain_impact_fanout_total", "Supply-chain impact fan-out operations", ""},
		{&inst.SupplyChainImpactReadRoute, "eshu_dp_supply_chain_impact_read_route_total", "Supply-chain impact query reads by route", ""},
		{&inst.SupplyChainImpactSupportsReads, "eshu_dp_supply_chain_impact_supports_reads_total", "Supply-chain impact supports table reads by reader and outcome", ""},
		{&inst.TerraformStateTagCorrelations, "eshu_dp_tfstate_tag_correlations_total", "Phase 2 normalized tag-correlation decisions and bounded lookup truncations by outcome", ""},
		{&inst.WorkflowClaimQuotaExceeded, "eshu_dp_workflow_claim_quota_exceeded_total", "Workflow claim quota exceeded events", ""},
		{&inst.WorkflowClaimQuotaUnreadableFallback, "eshu_dp_workflow_claim_quota_unreadable_fallback_total", "Workflow claim quota unreadable fallback events", ""},
		{&inst.WorkflowUnclaimedRetired, "eshu_dp_workflow_unclaimed_retired_total", "Workflow unclaimed work items retired", ""},
	}
}

func gaugeSpecs(inst *Instruments) []int64GaugeSpec {
	return []int64GaugeSpec{
		{&inst.AdminReplayLedgerStrandedInProgress, "eshu_dp_admin_replay_ledger_stranded_in_progress", "Expired in-progress admin replay-ledger rows observed on claim", "{row}"},
		{&inst.InfraSearchKeyIndexOnline, "eshu_dp_infra_search_key_index_online", "Whether the infrastructure search-key fulltext index is online", ""},
		{&inst.InfraSearchKeyReady, "eshu_dp_infra_search_key_ready", "Whether infrastructure search-key fulltext readiness is satisfied", ""},
		{&inst.InfraSearchKeyUnkeyedNodes, "eshu_dp_infra_search_key_unkeyed_nodes", "Searchable infrastructure nodes missing search_key", ""},
		{&inst.NVDBaselinePaused, "eshu_dp_nvd_baseline_paused", "Whether the NVD baseline operator pause control is active (1 paused, 0 running)", ""},
		{&inst.QueryReadCacheBytes, "eshu_dp_query_read_cache_bytes", "Current cached payload bytes stored in the query read cache", "By"},
		{&inst.QueryReadCacheEntries, "eshu_dp_query_read_cache_entries", "Current live entries stored in the query read cache", "{entry}"},
	}
}

func upDownSpecs(inst *Instruments) []int64UpDownSpec {
	return []int64UpDownSpec{
		{&inst.RelationshipBreakdownInFlight, "eshu_dp_relationship_breakdown_in_flight", "In-flight relationship breakdown reads", "{read}"},
		{&inst.RelationshipBreakdownQueued, "eshu_dp_relationship_breakdown_queued", "Queued relationship breakdown reads waiting for a permit", "{read}"},
	}
}

func float64HistSpecs(inst *Instruments) []float64HistSpec {
	return []float64HistSpec{
		{&inst.ContentSearchScopedDuration, "eshu_dp_content_search_scoped_duration_seconds", "Scoped content search duration", "s", bucketsScopedSearch},
		{&inst.ContentSearchUnscopedDuration, "eshu_dp_content_search_unscoped_duration_seconds", "Unscoped content search duration", "s", bucketsContentSearch},
		{&inst.ContentSearchUnscopedOverrun, "eshu_dp_content_search_unscoped_overrun_seconds", "Unscoped content search deadline overrun", "s", bucketsContentOverrun},
		{&inst.DependencyListDuration, "eshu_dp_dependency_list_duration_seconds", "Dependency list query duration", "s", bucketsContentSearch},
		{&inst.DeploymentConfigQueryDuration, "eshu_dp_deployment_config_query_duration_seconds", "Deployment config query duration", "s", bucketsContentSearch},
		{&inst.DocumentationDriftGenerationDuration, "eshu_dp_documentation_drift_generation_duration_seconds", "Duration of documentation drift finding generation", "s", bucketsSharedProjection},
		{&inst.EcosystemDependencyGraphDuration, "eshu_dp_ecosystem_dependency_graph_duration_seconds", "Bounded ecosystem dependency graph read duration", "s", bucketsEcosystemGraph},
		{&inst.GoFenceAdvisoryLockWait, "eshu_dp_go_fence_advisory_lock_wait_seconds", "Wall time waited for the exclusive go-evidence advisory lock", "s", bucketsGoFenceWait},
		{&inst.IdentityCacheProbeDuration, "eshu_dp_identity_cache_probe_duration_seconds", "Identity cache freshness probe duration", "s", bucketsClaimDuration},
		{&inst.IdentityCacheReloadDuration, "eshu_dp_identity_cache_reload_duration_seconds", "Identity cache reload duration", "s", bucketsIdentityReload},
		{&inst.LiveActivityQueryDuration, "eshu_dp_status_operations_live_activity_query_duration_seconds", "Status operations live activity query duration", "s", bucketsLiveActivity},
		{&inst.ManifestDependencyListDuration, "eshu_dp_manifest_dependency_list_duration_seconds", "Manifest dependency list query duration", "s", bucketsContentSearch},
		{&inst.Neo4jQueryDuration, "eshu_dp_neo4j_query_duration_seconds", "Neo4j query execution duration", "s", bucketsNeo4jQuery},
		{&inst.PackageManifestDependencyReadDuration, "eshu_dp_package_manifest_dependency_read_seconds", "Wall time of one completed manifest dependency read across all keyset pages", "s", bucketsManifestDepRead},
		{&inst.PostgresQueryDuration, "eshu_dp_postgres_query_duration_seconds", "PostgreSQL query execution duration", "s", bucketsPostgresQuery},
		{&inst.QueryChangedSincePoisonedLinksDuration, "eshu_dp_query_changed_since_poisoned_links_duration_seconds", "Changed-since poisoned-links query duration", "s", bucketsContentOverrun},
		{&inst.QueryImpactOwnershipCheckDuration, "eshu_dp_query_impact_ownership_check_duration_seconds", "Impact ownership check query duration", "s", bucketsContentSearch},
		{&inst.QueryInputInvalidFactsDuration, "eshu_dp_query_input_invalid_facts_duration_seconds", "Input-invalid facts query duration", "s", bucketsContentOverrun},
		{&inst.QueryResourceToCodeTraversalDuration, "eshu_dp_query_resource_to_code_traversal_duration_seconds", "Resource-to-code traversal query duration", "s", bucketsContentSearch},
		{&inst.RelationshipBreakdownPermitWaitDuration, "eshu_dp_relationship_breakdown_permit_wait_seconds", "Relationship breakdown permit wait duration", "s", bucketsRelationshipBreakdownWait},
		{&inst.RepositoryFreshnessQueryDuration, "eshu_dp_repository_freshness_query_duration_seconds", "Repository freshness bounded composite Postgres read duration", "s", bucketsLiveActivity},
		{&inst.RuntimeDeclarationQueryDuration, "eshu_dp_runtime_declaration_query_duration_seconds", "Runtime declaration query duration", "s", bucketsRuntimeDecl},
		{&inst.StatusSnapshotReadDuration, "eshu_dp_status_snapshot_read_duration_seconds", "Status snapshot read duration", "s", bucketsNeo4jQuery},
		{&inst.StatusSummaryReadAge, "eshu_dp_status_summary_read_age_seconds", "Age of the stored status summary row at the moment a status read served it", "s", bucketsStatusSummaryReadAge},
		{&inst.SupplyChainImpactActiveEvidenceBranchDuration, "eshu_dp_supply_chain_impact_active_evidence_branch_seconds", "Supply-chain impact active-evidence branch duration", "s", bucketsClaimDuration},
		{&inst.SupplyChainImpactReadDuration, "eshu_dp_supply_chain_impact_read_duration_seconds", "Supply-chain impact query read duration", "s", bucketsImpactRead},
		{&inst.TerraformBackendCanonicalReadDuration, "eshu_dp_terraform_backend_canonical_read_duration_seconds", "Terraform backend ownership read duration by reader and outcome", "s", bucketsPostgresQuery},
		{&inst.TerraformCatalogQueryDuration, "eshu_dp_terraform_catalog_query_duration_seconds", "Terraform catalog query duration", "s", bucketsNeo4jQuery},
	}
}

func int64HistSpecs(inst *Instruments) []int64HistSpec {
	return []int64HistSpec{
		{&inst.PackageManifestDependencyReadPages, "eshu_dp_package_manifest_dependency_read_pages", "Keyset pages one completed manifest dependency read issued", "", bucketsManifestDepPages},
		{&inst.ProjectorDeltaUnionFacts, "eshu_dp_projector_delta_union_facts", "Facts evaluated in one projector delta-union check", "", bucketsDeltaUnionFacts},
		{&inst.SupplyChainImpactActiveEvidencePayloadBytes, "eshu_dp_supply_chain_impact_active_evidence_payload_bytes", "Payload bytes read in supply-chain impact active-evidence query", "By", bucketsImpactPayloadBytes},
	}
}

func registerInt64Counters(meter metric.Meter, specs []int64CounterSpec) error {
	for _, s := range specs {
		opts := []metric.Int64CounterOption{metric.WithDescription(s.desc)}
		if s.unit != "" {
			opts = append(opts, metric.WithUnit(s.unit))
		}
		c, err := meter.Int64Counter(s.name, opts...)
		if err != nil {
			return fmt.Errorf("telemetry: register %s: %w", s.name, err)
		}
		*s.target = c
	}
	return nil
}

func registerInt64Gauges(meter metric.Meter, specs []int64GaugeSpec) error {
	for _, s := range specs {
		opts := []metric.Int64GaugeOption{metric.WithDescription(s.desc)}
		if s.unit != "" {
			opts = append(opts, metric.WithUnit(s.unit))
		}
		g, err := meter.Int64Gauge(s.name, opts...)
		if err != nil {
			return fmt.Errorf("telemetry: register %s: %w", s.name, err)
		}
		*s.target = g
	}
	return nil
}

func registerInt64UpDowns(meter metric.Meter, specs []int64UpDownSpec) error {
	for _, s := range specs {
		opts := []metric.Int64UpDownCounterOption{metric.WithDescription(s.desc)}
		if s.unit != "" {
			opts = append(opts, metric.WithUnit(s.unit))
		}
		u, err := meter.Int64UpDownCounter(s.name, opts...)
		if err != nil {
			return fmt.Errorf("telemetry: register %s: %w", s.name, err)
		}
		*s.target = u
	}
	return nil
}

func registerFloat64Histograms(meter metric.Meter, specs []float64HistSpec) error {
	for _, s := range specs {
		opts := []metric.Float64HistogramOption{
			metric.WithDescription(s.desc),
			metric.WithExplicitBucketBoundaries(s.buckets...),
		}
		if s.unit != "" {
			opts = append(opts, metric.WithUnit(s.unit))
		}
		h, err := meter.Float64Histogram(s.name, opts...)
		if err != nil {
			return fmt.Errorf("telemetry: register %s: %w", s.name, err)
		}
		*s.target = h
	}
	return nil
}

func registerInt64Histograms(meter metric.Meter, specs []int64HistSpec) error {
	for _, s := range specs {
		opts := []metric.Int64HistogramOption{
			metric.WithDescription(s.desc),
			metric.WithExplicitBucketBoundaries(s.buckets...),
		}
		if s.unit != "" {
			opts = append(opts, metric.WithUnit(s.unit))
		}
		h, err := meter.Int64Histogram(s.name, opts...)
		if err != nil {
			return fmt.Errorf("telemetry: register %s: %w", s.name, err)
		}
		*s.target = h
	}
	return nil
}
