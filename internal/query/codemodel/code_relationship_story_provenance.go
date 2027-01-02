// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codemodel

import (
	"encoding/json"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

const (
	relationshipStoryProvenanceCodeEdge        = "code_edge"
	relationshipStoryProvenanceCorrelationEdge = "correlation_edge"
	relationshipStoryProvenanceValueFlowEdge   = "value_flow_edge"
	relationshipStoryProvenanceUnsupported     = "unsupported"

	relationshipStoryTruthDerived     = "derived"
	relationshipStoryTruthHeuristic   = "heuristic"
	relationshipStoryTruthUnsupported = "unsupported"

	relationshipStoryTierHigh        = "high"
	relationshipStoryTierMedium      = "medium"
	relationshipStoryTierLow         = "low"
	relationshipStoryTierUnsupported = "unsupported"
)

// RelationshipStoryProvenance derives the provenance envelope for one story row.
func RelationshipStoryProvenance(row map[string]any) map[string]any {
	confidence, hasConfidence := relationshipStoryNumericConfidence(row)
	sourceFamily := relationshipStoryProvenanceSourceFamily(row)
	truthState := relationshipStoryProvenanceTruthState(row, sourceFamily, hasConfidence)
	provenance := map[string]any{
		"confidence_state": relationshipStoryConfidenceState(hasConfidence),
		"confidence_tier":  relationshipStoryConfidenceTier(confidence, hasConfidence),
		"method":           relationshipStoryProvenanceMethod(row),
		"source_family":    sourceFamily,
		"reason":           relationshipStoryProvenanceReason(row),
		"truth_state":      truthState,
		"derived":          truthState == relationshipStoryTruthDerived,
		"heuristic":        truthState == relationshipStoryTruthHeuristic,
		"unsupported":      truthState == relationshipStoryTruthUnsupported,
	}
	if hasConfidence {
		provenance["confidence"] = confidence
	}
	if trail := relationshipStoryWhyTrail(row); len(trail) > 0 {
		provenance["why_trail"] = trail
	}
	if querycontract.BoolVal(row, "why_trail_truncated") {
		provenance["why_trail_truncated"] = true
	}
	if rp := relationshipStoryRulePackProvenance(row); len(rp) > 0 {
		provenance["rule_pack"] = rp
	}
	return provenance
}

func relationshipStoryRulePackProvenance(row map[string]any) map[string]any {
	name := strings.TrimSpace(querycontract.StringVal(row, "rule_pack"))
	if name == "" {
		return nil
	}
	out := map[string]any{"name": name}
	if version := strings.TrimSpace(querycontract.StringVal(row, "rule_pack_version")); version != "" {
		out["version"] = version
	}
	if digest := strings.TrimSpace(querycontract.StringVal(row, "pack_digest")); digest != "" {
		out["pack_digest"] = digest
	}
	if truthLevel := strings.TrimSpace(querycontract.StringVal(row, "truth_level")); truthLevel != "" {
		out["truth_level"] = truthLevel
	}
	if evidenceSource := strings.TrimSpace(querycontract.StringVal(row, "evidence_source")); evidenceSource != "" {
		out["evidence_source"] = evidenceSource
	}
	if matched := querycontract.StringSliceVal(row, "matched_rules"); len(matched) > 0 {
		out["matched_rules"] = matched
	}
	return out
}

// relationshipStoryConfidenceTier maps a numeric confidence to a named tier so
// agents can weight an edge without hard-coding the ADR #2222 tier numbers. It
// is a presentation derivation of confidence; it never changes truth_state and
// never upgrades a heuristic or unsupported edge into canonical truth. A row
// with no recorded confidence is "unsupported", not silently promoted.
func relationshipStoryConfidenceTier(confidence float64, hasConfidence bool) string {
	switch {
	case !hasConfidence:
		return relationshipStoryTierUnsupported
	case confidence >= 0.90:
		return relationshipStoryTierHigh
	case confidence >= 0.70:
		return relationshipStoryTierMedium
	default:
		return relationshipStoryTierLow
	}
}

func relationshipStoryConfidenceState(hasConfidence bool) string {
	if hasConfidence {
		return "reported"
	}
	return relationshipStoryProvenanceUnsupported
}

func relationshipStoryProvenanceMethod(row map[string]any) string {
	for _, key := range []string{"resolution_method", "confidence_basis", "resolution_source", "evidence_type", "evidence_source", "rule_pack", "call_kind"} {
		if value := strings.TrimSpace(querycontract.StringVal(row, key)); value != "" {
			return value
		}
	}
	return relationshipStoryProvenanceUnsupported
}

func relationshipStoryProvenanceReason(row map[string]any) string {
	if reason := strings.TrimSpace(querycontract.StringVal(row, "reason")); reason != "" {
		return reason
	}
	return "not_reported"
}

func relationshipStoryProvenanceSourceFamily(row map[string]any) string {
	if querycontract.StringVal(row, "type") == "TAINT_FLOWS_TO" || strings.TrimSpace(querycontract.StringVal(row, "why_trail_json")) != "" {
		return relationshipStoryProvenanceValueFlowEdge
	}
	if strings.TrimSpace(querycontract.StringVal(row, "resolution_method")) != "" {
		return relationshipStoryProvenanceCodeEdge
	}
	if strings.TrimSpace(querycontract.StringVal(row, "confidence_basis")) != "" ||
		strings.TrimSpace(querycontract.StringVal(row, "resolution_source")) != "" ||
		strings.TrimSpace(querycontract.StringVal(row, "evidence_type")) != "" ||
		strings.TrimSpace(querycontract.StringVal(row, "rule_pack")) != "" ||
		len(querycontract.StringSliceVal(row, "evidence_kinds")) > 0 ||
		querycontract.IntVal(row, "evidence_count") > 0 {
		return relationshipStoryProvenanceCorrelationEdge
	}
	return relationshipStoryProvenanceUnsupported
}

func relationshipStoryProvenanceTruthState(row map[string]any, sourceFamily string, hasConfidence bool) string {
	if strings.TrimSpace(querycontract.StringVal(row, "rule_pack")) != "" {
		switch strings.ToLower(strings.TrimSpace(querycontract.StringVal(row, "truth_level"))) {
		case "exact", "derived":
			return relationshipStoryTruthDerived
		case "heuristic":
			return relationshipStoryTruthHeuristic
		}
	}
	if sourceFamily == relationshipStoryProvenanceUnsupported || !hasConfidence {
		return relationshipStoryTruthUnsupported
	}
	if sourceFamily == relationshipStoryProvenanceValueFlowEdge {
		return relationshipStoryTruthDerived
	}
	if sourceFamily == relationshipStoryProvenanceCorrelationEdge {
		return relationshipStoryTruthHeuristic
	}
	method := strings.ToLower(strings.TrimSpace(relationshipStoryProvenanceMethod(row)))
	if strings.Contains(method, "semantic") || strings.Contains(method, "heuristic") {
		return relationshipStoryTruthHeuristic
	}
	return relationshipStoryTruthDerived
}

func relationshipStoryWhyTrail(row map[string]any) []any {
	raw := strings.TrimSpace(querycontract.StringVal(row, "why_trail_json"))
	if raw == "" {
		return nil
	}
	var decoded []any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	return decoded
}
