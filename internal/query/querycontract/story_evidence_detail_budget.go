// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"encoding/json"
	"fmt"
	"sort"
	"unicode/utf8"
)

// StoryHandlesByteBudget caps the serialized JSON size of a service-story
// payload shaped under evidence_detail=handles so the response stays within
// the 64 KiB MCP payload target (#13451).
const (
	StoryHandlesByteBudget         = 65536
	contextEvidenceBudgetTruncated = "budget_truncated"
)

func newStoryBudgetOmissionRecorder(omissions *[]TruthOmission) func(section, detail string, total int) {
	seen := map[string]bool{}
	if omissions != nil {
		for _, o := range *omissions {
			seen[o.Section] = true
		}
	}
	return func(section, detail string, total int) {
		if omissions == nil || seen[section] {
			return
		}
		seen[section] = true
		*omissions = append(*omissions, TruthOmission{
			Section: section,
			Detail:  detail,
			Total:   total,
		})
	}
}

func storyJSONSize(v any) int {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(raw)
}

func recordBudgetTrim(trimmed map[string]map[string]any, section string, before, shipped int) {
	if shipped >= before {
		return
	}
	if prev, ok := trimmed[section]; ok {
		origBefore := IntVal(prev, "before_budget_trim")
		trimmed[section] = map[string]any{
			"before_budget_trim": origBefore,
			"shipped":            shipped,
			"omitted":            origBefore - shipped,
		}
		return
	}
	trimmed[section] = map[string]any{
		"before_budget_trim": before,
		"shipped":            shipped,
		"omitted":            before - shipped,
	}
}

func finalizeStoryBudgetMetadata(data map[string]any, budget int, trimmed map[string]map[string]any, setTopTruncated bool) {
	if len(trimmed) == 0 {
		return
	}
	if setTopTruncated {
		data["truncated"] = true
	}
	budgetSections := make(map[string]any, len(trimmed))
	for k, v := range trimmed {
		budgetSections[k] = v
	}
	data["budget_truncated"] = true
	data["budget_bytes"] = budget
	data["budget_trimmed_sections"] = budgetSections
	drilldown := CopyMap(MapValue(data, "evidence_detail_drilldown"))
	drilldown["budget_note"] = fmt.Sprintf(
		"handles response exceeded the %d-byte MCP budget and trimmed rows/sections listed in budget_trimmed_sections; pre-cap totals remain in truth.omissions and raw_context_limits",
		budget,
	)
	data["evidence_detail_drilldown"] = drilldown
}

// enforceStoryHandlesByteBudget trims a handles-projected service story in
// place when its serialized size exceeds budget, preserving truth-bearing
// counts, pre-cap omission totals, and identity/truth labels on kept rows.
func enforceStoryHandlesByteBudget(data map[string]any, omissions *[]TruthOmission, budget int) {
	if budget <= 0 || storyJSONSize(data) <= budget {
		return
	}
	// Reserve overhead for budget_truncated + budget_trimmed_sections metadata.
	const metadataReserve = 1536
	target := max(budget-metadataReserve, budget/2)
	trimmed := map[string]map[string]any{}
	addOmission := newStoryBudgetOmissionRecorder(omissions)

	trimStoryEvidenceGraphForBudget(data, trimmed, 10)
	if storyJSONSize(data) > target {
		trimStoryTraceForBudget(data, trimmed, 3)
	}
	if storyJSONSize(data) > target {
		trimStoryInvestigationForBudget(data, trimmed, 10)
		trimStoryNestedListForBudget(data, "api_surface", "endpoints", 10, trimmed)
		trimStoryNestedListForBudget(data, "deployment_evidence", "artifacts", 10, trimmed)
	}

	topListKeys := []string{
		"cloud_resources",
		"uncorrelated_cloud_resources",
		"upstream_dependencies",
		"provisioning_source_chains",
		"consumer_repositories",
		"dependents",
		"entrypoints",
		"entrypoint_candidates",
		"network_paths",
		"hostnames",
	}
	for _, capRows := range []int{10, 5, 2, 1} {
		if storyJSONSize(data) <= target {
			break
		}
		trimStoryTopListsToCap(data, topListKeys, capRows, trimmed)
		trimStoryEvidenceGraphForBudget(data, trimmed, capRows)
		trimStoryTraceForBudget(data, trimmed, max(1, capRows))
		trimStoryInvestigationForBudget(data, trimmed, capRows)
		trimStoryNestedListForBudget(data, "api_surface", "endpoints", capRows, trimmed)
		trimStoryNestedListForBudget(data, "deployment_evidence", "artifacts", capRows, trimmed)
	}

	if storyJSONSize(data) > target {
		if clipStoryProseForBudget(data, "story", 1024, trimmed) {
			addOmission("story", contextEvidenceBudgetTruncated, 1)
		}
		trimStoryTopListsToCap(data, topListKeys, 0, trimmed)
		trimStoryEvidenceGraphForBudget(data, trimmed, 0)
		trimStoryNestedListForBudget(data, "api_surface", "endpoints", 0, trimmed)
		trimStoryNestedListForBudget(data, "deployment_evidence", "artifacts", 0, trimmed)
	}
	if storyJSONSize(data) > target {
		trimOversizedFallbackKeys(data, target, trimmed, map[string]bool{
			"service_name": true, "evidence_detail": true, "evidence_detail_drilldown": true,
			"deployment_overview": true, "result_limits": true, "raw_context_limits": true,
			"answer_metadata": true, "service_identity": true, "code_to_runtime_trace": true,
			"investigation": true, "ci_cd_evidence": true,
		}, addOmission)
	}

	finalizeStoryBudgetMetadata(data, budget, trimmed, false)
	if storyJSONSize(data) > budget {
		if clipStoryProseForBudget(data, "story", 256, trimmed) {
			addOmission("story", contextEvidenceBudgetTruncated, 1)
		}
		trimStoryTraceForBudget(data, trimmed, 1)
		trimOversizedFallbackKeys(data, budget-metadataReserve, trimmed, map[string]bool{
			"service_name": true, "evidence_detail": true, "evidence_detail_drilldown": true,
			"budget_truncated": true, "budget_bytes": true, "budget_trimmed_sections": true,
		}, addOmission)
		finalizeStoryBudgetMetadata(data, budget, trimmed, false)
	}
	recordMissingTrimOmissions(trimmed, addOmission)
}

func recordMissingTrimOmissions(trimmed map[string]map[string]any, addOmission func(string, string, int)) {
	keys := make([]string, 0, len(trimmed))
	for k := range trimmed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		addOmission(k, contextEvidenceBudgetTruncated, IntVal(trimmed[k], "before_budget_trim"))
	}
}

func trimStoryTopListsToCap(data map[string]any, keys []string, capRows int, trimmed map[string]map[string]any) {
	type sizedKey struct {
		key  string
		size int
	}
	sized := make([]sizedKey, 0, len(keys))
	for _, key := range keys {
		rows := MapSliceValue(data, key)
		if len(rows) > capRows {
			sized = append(sized, sizedKey{key: key, size: storyJSONSize(rows)})
		}
	}
	sort.SliceStable(sized, func(i, j int) bool {
		if sized[i].size != sized[j].size {
			return sized[i].size > sized[j].size
		}
		return sized[i].key < sized[j].key
	})
	for _, item := range sized {
		rows := MapSliceValue(data, item.key)
		if len(rows) <= capRows {
			continue
		}
		data[item.key] = rows[:capRows]
		recordBudgetTrim(trimmed, item.key, len(rows), capRows)
	}
}

func trimStoryNestedListForBudget(data map[string]any, parentKey, listKey string, capRows int, trimmed map[string]map[string]any) {
	holder := MapValue(data, parentKey)
	if len(holder) == 0 {
		return
	}
	rows := MapSliceValue(holder, listKey)
	if len(rows) <= capRows {
		return
	}
	shaped := CopyMap(holder)
	shaped[listKey] = rows[:capRows]
	data[parentKey] = shaped
	recordBudgetTrim(trimmed, parentKey+"."+listKey, len(rows), capRows)
}

func trimStoryInvestigationForBudget(data map[string]any, trimmed map[string]map[string]any, capRows int) {
	inv := MapValue(data, "investigation")
	if len(inv) == 0 {
		return
	}
	shaped := CopyMap(inv)
	changed := false
	for _, key := range []string{"repositories_considered", "repositories_with_evidence"} {
		rows := MapSliceValue(shaped, key)
		if len(rows) == 0 {
			continue
		}
		var marker []map[string]any
		if last := rows[len(rows)-1]; StringVal(last, "repo_id") == storyTruncationMarkerRepoID {
			marker, rows = rows[len(rows)-1:], rows[:len(rows)-1]
		}
		if len(rows) <= capRows {
			continue
		}
		kept := append(append([]map[string]any{}, rows[:capRows]...), marker...)
		shaped[key] = kept
		recordBudgetTrim(trimmed, "investigation."+key, len(rows), capRows)
		changed = true
	}
	if changed {
		data["investigation"] = shaped
	}
}

func trimStoryEvidenceGraphForBudget(data map[string]any, trimmed map[string]map[string]any, capEdges int) {
	graph := MapValue(data, "evidence_graph")
	if len(graph) == 0 {
		return
	}
	edges := MapSliceValue(graph, "edges")
	nodes := MapSliceValue(graph, "nodes")
	if len(edges) <= capEdges && len(nodes) <= max(capEdges*2, 4) {
		return
	}
	shaped := CopyMap(graph)
	keptEdges := edges
	if len(edges) > capEdges {
		keptEdges = edges[:capEdges]
		shaped["edges"] = keptEdges
		edgeTotal := max(len(edges), IntVal(graph, "edge_count"))
		shaped["edge_count"] = edgeTotal
		shaped["edges_truncated"] = true
		shaped["edges_omitted"] = edgeTotal - len(keptEdges)
		recordBudgetTrim(trimmed, "evidence_graph.edges", len(edges), len(keptEdges))
	}
	if len(nodes) > 0 {
		touched := make(map[string]struct{}, 2*len(keptEdges))
		for _, edge := range keptEdges {
			touched[StringVal(edge, "source")] = struct{}{}
			touched[StringVal(edge, "target")] = struct{}{}
		}
		keptNodes := make([]map[string]any, 0, len(nodes))
		for _, node := range nodes {
			_, onEdge := touched[StringVal(node, "id")]
			if onEdge || StringVal(node, "role") == "workload" || StringVal(node, "role") == "source_repository" {
				keptNodes = append(keptNodes, node)
			}
		}
		if len(keptNodes) < len(nodes) {
			shaped["nodes"] = keptNodes
			nodeTotal := max(len(nodes), IntVal(graph, "node_count"))
			shaped["node_count"] = nodeTotal
			shaped["nodes_truncated"] = len(keptNodes) < nodeTotal
			shaped["nodes_omitted"] = nodeTotal - len(keptNodes)
			recordBudgetTrim(trimmed, "evidence_graph.nodes", len(nodes), len(keptNodes))
		}
	}
	data["evidence_graph"] = shaped
}

func trimStoryTraceForBudget(data map[string]any, trimmed map[string]map[string]any, capRows int) {
	trace := MapValue(data, "code_to_runtime_trace")
	segments := MapSliceValue(trace, "segments")
	if len(segments) == 0 {
		return
	}
	changed := false
	shapedSegments := make([]map[string]any, 0, len(segments))
	for _, segment := range segments {
		shaped := CopyMap(segment)
		rows := MapSliceValue(segment, "evidence")
		if len(rows) > capRows {
			kept := rows[:capRows]
			shaped["evidence"] = kept
			total := max(len(rows), IntVal(segment, "evidence_count"))
			shaped["evidence_count"] = total
			shaped["truncated"] = true
			shaped["evidence_shipped"] = len(kept)
			shaped["evidence_omitted"] = total - len(kept)
			recordBudgetTrim(trimmed, "code_to_runtime_trace."+StringVal(segment, "name")+".evidence", len(rows), len(kept))
			changed = true
		}
		shapedSegments = append(shapedSegments, shaped)
	}
	if changed {
		shapedTrace := CopyMap(trace)
		shapedTrace["segments"] = shapedSegments
		data["code_to_runtime_trace"] = shapedTrace
	}
}

func clipStoryProseForBudget(data map[string]any, key string, maxBytes int, trimmed map[string]map[string]any) bool {
	prose, ok := data[key].(string)
	if !ok || len(prose) <= maxBytes {
		return false
	}
	const suffix = "... [truncated for MCP byte budget]"
	cut := max(maxBytes-len(suffix), 0)
	for cut > 0 && cut < len(prose) && !utf8.RuneStart(prose[cut]) {
		cut--
	}
	clipped := prose[:cut] + suffix
	data[key] = clipped
	recordBudgetTrim(trimmed, key, len(prose), len(clipped))
	return true
}

func trimOversizedFallbackKeys(
	data map[string]any,
	target int,
	trimmed map[string]map[string]any,
	protected map[string]bool,
	addOmission func(string, string, int),
) {
	type keySize struct {
		key  string
		size int
	}
	candidates := make([]keySize, 0, len(data))
	for key, val := range data {
		if protected[key] {
			continue
		}
		size := storyJSONSize(val)
		if size > 512 {
			candidates = append(candidates, keySize{key: key, size: size})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].size != candidates[j].size {
			return candidates[i].size > candidates[j].size
		}
		return candidates[i].key < candidates[j].key
	})
	for _, item := range candidates {
		if storyJSONSize(data) <= target {
			break
		}
		switch val := data[item.key].(type) {
		case []map[string]any:
			if len(val) > 0 {
				data[item.key] = []map[string]any{}
				recordBudgetTrim(trimmed, item.key, len(val), 0)
				if addOmission != nil {
					addOmission(item.key, contextEvidenceBudgetTruncated, len(val))
				}
			}
		case []any:
			if len(val) > 0 {
				data[item.key] = []any{}
				recordBudgetTrim(trimmed, item.key, len(val), 0)
				if addOmission != nil {
					addOmission(item.key, contextEvidenceBudgetTruncated, len(val))
				}
			}
		case []string:
			if len(val) > 0 {
				data[item.key] = []string{}
				recordBudgetTrim(trimmed, item.key, len(val), 0)
				if addOmission != nil {
					addOmission(item.key, contextEvidenceBudgetTruncated, len(val))
				}
			}
		case map[string]any:
			data[item.key] = map[string]any{"budget_omitted": true}
			recordBudgetTrim(trimmed, item.key, item.size, 23)
			if addOmission != nil {
				addOmission(item.key, contextEvidenceBudgetTruncated, max(len(val), 1))
			}
		case string:
			if clipStoryProseForBudget(data, item.key, 256, trimmed) && addOmission != nil {
				addOmission(item.key, contextEvidenceBudgetTruncated, 1)
			}
		}
	}
}
