// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import "errors"

// The status allowlist (status PR5, epic #69, extended by #931): the nine
// Cypher statements the shared-key status hosted-readiness (#287) and
// index-status (#288, #931) handlers emit, each compared byte for byte, each
// pinned to the method (Run or RunSingle) its call site uses, and each bound
// to one reviewed parameter shape. This is a separate reviewed surface from
// the delta-union single statement in statement.go, which is not widened. The
// census is docs/internal/decisions/status-read-census.md (PR5 section); the
// independent literal re-pins live in status_statement_test.go, so an upstream
// statement change fails a test instead of silently serving new Cypher.

// StatusRepositoryCountCypher is the repository count both PR5
// handlers read through RunSingle, and the statement the boot graph
// probe runs (cmd/eshu-api/status_graph_boot.go).
const StatusRepositoryCountCypher = "MATCH (r:Repository) RETURN count(r) as count"

// statusGraphNodeCountCypher counts all graph nodes for the unscoped
// index-status summary's graph.node_count total (#931, RunSingle).
const statusGraphNodeCountCypher = "MATCH (n) RETURN count(n) AS node_count"

// statusGraphRelationshipCountCypher counts all directed graph relationships
// for the unscoped index-status summary's graph.relationship_count total
// (#931, RunSingle).
const statusGraphRelationshipCountCypher = "MATCH ()-[r]->() RETURN count(r) AS relationship_count"

// statusCountByStateCypher groups Repository nodes by evidence
// source for the index payload's by-state split (Run).
const statusCountByStateCypher = "MATCH (r:Repository)\nRETURN r.evidence_source AS src, count(*) AS count"

// statusCandidatePageCypher pages name-only Workload candidates
// for the hosted-readiness legacy-workload Detect (Run).
const statusCandidatePageCypher = "MATCH (w:Workload)\nWHERE 'workload:' + w.name = w.id AND w.generation_id IS NULL AND w.id > $after\nRETURN w.id AS id, w.name AS name, w.repo_id AS repo_id\nORDER BY w.id\nLIMIT $limit"

// statusInstanceEdgeCypher finds Detect candidates reached by a
// WorkloadInstance edge (Run).
const statusInstanceEdgeCypher = "MATCH (i:WorkloadInstance)-[r:INSTANCE_OF]->(w:Workload)\nWHERE w.id IN $ids\nRETURN DISTINCT w.id AS id"

// statusInstancePropertyCypher finds Detect candidates a
// WorkloadInstance names in its workload_id property (Run).
const statusInstancePropertyCypher = "MATCH (i:WorkloadInstance)\nWHERE i.workload_id IN $ids\nRETURN DISTINCT i.workload_id AS id"

// statusTwinCypher finds generation-stamped scoped twins of Detect
// candidates (Run).
const statusTwinCypher = "MATCH (rp:Repository)-[d:DEFINES]->(t:Workload)\nWHERE t.id IN $twin_ids AND t.generation_id IS NOT NULL\nRETURN t.id AS id, rp.id AS repo_id"

// statusRelationshipsCypher lists relationships incident on Detect
// candidates (Run).
const statusRelationshipsCypher = "MATCH (w:Workload)-[r]-(o)\nWHERE w.id IN $ids\nRETURN w.id AS id, type(r) AS type, startNode(r) = w AS outgoing, o.id AS other_id, labels(o) AS other_labels"

var (
	// ErrStatusStatementNotAllowed reports a statement-plus-method
	// pair outside the status allowlist.
	ErrStatusStatementNotAllowed = errors.New("graphread: statement is not an allowlisted status statement")
	// ErrStatusParamsNotAllowed reports parameters outside the
	// allowlisted shape of an allowlisted status statement.
	ErrStatusParamsNotAllowed = errors.New("graphread: parameters are not the allowlisted status parameters")
)

// statusParamKind names one reviewed parameter shape element.
type statusParamKind int

const (
	// statusParamString is a string parameter (the keyset cursor).
	statusParamString statusParamKind = iota
	// statusParamPageLimit is the Detect page probe: an integer in
	// 1..501 (want+1 with want in 1..500 at the pin).
	statusParamPageLimit
	// statusParamStringSlice is a page of ids: []string, 1..500.
	statusParamStringSlice
)

// statusStatementShape is one allowlist entry: the method the
// statement may arrive through and the exact parameters it binds.
type statusStatementShape struct {
	single bool
	params map[string]statusParamKind
}

// statusAllowlist is the complete AllScopes status census. The
// scoped index count (a dynamically built WHERE over grant
// parameters), the Detect by-IDs statement, and every write are
// absent on purpose and refused: see the PR5 census.
var statusAllowlist = map[string]statusStatementShape{
	StatusRepositoryCountCypher:        {single: true},
	statusGraphNodeCountCypher:         {single: true},
	statusGraphRelationshipCountCypher: {single: true},
	statusCountByStateCypher:           {},
	statusCandidatePageCypher:          {params: map[string]statusParamKind{"after": statusParamString, "limit": statusParamPageLimit}},
	statusInstanceEdgeCypher:           {params: map[string]statusParamKind{"ids": statusParamStringSlice}},
	statusInstancePropertyCypher:       {params: map[string]statusParamKind{"ids": statusParamStringSlice}},
	statusTwinCypher:                   {params: map[string]statusParamKind{"twin_ids": statusParamStringSlice}},
	statusRelationshipsCypher:          {params: map[string]statusParamKind{"ids": statusParamStringSlice}},
}

// checkStatusRequest enforces the status allowlist. It runs before
// any session is opened, so a refused request never reaches the
// driver. Statement text is never echoed in the refusal.
func checkStatusRequest(cypher string, params map[string]any, single bool) error {
	shape, ok := statusAllowlist[cypher]
	if !ok || shape.single != single {
		return ErrStatusStatementNotAllowed
	}
	if len(params) != len(shape.params) {
		return ErrStatusParamsNotAllowed
	}
	for key, kind := range shape.params {
		value, ok := params[key]
		if !ok || !statusParamOK(kind, value) {
			return ErrStatusParamsNotAllowed
		}
	}
	return nil
}

// statusParamOK reports whether value matches kind. Elements of an
// id page are data and judged by type only, as the delta-union id
// is; an empty page is refused because Detect never binds one (an
// empty IN list binds null and silently matches nothing upstream,
// which must fail loudly here).
func statusParamOK(kind statusParamKind, value any) bool {
	switch kind {
	case statusParamString:
		_, ok := value.(string)
		return ok
	case statusParamPageLimit:
		limit, ok := statusPageLimit(value)
		return ok && limit >= 1 && limit <= 501
	case statusParamStringSlice:
		ids, ok := value.([]string)
		return ok && len(ids) >= 1 && len(ids) <= 500
	default:
		return false
	}
}

// statusPageLimit coerces the integer shapes a caller may bind for
// $limit; floats and strings are refused rather than truncated.
func statusPageLimit(value any) (int64, bool) {
	switch v := value.(type) {
	case int:
		return int64(v), true
	case int64:
		return v, true
	case int32:
		return int64(v), true
	default:
		return 0, false
	}
}
