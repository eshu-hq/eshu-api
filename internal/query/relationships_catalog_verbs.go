// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import "strings"

// relationshipVerbCatalog is the fixed set of typed-edge verbs the relationships
// surface browses, spanning all six layers (code, deploy, infra, runtime,
// security, ops). Every verb is grounded in a relationship type the canonical
// graph actually writes, and every edge-slice source anchor carries a schema
// index.
var relationshipVerbCatalog = append([]relationshipVerbEntry{
	// code layer
	{verb: "CALLS", layer: "code", sourceLabel: "Function", sourceProperty: "uid", evidence: "Call graph", detail: "Function invokes another function"},
	{verb: "IMPORTS", layer: "code", sourceLabel: "File", sourceProperty: "path", targetIdentityExpr: importsTargetIdentityExpr, evidence: "Module imports", detail: "File imports a module or symbol"},
	{verb: "INHERITS", layer: "code", sourceLabel: "Class", sourceProperty: "uid", evidence: "Type hierarchy", detail: "Class inherits from a base type"},
	{verb: "REFERENCES", layer: "code", sourceLabel: "Function", sourceProperty: "uid", evidence: "Symbol references", detail: "Symbol references another symbol"},
	{verb: "OVERRIDES", layer: "code", sourceLabel: "Function", sourceProperty: "uid", evidence: "Type hierarchy", detail: "Method overrides a base method"},
	{verb: "QUERIES_TABLE", layer: "code", sourceLabel: "Function", sourceProperty: "uid", evidence: "Data access", detail: "Function queries a database table"},
	// deploy layer
	{verb: "DEPLOYS_FROM", layer: "deploy", sourceLabel: "Repository", sourceProperty: "id", evidence: "Deployment evidence", detail: "Repository deploys from a source", carriesSourceTool: true, sourceToolSourceLabel: "Repository"},
	{verb: "INSTANCE_OF", layer: "deploy", sourceLabel: "WorkloadInstance", sourceProperty: "id", evidence: "Workload model", detail: "Instance realizes a workload definition"},
	{verb: "RECONCILES_FROM", layer: "deploy", sourceLabel: "FluxKustomization", sourceProperty: "uid", evidence: "Flux GitOps", detail: "Flux Kustomization or HelmRelease reconciles from its source"},
	// infra layer
	{verb: "PROVISIONS_DEPENDENCY_FOR", layer: "infra", sourceLabel: "Repository", sourceProperty: "id", evidence: "Terraform", detail: "Repository provisions infrastructure for a target", carriesSourceTool: true, sourceToolSourceLabel: "Repository"},
	{verb: "USES_MODULE", layer: "infra", sourceLabel: "Repository", sourceProperty: "id", evidence: "Terraform modules", detail: "Repository consumes a module repository", carriesSourceTool: true, sourceToolSourceLabel: "Repository"},
	{verb: "DISCOVERS_CONFIG_IN", layer: "infra", sourceLabel: "Repository", sourceProperty: "id", evidence: "Config discovery", detail: "Repository discovers configuration in a target", carriesSourceTool: true, sourceToolSourceLabel: "Repository"},
	{verb: "MANAGES", layer: "infra", sourceLabel: "AtlantisProject", sourceProperty: "uid", targetIdentityProperty: "path", evidence: "Atlantis governance", detail: "Atlantis project manages a Terraform directory"},
	{verb: "ATLANTIS_DEPENDS_ON", layer: "infra", sourceLabel: "AtlantisProject", sourceProperty: "uid", evidence: "Atlantis governance", detail: "Atlantis project applies after another project"},
	{verb: "USES_WORKFLOW", layer: "infra", sourceLabel: "AtlantisProject", sourceProperty: "uid", evidence: "Atlantis governance", detail: "Atlantis project uses a custom workflow"},
	// SATISFIED_BY links a K8sResource (Crossplane Claim / XR) to the
	// CrossplaneXRD that satisfies it (canonical/crossplane/edges.go). Both
	// endpoints carry repo_id and are bound for scoped callers.
	{verb: "SATISFIED_BY", layer: "infra", sourceLabel: "K8sResource", sourceProperty: "uid", evidence: "Crossplane", detail: "Crossplane claim or composite resource is satisfied by an XRD"},
	// READS_REMOTE_STATE links a TerraformStateResource remote-state data
	// source to the TerraformBackend whose outputs it reads
	// (cloud/tfstate/cross_stack_edge_writer.go). Source scope binds via
	// MATCHES_STATE; target TerraformBackend carries repo_id.
	{verb: "READS_REMOTE_STATE", layer: "infra", sourceLabel: "TerraformStateResource", sourceProperty: "uid", evidence: "Terraform state", detail: "Terraform remote-state data source reads outputs from a Terraform backend"},
	// TRACKS_STATE links a TerraformBackend to each TerraformStateResource in
	// its state file. Source carries repo_id; target scope binds via
	// MATCHES_STATE, mirroring READS_REMOTE_STATE.
	{verb: "TRACKS_STATE", layer: "infra", sourceLabel: "TerraformBackend", sourceProperty: "uid", evidence: "Terraform state", detail: "Terraform backend tracks a state resource"},
	// APPLIED_AS and READS_CLOUD_RESOURCE link a TerraformStateResource to a
	// live CloudResource. edgeScopeAttributable enforces both source
	// (MATCHES_STATE / r.scope_id) and CloudResource target grants via
	// cloudRelationshipEdgeScopeGuard.
	{verb: "APPLIED_AS", layer: "infra", sourceLabel: "TerraformStateResource", sourceProperty: "uid", evidence: "Terraform state", detail: "Terraform state resource is applied as a live cloud resource", edgeScopeAttributable: true},
	{verb: "READS_CLOUD_RESOURCE", layer: "infra", sourceLabel: "TerraformStateResource", sourceProperty: "uid", evidence: "Terraform state", detail: "Terraform state data source reads a live cloud resource", edgeScopeAttributable: true},
	// runtime layer
	{verb: "RUNS_ON", layer: "runtime", sourceLabel: "WorkloadInstance", sourceProperty: "id", evidence: "Runtime placement", detail: "Workload instance runs on a platform", carriesSourceTool: true, sourceToolSourceLabel: "WorkloadInstance"},
	{verb: "AWS_lambda_function_uses_image", layer: "runtime", sourceLabel: "CloudResource", sourceProperty: "uid", evidence: "Lambda container image", detail: "AWS Lambda function uses a container image", edgeScopeAttributable: true},
	// DEPENDS_ON spans both Workload->Workload and Repository->Repository edges
	// (#12709); both anchors carry unique id indexes and both endpoints are
	// target-attributable under scoped grants.
	{
		verb:                  "DEPENDS_ON",
		layer:                 "runtime",
		sourceLabel:           "Workload",
		sourceProperty:        "id",
		extraSourceAnchors:    []relationshipSourceAnchor{{label: "Repository", property: "id"}},
		evidence:              "Runtime dependency",
		detail:                "Workload or repository depends on another workload or repository",
		carriesSourceTool:     true,
		sourceToolSourceLabel: "Repository",
	},
	// security layer
	{verb: "INVOKES_CLOUD_ACTION", layer: "security", sourceLabel: "Function", sourceProperty: "uid", evidence: "IAM call analysis", detail: "Function invokes a cloud action"},
	// ops layer
	{verb: "READS_CONFIG_FROM", layer: "ops", sourceLabel: "Repository", sourceProperty: "id", evidence: "Config access", detail: "Repository reads configuration from a target", carriesSourceTool: true, sourceToolSourceLabel: "Repository"},
	{verb: "TAINT_FLOWS_TO", layer: "ops", sourceLabel: "Function", sourceProperty: "uid", evidence: "Taint analysis", detail: "Tainted data flows to a sink"},
}, cloudRelationshipVerbCatalog...)

// relationshipVerbByName indexes the catalog by upper-cased verb for O(1)
// lookup while preserving mixed-case entry.verb for Cypher and API echoes.
var relationshipVerbByName = func() map[string]relationshipVerbEntry {
	index := make(map[string]relationshipVerbEntry, len(relationshipVerbCatalog))
	for _, entry := range relationshipVerbCatalog {
		index[strings.ToUpper(entry.verb)] = entry
	}
	return index
}()
