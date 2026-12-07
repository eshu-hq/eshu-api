// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidenceread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege 7-table grant manifest of the shared
// evidence reader role (epic eshu-hq/eshu-api#69), censused from every
// Postgres statement executed behind:
//
//   - GET /api/v0/evidence/admission-decisions (#221) and
//     GET /api/v0/investigations/deployable-unit/packet (#240):
//     admission_decisions (24 cols) and admission_decision_evidence (6 cols).
//   - GET /api/v0/evidence/relationships/{resolved_id} (#223):
//     resolved_relationships (12 cols), relationship_generations (4 cols),
//     and ingestion_scopes (4 cols).
//   - POST /api/v0/evidence/citations (#409):
//     content_files (8 cols) and content_entities (10 cols).
//
// Probe semantics are at-least only on sufficiency, not on
// destructive or uncensused privilege (#709); zero views, zero SQL
// functions, and zero write privileges are included.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "admission_decision_evidence", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"created_at", "decision_id", "detail", "evidence_id", "evidence_kind", "source_handle"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "admission_decisions", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"anchor_id", "anchor_kind", "candidate_id", "candidate_kind", "canonical_write", "confidence_basis", "confidence_bucket", "confidence_score", "decided_at", "decision_id", "domain", "domain_state", "freshness_cause", "freshness_observed_at", "freshness_state", "generation_id", "payload_version", "recommended_action", "redaction_reason", "redaction_state", "scope_id", "source_handles", "state", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"payload", "scope_id", "scope_kind", "source_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "relationship_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "run_id", "scope", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "resolved_relationships", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"confidence", "details", "evidence_count", "generation_id", "rationale", "relationship_type", "resolution_source", "resolved_id", "source_entity_id", "source_repo_id", "target_entity_id", "target_repo_id"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the evidence and
// deployable-unit handlers read. The boot probes the role against
// exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
