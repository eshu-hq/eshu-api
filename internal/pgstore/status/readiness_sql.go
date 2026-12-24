// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"fmt"
	"strings"
)

const (
	readinessAcceptancePayloadEntityKey = "payload_entity_key"
	readinessAcceptanceScopePrefix      = "scope_prefix"

	readinessGateClassCloudResourceUID          = "cloud_resource_uid"
	readinessGateClassKubernetesWorkloadUID     = "kubernetes_workload_uid"
	readinessGateClassSecurityGroupReachability = "security_group_reachability"
	readinessGateClassEC2ScopePrefix            = "ec2_scope_prefix"

	awsResourceAcceptanceUnitPrefix     = "aws_resource_materialization:"
	ec2InstanceNodeAcceptanceUnitPrefix = "ec2_instance_node_materialization:"
)

func reducerClaimReadinessRequirementsCTE() string {
	return "reducer_claim_readiness_requirements(domain, keyspace, phase, acceptance_unit_source, acceptance_unit_prefix) AS (\n" +
		reducerClaimReadinessRequirementsSQL() +
		"\n)"
}

func reducerClaimReadinessDomainsCTE() string {
	return "reducer_claim_readiness_domains(domain, gate_class, acceptance_unit_source) AS (\n" +
		reducerClaimReadinessDomainsSQL() +
		"\n)"
}

// reducerClaimReadinessCTEs renders the CTEs the claim-time readiness gate
// reads: only reducer_claim_readiness_domains (#12918). The gate probes the
// materialized domain_readiness_gates table per gated domain, so the older
// reducer_claim_readiness_requirements values list is dead weight in every
// claim, funnel, and sweep statement. That list stays available through
// reducerClaimReadinessRequirementsCTE for the status blockage surface,
// which still enumerates per-keyspace requirements; the source-backpressure
// takeability probe only needs the gated domain set, so it reads
// reducer_claim_readiness_domains like the claim gate (#12919).
func reducerClaimReadinessCTEs() string {
	return reducerClaimReadinessDomainsCTE()
}

type reducerClaimReadinessRequirement struct {
	keyspace             string
	phase                string
	acceptanceUnitPrefix string
}

type reducerClaimReadinessSpec struct {
	domain               string
	gateClass            string
	acceptanceUnitSource string
	requirements         []reducerClaimReadinessRequirement
}

func cloudResourceReadinessSpec(domain string) reducerClaimReadinessSpec {
	return reducerClaimReadinessSpec{
		domain:               domain,
		gateClass:            readinessGateClassCloudResourceUID,
		acceptanceUnitSource: readinessAcceptancePayloadEntityKey,
		requirements: []reducerClaimReadinessRequirement{
			{keyspace: "cloud_resource_uid", phase: "canonical_nodes_committed"},
		},
	}
}

func kubernetesWorkloadReadinessSpec(domain string) reducerClaimReadinessSpec {
	return reducerClaimReadinessSpec{
		domain:               domain,
		gateClass:            readinessGateClassKubernetesWorkloadUID,
		acceptanceUnitSource: readinessAcceptancePayloadEntityKey,
		requirements: []reducerClaimReadinessRequirement{
			{keyspace: "kubernetes_workload_uid", phase: "canonical_nodes_committed"},
		},
	}
}

func ec2ScopePrefixReadinessSpec(domain string) reducerClaimReadinessSpec {
	return reducerClaimReadinessSpec{
		domain:               domain,
		gateClass:            readinessGateClassEC2ScopePrefix,
		acceptanceUnitSource: readinessAcceptanceScopePrefix,
		requirements: []reducerClaimReadinessRequirement{
			{
				keyspace:             "cloud_resource_uid",
				phase:                "canonical_nodes_committed",
				acceptanceUnitPrefix: ec2InstanceNodeAcceptanceUnitPrefix,
			},
			{
				keyspace:             "cloud_resource_uid",
				phase:                "canonical_nodes_committed",
				acceptanceUnitPrefix: awsResourceAcceptanceUnitPrefix,
			},
		},
	}
}

// reducerClaimReadinessSpecs is the single typed source of truth backing both
// reducerClaimReadinessDomainsSQL (claim-time domain_readiness_gates probe) and
// reducerClaimReadinessRequirementsSQL (status_blockage per-keyspace report)
// (#12919).
var reducerClaimReadinessSpecs = []reducerClaimReadinessSpec{
	cloudResourceReadinessSpec("aws_relationship_materialization"),
	cloudResourceReadinessSpec("aws_cloud_image_materialization"),
	cloudResourceReadinessSpec("cloud_resource_ownership_correlation"),
	cloudResourceReadinessSpec("terraform_state_cloud_materialization"),
	cloudResourceReadinessSpec("azure_relationship_materialization"),
	cloudResourceReadinessSpec("gcp_relationship_materialization"),
	cloudResourceReadinessSpec("workload_cloud_relationship_materialization"),
	cloudResourceReadinessSpec("observability_coverage_materialization"),
	cloudResourceReadinessSpec("iam_can_assume_materialization"),
	cloudResourceReadinessSpec("iam_escalation_materialization"),
	cloudResourceReadinessSpec("iam_can_perform_materialization"),
	cloudResourceReadinessSpec("s3_logs_to_materialization"),
	cloudResourceReadinessSpec("s3_external_principal_grant_materialization"),
	cloudResourceReadinessSpec("rds_posture_materialization"),
	cloudResourceReadinessSpec("iam_instance_profile_role_materialization"),
	cloudResourceReadinessSpec("ec2_internet_exposure_materialization"),
	cloudResourceReadinessSpec("ec2_instance_identity_materialization"),
	cloudResourceReadinessSpec("s3_internet_exposure_materialization"),
	kubernetesWorkloadReadinessSpec("kubernetes_correlation_materialization"),
	kubernetesWorkloadReadinessSpec("kubernetes_topology_materialization"),
	{
		domain:               "security_group_reachability_materialization",
		gateClass:            readinessGateClassSecurityGroupReachability,
		acceptanceUnitSource: readinessAcceptancePayloadEntityKey,
		requirements: []reducerClaimReadinessRequirement{
			{keyspace: "security_group_rule_uid", phase: "canonical_nodes_committed"},
			{keyspace: "security_group_endpoint_uid", phase: "canonical_nodes_committed"},
			{keyspace: "cloud_resource_uid", phase: "canonical_nodes_committed"},
		},
	},
	ec2ScopePrefixReadinessSpec("ec2_uses_profile_materialization"),
	ec2ScopePrefixReadinessSpec("ec2_block_device_kms_posture_materialization"),
}

func reducerClaimReadinessDomainsSQL() string {
	rows := make([]string, 0, len(reducerClaimReadinessSpecs))
	for _, spec := range reducerClaimReadinessSpecs {
		rows = append(rows, fmt.Sprintf("        ('%s', '%s', '%s')",
			spec.domain, spec.gateClass, spec.acceptanceUnitSource))
	}
	return "    VALUES\n" + strings.Join(rows, ",\n")
}

func reducerClaimReadinessRequirementsSQL() string {
	rows := make([]string, 0, len(reducerClaimReadinessSpecs))
	for _, spec := range reducerClaimReadinessSpecs {
		for _, req := range spec.requirements {
			rows = append(rows, fmt.Sprintf("        ('%s', '%s', '%s', '%s', '%s')",
				spec.domain, req.keyspace, req.phase, spec.acceptanceUnitSource, req.acceptanceUnitPrefix))
		}
	}
	return "    VALUES\n" + strings.Join(rows, ",\n")
}

// reducerClaimReadinessGateSQL renders the claim-time readiness gate for one
// work row against the trigger-maintained domain_readiness_gates table
// (#11941): one covering primary-key lookup on
// (scope_id, generation_id, gate_class, gate_unit_id) INCLUDE (ready)
// AND ready = TRUE per gated domain.
func reducerClaimReadinessGateSQL(workAlias, requirementAlias, phaseAlias string) string {
	return reducerClaimReadinessGateForGenerationSQL(workAlias, workAlias+".generation_id", requirementAlias, phaseAlias)
}

// reducerClaimReadinessGateForGenerationSQL renders the materialized readiness
// gate pinned to an arbitrary generation expression (#7664, #11941). The
// domain_readiness_gates table is maintained atomically by statement-level
// triggers on graph_projection_phase_state (migrations 415-416), collapsing
// multi-keyspace and dual-prefix requirements into a single covering PK probe
// across 4 equivalence classes.
//
// For observability_coverage_materialization, the cloud_resource_uid gate only
// applies to AWS/hybrid or unknown intents (reason <> 'observability source facts observed'
// AND entity_key NOT LIKE 'observability_topology:%') so observability-only
// scopes — both new observability_topology:<scope> rows and legacy pending
// rows with reason = 'observability source facts observed' — are immediately
// claimable without deadlocking on a CloudResource phase that never publishes,
// while empty or unknown entity_keys fail closed to gated (#12876).
// reducerClaimReadinessObservabilityExemptionSQL renders the #12876
// observability-only exemption for one work-row alias: the predicate is true
// when the readiness gate applies to the row at all. The claim gate and the
// status blockage surface share this one rendering so a pending
// observability-only intent is never claimable-but-reported-blocked (#12919).
func reducerClaimReadinessObservabilityExemptionSQL(workAlias string) string {
	return strings.Join([]string{
		"(",
		fmt.Sprintf("                %s.domain <> 'observability_coverage_materialization'", workAlias),
		"                OR (",
		fmt.Sprintf("                    COALESCE(%s.payload->>'reason', '') <> 'observability source facts observed'", workAlias),
		fmt.Sprintf("                    AND COALESCE(NULLIF(%s.payload->>'entity_key', ''), %s.scope_id) NOT LIKE 'observability_topology:%%'", workAlias, workAlias),
		"                )",
		"            )",
	}, "\n")
}

func reducerClaimReadinessGateForGenerationSQL(workAlias, generationExpr, requirementAlias, phaseAlias string) string {
	return `NOT EXISTS (
          SELECT 1
          FROM reducer_claim_readiness_domains AS ` + requirementAlias + `
          WHERE ` + requirementAlias + `.domain = ` + workAlias + `.domain
            AND ` + reducerClaimReadinessObservabilityExemptionSQL(workAlias) + `
            AND NOT EXISTS (
                SELECT 1
                FROM domain_readiness_gates AS ` + phaseAlias + `
                WHERE ` + phaseAlias + `.scope_id = ` + workAlias + `.scope_id
                  AND ` + phaseAlias + `.generation_id = ` + generationExpr + `
                  AND ` + phaseAlias + `.gate_class = ` + requirementAlias + `.gate_class
                  AND ` + phaseAlias + `.gate_unit_id = ` + reducerClaimReadinessGateUnitSQL(workAlias, requirementAlias) + `
                  AND ` + phaseAlias + `.ready = TRUE
            )
      )`
}

func reducerClaimReadinessGateUnitSQL(workAlias, requirementAlias string) string {
	return strings.Join([]string{
		"CASE " + requirementAlias + ".acceptance_unit_source",
		"WHEN '" + readinessAcceptancePayloadEntityKey + "' THEN COALESCE(NULLIF(" + workAlias + ".payload->>'entity_key', ''), " + workAlias + ".scope_id)",
		"WHEN '" + readinessAcceptanceScopePrefix + "' THEN " + workAlias + ".scope_id",
		"ELSE " + workAlias + ".scope_id",
		"END",
	}, "\n                      ")
}

func reducerClaimReadinessAcceptanceUnitSQL(workAlias, requirementAlias string) string {
	return strings.Join([]string{
		"CASE " + requirementAlias + ".acceptance_unit_source",
		"WHEN '" + readinessAcceptancePayloadEntityKey + "' THEN COALESCE(NULLIF(" + workAlias + ".payload->>'entity_key', ''), " + workAlias + ".scope_id)",
		"WHEN '" + readinessAcceptanceScopePrefix + "' THEN " + requirementAlias + ".acceptance_unit_prefix || " + workAlias + ".scope_id",
		"ELSE " + workAlias + ".scope_id",
		"END",
	}, "\n                      ")
}
