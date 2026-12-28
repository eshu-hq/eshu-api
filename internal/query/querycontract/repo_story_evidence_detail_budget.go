// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

// RepoStoryHandlesByteBudget caps the serialized JSON size of a
// repository-story payload shaped under evidence_detail=handles so the
// response stays within the 64 KiB MCP payload target (#13451).
const RepoStoryHandlesByteBudget = 65536

// enforceRepoStoryHandlesByteBudget trims a handles-projected repository story
// in place when its serialized size exceeds budget, preserving counts and
// recording explicit omissions and budget_trimmed_sections metadata.
func enforceRepoStoryHandlesByteBudget(data map[string]any, omissions *[]TruthOmission, budget int) {
	if budget <= 0 || storyJSONSize(data) <= budget {
		return
	}
	const metadataReserve = 2048
	target := max(budget-metadataReserve, budget/2)
	trimmed := map[string]map[string]any{}
	seenOmission := make(map[string]bool, len(*omissions))
	for _, o := range *omissions {
		seenOmission[o.Section] = true
	}
	addOmission := func(section, detail string, total int) {
		if seenOmission[section] {
			return
		}
		seenOmission[section] = true
		*omissions = append(*omissions, TruthOmission{
			Section: section,
			Detail:  detail,
			Total:   total,
		})
	}

	// Pass 1: deduplicate copies already present in top-level / deployment_overview.
	dedupeRepoStoryCopiesForBudget(data, trimmed, addOmission)

	// Pass 2: trim bulky string inventories while preserving counts.
	for _, capStrings := range []int{25, 10, 5, 0} {
		if storyJSONSize(data) <= target {
			break
		}
		trimRepoStoryStringList(data, "deployment_overview", "workloads", capStrings, trimmed, addOmission)
		trimRepoStoryStringList(data, "deployment_overview", "platforms", capStrings, trimmed, addOmission)
		trimRepoStoryStringList(data, "deployment_overview", "topology_story", capStrings, trimmed, addOmission)
		trimRepoStoryStringList(data, "documentation_overview", "documentation_files", capStrings, trimmed, addOmission)
		trimRepoStoryStringList(data, "documentation_overview", "docs_routes", capStrings, trimmed, addOmission)
		trimRepoStoryWorkflowPaths(data, capStrings, trimmed, addOmission)
	}

	// Pass 3: progressively trim projected handle row lists.
	for _, capRows := range []int{20, 10, 5, 2, 1, 0} {
		if storyJSONSize(data) <= target {
			break
		}
		trimStoryNestedListForBudget(data, "relationship_overview", "relationships", capRows, trimmed)
		trimRepoStoryInfraDeploymentEvidence(data, capRows, trimmed)
		trimStoryNestedListForBudget(data, "deployment_overview", "deployment_artifacts", capRows, trimmed)
		trimStoryNestedListForBudget(data, "deployment_overview", "delivery_paths", capRows, trimmed)
		trimStoryNestedListForBudget(data, "deployment_overview", "delivery_workflows", capRows, trimmed)
		trimStoryNestedListForBudget(data, "framework_summary", "frameworks", capRows, trimmed)
		trimRepoStoryDeepList(data, "documentation_overview", "target_documentation", "findings", capRows, trimmed)
		trimRepoStoryDeepList(data, "documentation_overview", "target_documentation", "related_facts", capRows, trimmed)
		trimRepoStoryDeepList(data, "support_overview", "target_support", "evidence", capRows, trimmed)
		trimRepoStoryDeepList(data, "support_overview", "target_support", "ambiguous_evidence", capRows, trimmed)
	}

	if storyJSONSize(data) > target {
		clipStoryProseForBudget(data, "story", 1024, trimmed)
		addOmission("story", contextEvidenceOmitted, 1)
	}
	if storyJSONSize(data) > target {
		trimOversizedFallbackKeys(data, target, trimmed, map[string]bool{
			"repository": true, "subject": true, "evidence_detail": true,
			"evidence_detail_drilldown": true, "coverage_summary": true,
			"limitations": true, "truncated": true, "drilldowns": true,
		})
	}

	finalizeStoryBudgetMetadata(data, budget, trimmed, true)
	if storyJSONSize(data) > budget {
		clipStoryProseForBudget(data, "story", 256, trimmed)
		trimOversizedFallbackKeys(data, budget-metadataReserve, trimmed, map[string]bool{
			"repository": true, "subject": true, "evidence_detail": true,
			"evidence_detail_drilldown": true, "truncated": true,
			"budget_truncated": true, "budget_bytes": true, "budget_trimmed_sections": true,
		})
		finalizeStoryBudgetMetadata(data, budget, trimmed, true)
	}
}

func dedupeRepoStoryCopiesForBudget(data map[string]any, trimmed map[string]map[string]any, addOmission func(string, string, int)) {
	infra := MapValue(data, "infrastructure_overview")
	if len(infra) == 0 {
		return
	}
	shapedInfra := CopyMap(infra)
	changed := false
	if len(MapSliceValue(MapValue(data, "relationship_overview"), "relationships")) > 0 {
		if infraRel := MapValue(shapedInfra, "relationship_overview"); len(infraRel) > 0 {
			if rows := MapSliceValue(infraRel, "relationships"); len(rows) > 0 {
				shapedRel := CopyMap(infraRel)
				delete(shapedRel, "relationships")
				shapedRel["relationships_shipped_at"] = "relationship_overview.relationships"
				shapedInfra["relationship_overview"] = shapedRel
				recordBudgetTrim(trimmed, "infrastructure_overview.relationship_overview.relationships", len(rows), 0)
				addOmission("infrastructure_overview.relationship_overview.relationships", contextEvidenceOmitted, len(rows))
				changed = true
			}
		}
	}
	if len(MapSliceValue(MapValue(data, "deployment_overview"), "deployment_artifacts")) > 0 {
		if rows := MapSliceValue(shapedInfra, "deployment_artifacts"); len(rows) > 0 {
			delete(shapedInfra, "deployment_artifacts")
			shapedInfra["deployment_artifacts_shipped_at"] = "deployment_overview.deployment_artifacts"
			recordBudgetTrim(trimmed, "infrastructure_overview.deployment_artifacts", len(rows), 0)
			addOmission("infrastructure_overview.deployment_artifacts", contextEvidenceOmitted, len(rows))
			changed = true
		}
	}
	if changed {
		data["infrastructure_overview"] = shapedInfra
	}
}

func trimRepoStoryStringList(data map[string]any, parentKey, listKey string, capItems int, trimmed map[string]map[string]any, addOmission func(string, string, int)) {
	holder := MapValue(data, parentKey)
	if len(holder) == 0 {
		return
	}
	items := StringSliceVal(holder, listKey)
	if len(items) <= capItems {
		return
	}
	shaped := CopyMap(holder)
	shaped[listKey] = items[:capItems]
	data[parentKey] = shaped
	section := parentKey + "." + listKey
	recordBudgetTrim(trimmed, section, len(items), capItems)
	addOmission(section, ContextEvidenceDetailHandles, len(items))
}

func trimRepoStoryWorkflowPaths(data map[string]any, capItems int, trimmed map[string]map[string]any, addOmission func(string, string, int)) {
	cicd := MapValue(data, "ci_cd_evidence")
	wf := MapValue(cicd, "static_workflow_artifacts")
	if len(wf) == 0 {
		return
	}
	paths := StringSliceVal(wf, "paths")
	if len(paths) <= capItems {
		return
	}
	shapedWF := CopyMap(wf)
	shapedWF["paths"] = paths[:capItems]
	setRepoStoryNested(data, "ci_cd_evidence", "static_workflow_artifacts", shapedWF)
	section := "ci_cd_evidence.static_workflow_artifacts.paths"
	recordBudgetTrim(trimmed, section, len(paths), capItems)
	addOmission(section, ContextEvidenceDetailHandles, len(paths))
}

func trimRepoStoryInfraDeploymentEvidence(data map[string]any, capRows int, trimmed map[string]map[string]any) {
	infra := MapValue(data, "infrastructure_overview")
	ev := MapValue(infra, "deployment_evidence")
	artifacts := MapSliceValue(ev, "artifacts")
	if len(artifacts) <= capRows {
		return
	}
	shapedEV := CopyMap(ev)
	shapedEV["artifacts"] = artifacts[:capRows]
	setRepoStoryNested(data, "infrastructure_overview", "deployment_evidence", shapedEV)
	recordBudgetTrim(trimmed, "infrastructure_overview.deployment_evidence.artifacts", len(artifacts), capRows)
}

func trimRepoStoryDeepList(data map[string]any, outer, inner, listKey string, capRows int, trimmed map[string]map[string]any) {
	target := MapValue(MapValue(data, outer), inner)
	if len(target) == 0 {
		return
	}
	rows := MapSliceValue(target, listKey)
	if len(rows) <= capRows {
		return
	}
	shaped := CopyMap(target)
	shaped[listKey] = rows[:capRows]
	setRepoStoryNested(data, outer, inner, shaped)
	recordBudgetTrim(trimmed, outer+"."+inner+"."+listKey, len(rows), capRows)
}
