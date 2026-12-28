// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode

import (
	"encoding/json"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// deadCodeInvestigationByteBudget bounds the serialized HTTP/MCP response
// envelope of POST /api/v0/code/dead-code/investigate within 64 KiB (#13451).
const deadCodeInvestigationByteBudget = 65536

var deadCodeCompactMetadataKeys = []string{
	"framework",
	"exactness_blockers",
	"dead_code_root_kinds",
	"scope_exactness_blockers",
	"is_exported",
	"visibility",
	"decorators",
}

func deadCodeEnvelopeSize(data map[string]any, truth *querycontract.TruthEnvelope) int {
	raw, err := json.Marshal(querycontract.ResponseEnvelope{
		Data:  data,
		Truth: truth,
	})
	if err != nil {
		return 0
	}
	return len(raw)
}

func recordDeadCodeBudgetTrim(trimmed map[string]map[string]any, section string, before, shipped int) {
	if shipped >= before {
		return
	}
	if prev, ok := trimmed[section]; ok {
		origBefore := querycontract.IntVal(prev, "before_budget_trim")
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

// boundDeadCodeInvestigationPayload keeps the serialized investigation
// response envelope <= budget bytes. Responses already within budget are
// returned byte-for-byte untouched.
func boundDeadCodeInvestigationPayload(
	data map[string]any,
	truth *querycontract.TruthEnvelope,
	req DeadCodeInvestigationRequest,
	activeOrder []string,
	budget int,
) {
	if budget <= 0 || deadCodeEnvelopeSize(data, truth) <= budget {
		return
	}
	const reserve = 1536
	target := max(budget-reserve, budget/2)
	trimmed := map[string]map[string]any{}
	seenOmission := map[string]bool{}
	if truth != nil {
		for _, o := range truth.Omissions {
			seenOmission[o.Section] = true
		}
	}
	addOmission := func(section, detail string, total int) {
		if truth == nil || seenOmission[section] {
			return
		}
		seenOmission[section] = true
		truth.Omissions = append(truth.Omissions, querycontract.TruthOmission{
			Section: section,
			Detail:  detail,
			Total:   total,
		})
	}
	remainingActiveOrder := append([]string(nil), activeOrder...)

	// Step 1: compact bulky per-candidate metadata & semantic_summary blobs.
	if compacted := compactDeadCodeInvestigationBuckets(data); compacted > 0 {
		trimmed["candidate_buckets.metadata"] = map[string]any{
			"compacted_rows": compacted,
			"detail":         "bulky AST/metadata fields dropped to fit MCP byte budget; use get_entity_content via source_handle for full source",
		}
		addOmission("candidate_buckets.metadata", querycontract.ContextEvidenceDetailHandles, compacted)
	}

	// Step 2: deduplicate static root-policy lists already carried in analysis.
	if deadCodeEnvelopeSize(data, truth) > target {
		dedupeDeadCodeRootPolicy(data, trimmed, addOmission)
	}

	// Step 3: trim suppressed bucket first before touching active candidates.
	if deadCodeEnvelopeSize(data, truth) > target {
		trimDeadCodeSuppressedForBudget(data, truth, target, trimmed, addOmission)
	}

	// Step 4: drop static multi-language reference catalogs from analysis.
	if deadCodeEnvelopeSize(data, truth) > target {
		trimDeadCodeAnalysisCatalogs(data, trimmed, addOmission)
	}

	// Step 5: trim recommended_next_calls, exactness_blockers, and coverage.languages.
	if deadCodeEnvelopeSize(data, truth) > target {
		trimDeadCodeSupportingSections(data, truth, req.Language, target, trimmed, addOmission)
	}

	// Step 6: if still over budget, trim active buckets strictly from the tail
	// of the unified active stream so next_offset pagination stays lossless.
	if deadCodeEnvelopeSize(data, truth) > target {
		trimDeadCodeActiveBucketsForBudget(data, truth, req, &remainingActiveOrder, target, trimmed, addOmission)
	}

	setBudgetSections := func() {
		budgetSections := make(map[string]any, len(trimmed))
		for k, v := range trimmed {
			budgetSections[k] = v
		}
		data["budget_trimmed_sections"] = budgetSections
	}
	data["budget_truncated"] = true
	data["budget_bytes"] = budget
	setBudgetSections()
	if deadCodeEnvelopeSize(data, truth) > budget {
		trimDeadCodeActiveBucketsForBudget(data, truth, req, &remainingActiveOrder, max(budget-128, budget/2), trimmed, addOmission)
		setBudgetSections()
	}
}

func compactDeadCodeInvestigationBuckets(data map[string]any) int {
	buckets := querycontract.MapValue(data, "candidate_buckets")
	if len(buckets) == 0 {
		return 0
	}
	shapedBuckets := querycontract.CopyMap(buckets)
	compacted := 0
	for _, bucketKey := range []string{"cleanup_ready", "ambiguous", "suppressed"} {
		rows := querycontract.MapSliceValue(shapedBuckets, bucketKey)
		if len(rows) == 0 {
			continue
		}
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			shaped := querycontract.CopyMap(row)
			changed := false
			if _, has := shaped["semantic_summary"]; has {
				delete(shaped, "semantic_summary")
				changed = true
			}
			if meta, ok := shaped["metadata"].(map[string]any); ok && len(meta) > 0 {
				compactMeta := make(map[string]any, len(deadCodeCompactMetadataKeys))
				for _, k := range deadCodeCompactMetadataKeys {
					v, exists := meta[k]
					if !exists {
						continue
					}
					if k == "decorators" {
						if decs := querycontract.StringSliceVal(meta, "decorators"); len(decs) > 5 {
							compactMeta[k] = decs[:5]
							changed = true
							continue
						}
					}
					compactMeta[k] = v
				}
				if len(compactMeta) != len(meta) {
					changed = true
				}
				if len(compactMeta) == 0 {
					delete(shaped, "metadata")
				} else {
					shaped["metadata"] = compactMeta
				}
			}
			if changed {
				compacted++
			}
			out = append(out, shaped)
		}
		shapedBuckets[bucketKey] = out
	}
	if compacted > 0 {
		data["candidate_buckets"] = shapedBuckets
	}
	return compacted
}

func dedupeDeadCodeRootPolicy(data map[string]any, trimmed map[string]map[string]any, addOmission func(string, string, int)) {
	policy := querycontract.MapValue(data, "root_policy")
	if len(policy) == 0 {
		return
	}
	analysis := querycontract.MapValue(data, "analysis")
	shaped := querycontract.CopyMap(policy)
	removed := 0
	for _, key := range []string{"modeled_framework_roots", "modeled_entrypoints", "modeled_public_api", "root_categories_used"} {
		if _, exists := shaped[key]; exists {
			delete(shaped, key)
			if _, inAnalysis := analysis[key]; inAnalysis {
				shaped[key+"_shipped_at"] = "analysis"
			}
			removed++
		}
	}
	if removed > 0 {
		data["root_policy"] = shaped
		recordDeadCodeBudgetTrim(trimmed, "root_policy", removed, 0)
		addOmission("root_policy", "omitted", removed)
	}
}

func trimDeadCodeSuppressedForBudget(
	data map[string]any,
	truth *querycontract.TruthEnvelope,
	target int,
	trimmed map[string]map[string]any,
	addOmission func(string, string, int),
) {
	buckets := querycontract.MapValue(data, "candidate_buckets")
	suppressed := querycontract.MapSliceValue(buckets, "suppressed")
	if len(suppressed) == 0 {
		return
	}
	origLen := len(suppressed)
	for len(suppressed) > 0 && deadCodeEnvelopeSize(data, truth) > target {
		nextLen := len(suppressed) / 2
		suppressed = suppressed[:nextLen]
		shapedBuckets := querycontract.CopyMap(buckets)
		shapedBuckets["suppressed"] = suppressed
		data["candidate_buckets"] = shapedBuckets
		buckets = shapedBuckets
		syncDeadCodeCountsAndCoverage(data, true)
	}
	if len(suppressed) < origLen {
		recordDeadCodeBudgetTrim(trimmed, "candidate_buckets.suppressed", origLen, len(suppressed))
		addOmission("candidate_buckets.suppressed", "budget_truncated", origLen)
	}
}

func trimDeadCodeAnalysisCatalogs(data map[string]any, trimmed map[string]map[string]any, addOmission func(string, string, int)) {
	analysis := querycontract.MapValue(data, "analysis")
	if len(analysis) == 0 {
		return
	}
	shaped := querycontract.CopyMap(analysis)
	deletedKeys := make([]string, 0, 6)
	for _, key := range []string{
		"modeled_framework_roots",
		"modeled_entrypoints",
		"modeled_public_api",
		"modeled_go_semantic_roots",
		"dead_code_language_exactness_blockers",
		"notes",
	} {
		if _, exists := shaped[key]; exists {
			delete(shaped, key)
			deletedKeys = append(deletedKeys, key)
		}
	}
	if len(deletedKeys) == 0 {
		return
	}
	shaped["catalog_lists_omitted_for_budget"] = true
	data["analysis"] = shaped
	if policy := querycontract.MapValue(data, "root_policy"); len(policy) > 0 {
		shapedPolicy := querycontract.CopyMap(policy)
		policyChanged := false
		for _, key := range deletedKeys {
			pointerKey := key + "_shipped_at"
			if _, hasPointer := shapedPolicy[pointerKey]; hasPointer {
				delete(shapedPolicy, pointerKey)
				policyChanged = true
			}
		}
		if policyChanged {
			shapedPolicy["catalog_lists_omitted_for_budget"] = true
			data["root_policy"] = shapedPolicy
		}
	}
	recordDeadCodeBudgetTrim(trimmed, "analysis.catalog_lists", len(deletedKeys), 0)
	addOmission("analysis.catalog_lists", "omitted", len(deletedKeys))
}

func trimDeadCodeSupportingSections(
	data map[string]any,
	truth *querycontract.TruthEnvelope,
	requestedLanguage string,
	target int,
	trimmed map[string]map[string]any,
	addOmission func(string, string, int),
) {
	if calls := querycontract.MapSliceValue(data, "recommended_next_calls"); len(calls) > 4 && deadCodeEnvelopeSize(data, truth) > target {
		data["recommended_next_calls"] = calls[:4]
		recordDeadCodeBudgetTrim(trimmed, "recommended_next_calls", len(calls), 4)
		addOmission("recommended_next_calls", "budget_truncated", len(calls))
	}
	if requestedLanguage == "" && deadCodeEnvelopeSize(data, truth) > target {
		if blockers := querycontract.MapValue(data, "exactness_blockers"); len(blockers) > 0 {
			data["exactness_blockers"] = map[string]any{"budget_omitted": true, "language_count": len(blockers)}
			recordDeadCodeBudgetTrim(trimmed, "exactness_blockers", len(blockers), 0)
			addOmission("exactness_blockers", "omitted", len(blockers))
		}
	}
	if cov := querycontract.MapValue(data, "coverage"); len(cov) > 0 && deadCodeEnvelopeSize(data, truth) > target {
		if langs := querycontract.MapSliceValue(cov, "languages"); len(langs) > 10 {
			shapedCov := querycontract.CopyMap(cov)
			shapedCov["languages"] = langs[:10]
			shapedCov["languages_truncated"] = true
			data["coverage"] = shapedCov
			recordDeadCodeBudgetTrim(trimmed, "coverage.languages", len(langs), 10)
			addOmission("coverage.languages", "budget_truncated", len(langs))
		}
	}
}

func normalizeDeadCodeActiveOrder(order []string, cleanupCount, ambiguousCount int) []string {
	c, a := 0, 0
	for _, tag := range order {
		switch tag {
		case "cleanup_ready":
			c++
		case "ambiguous":
			a++
		}
	}
	if c == cleanupCount && a == ambiguousCount && len(order) == cleanupCount+ambiguousCount {
		return order
	}
	fallback := make([]string, 0, cleanupCount+ambiguousCount)
	for range cleanupCount {
		fallback = append(fallback, "cleanup_ready")
	}
	for range ambiguousCount {
		fallback = append(fallback, "ambiguous")
	}
	return fallback
}

func trimDeadCodeActiveBucketsForBudget(
	data map[string]any,
	truth *querycontract.TruthEnvelope,
	req DeadCodeInvestigationRequest,
	activeOrder *[]string,
	target int,
	trimmed map[string]map[string]any,
	addOmission func(string, string, int),
) {
	buckets := querycontract.MapValue(data, "candidate_buckets")
	origCleanupRows := querycontract.MapSliceValue(buckets, "cleanup_ready")
	origAmbiguousRows := querycontract.MapSliceValue(buckets, "ambiguous")
	origCleanup := len(origCleanupRows)
	origAmbiguous := len(origAmbiguousRows)
	order := normalizeDeadCodeActiveOrder(*activeOrder, origCleanup, origAmbiguous)
	if len(order) == 0 || deadCodeEnvelopeSize(data, truth) <= target {
		return
	}

	applyKeep := func(keep int) {
		keepCleanup, keepAmbiguous := 0, 0
		for _, tag := range order[:keep] {
			if tag == "cleanup_ready" {
				keepCleanup++
			} else {
				keepAmbiguous++
			}
		}
		shapedBuckets := querycontract.CopyMap(querycontract.MapValue(data, "candidate_buckets"))
		shapedBuckets["cleanup_ready"] = origCleanupRows[:keepCleanup]
		shapedBuckets["ambiguous"] = origAmbiguousRows[:keepAmbiguous]
		data["candidate_buckets"] = shapedBuckets
		syncDeadCodeActivePagination(data, req)
	}

	lo, hi, best := 0, len(order)-1, 0
	for lo <= hi {
		mid := lo + (hi-lo)/2
		applyKeep(mid)
		if deadCodeEnvelopeSize(data, truth) <= target {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	applyKeep(best)
	*activeOrder = order[:best]

	buckets = querycontract.MapValue(data, "candidate_buckets")
	newCleanup := len(querycontract.MapSliceValue(buckets, "cleanup_ready"))
	newAmbiguous := len(querycontract.MapSliceValue(buckets, "ambiguous"))
	if newAmbiguous < origAmbiguous {
		recordDeadCodeBudgetTrim(trimmed, "candidate_buckets.ambiguous", origAmbiguous, newAmbiguous)
		addOmission("candidate_buckets.ambiguous", "budget_truncated", origAmbiguous)
	}
	if newCleanup < origCleanup {
		recordDeadCodeBudgetTrim(trimmed, "candidate_buckets.cleanup_ready", origCleanup, newCleanup)
		addOmission("candidate_buckets.cleanup_ready", "budget_truncated", origCleanup)
	}
	if truth != nil && truth.Reason == "" {
		truth.Reason = fmt.Sprintf("response compacted to fit %d-byte MCP budget", deadCodeInvestigationByteBudget)
	}
}

func syncDeadCodeCountsAndCoverage(data map[string]any, suppressedTruncated bool) {
	buckets := querycontract.MapValue(data, "candidate_buckets")
	counts := querycontract.CopyMap(querycontract.MapValue(data, "bucket_counts"))
	counts["cleanup_ready"] = len(querycontract.MapSliceValue(buckets, "cleanup_ready"))
	counts["ambiguous"] = len(querycontract.MapSliceValue(buckets, "ambiguous"))
	counts["suppressed"] = len(querycontract.MapSliceValue(buckets, "suppressed"))
	if suppressedTruncated {
		counts["suppressed_truncated"] = true
		data["suppressed_truncated"] = true
		if cov := querycontract.MapValue(data, "coverage"); len(cov) > 0 {
			shapedCov := querycontract.CopyMap(cov)
			shapedCov["suppressed_truncated"] = true
			data["coverage"] = shapedCov
		}
	}
	data["bucket_counts"] = counts
}

func syncDeadCodeActivePagination(data map[string]any, req DeadCodeInvestigationRequest) {
	syncDeadCodeCountsAndCoverage(data, false)
	buckets := querycontract.MapValue(data, "candidate_buckets")
	activeReturned := len(querycontract.MapSliceValue(buckets, "cleanup_ready")) +
		len(querycontract.MapSliceValue(buckets, "ambiguous"))
	data["display_truncated"] = true
	data["truncated"] = true
	var nextOffset any
	if activeReturned > 0 && req.Offset+activeReturned <= deadCodeInvestigationMaxOffset {
		nextOffset = req.Offset + activeReturned
	}
	data["next_offset"] = nextOffset
	pageMeta := pagination.OffsetLowerBound(activeReturned, req.Limit, req.Offset, true, "")
	if nextOffset == nil {
		pageMeta.NextArgs = nil
	} else if nextInt, ok := nextOffset.(int); ok {
		pageMeta.NextArgs = map[string]any{"offset": nextInt}
	}
	data["pagination"] = pageMeta
	if cov := querycontract.MapValue(data, "coverage"); len(cov) > 0 {
		shapedCov := querycontract.CopyMap(cov)
		shapedCov["truncated"] = true
		if nextOffset != nil {
			shapedCov["next_offset"] = nextOffset
		} else {
			delete(shapedCov, "next_offset")
		}
		data["coverage"] = shapedCov
	}
}
