// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"errors"
	"sort"
	"testing"
)

// reviewedStatusStatements is the reviewed, pinned text of the nine
// status statements (parent internal/query/status.go,
// status_hosted_readiness.go, status_index_retirement.go,
// status_graph_totals.go (#931), and internal/graph/legacy/workload/cypher.go
// at coreserve v0.8.2). The
// implementation's allowlist keys alias no constant — the handlers
// build them internally — so these literals are the census, and a pin
// change upstream must fail here and be re-reviewed in the census.
var reviewedStatusStatements = map[string]bool{ // statement text -> RunSingle
	"MATCH (r:Repository) RETURN count(r) as count":          true,
	"MATCH (n) RETURN count(n) AS node_count":                true,
	"MATCH ()-[r]->() RETURN count(r) AS relationship_count": true,
	"MATCH (w:Workload)\nWHERE 'workload:' + w.name = w.id AND w.generation_id IS NULL AND w.id > $after\nRETURN w.id AS id, w.name AS name, w.repo_id AS repo_id\nORDER BY w.id\nLIMIT $limit": false,
	"MATCH (i:WorkloadInstance)-[r:INSTANCE_OF]->(w:Workload)\nWHERE w.id IN $ids\nRETURN DISTINCT w.id AS id":                                                                                  false,
	"MATCH (i:WorkloadInstance)\nWHERE i.workload_id IN $ids\nRETURN DISTINCT i.workload_id AS id":                                                                                              false,
	"MATCH (rp:Repository)-[d:DEFINES]->(t:Workload)\nWHERE t.id IN $twin_ids AND t.generation_id IS NOT NULL\nRETURN t.id AS id, rp.id AS repo_id":                                             false,
	"MATCH (w:Workload)-[r]-(o)\nWHERE w.id IN $ids\nRETURN w.id AS id, type(r) AS type, startNode(r) = w AS outgoing, o.id AS other_id, labels(o) AS other_labels":                             false,
	"MATCH (r:Repository)\nRETURN r.evidence_source AS src, count(*) AS count":                                                                                                                  false,
}

// refusedStatusStatements are Cypher texts from the same pinned
// packages that the shared-key status lane must never serve: the
// scoped index count (unreachable under AllScopes, built with
// GraphWhereClause("r")), the Detect by-IDs statement (retirement
// dry-run only), and the legacy-workload delete write.
var refusedStatusStatements = []string{
	"MATCH (r:Repository) WHERE (r.id IN $allowed_repository_ids OR r.id IN $allowed_scope_ids) RETURN count(r) AS count",
	"MATCH (w:Workload)\nWHERE w.id IN $ids AND 'workload:' + w.name = w.id AND w.generation_id IS NULL\nRETURN w.id AS id, w.name AS name, w.repo_id AS repo_id\nORDER BY w.id",
	"MATCH (w:Workload)\nWHERE w.id IN $ids\nSET w.__eshu_retire_lock = true\nREMOVE w.__eshu_retire_lock\nWITH w\n",
	"MATCH (r:Repository) RETURN count(r) AS count", // capital AS: not H1
	"MATCH (r:Repository) RETURN count(r) as count ",
	"MATCH (n) RETURN n",
	"CREATE (n:Probe) RETURN n",
}

// goodStatusParams returns one accepted parameter map per allowlisted
// statement, shaped as the pinned handlers bind them.
func goodStatusParams(stmt string) map[string]any {
	switch stmt {
	case StatusRepositoryCountCypher, statusGraphNodeCountCypher, statusGraphRelationshipCountCypher, statusCountByStateCypher:
		return nil
	case statusCandidatePageCypher:
		return map[string]any{"after": "", "limit": 501}
	case statusTwinCypher:
		return map[string]any{"twin_ids": []string{"workload:repo-1:api"}}
	default:
		return map[string]any{"ids": []string{"workload:api"}}
	}
}

// TestStatusAllowlistIsTheReviewedCensus pins the allowlist to exactly
// the nine reviewed statement texts and their Run/RunSingle side.
func TestStatusAllowlistIsTheReviewedCensus(t *testing.T) {
	t.Parallel()

	if len(statusAllowlist) != len(reviewedStatusStatements) {
		t.Fatalf("allowlist has %d statements, want %d", len(statusAllowlist), len(reviewedStatusStatements))
	}
	var got []string
	for stmt, shape := range statusAllowlist {
		got = append(got, stmt)
		single, ok := reviewedStatusStatements[stmt]
		if !ok {
			t.Fatalf("allowlist carries unreviewed statement %q", stmt)
		}
		if shape.single != single {
			t.Fatalf("statement %q single=%v, want %v", stmt, shape.single, single)
		}
		if findings := cypherWriteFindings(stmt); len(findings) != 0 {
			t.Fatalf("allowlisted statement %q carries write constructs %v", stmt, findings)
		}
	}
	sort.Strings(got)
	if StatusRepositoryCountCypher != "MATCH (r:Repository) RETURN count(r) as count" {
		t.Fatalf("StatusRepositoryCountCypher = %q", StatusRepositoryCountCypher)
	}
}

// TestCheckStatusRequestAcceptsCensusShapes accepts every statement
// with the parameters its pinned call site binds, through its pinned
// method only.
func TestCheckStatusRequestAcceptsCensusShapes(t *testing.T) {
	t.Parallel()

	for stmt, single := range reviewedStatusStatements {
		if err := checkStatusRequest(stmt, goodStatusParams(stmt), single); err != nil {
			t.Errorf("checkStatusRequest(%q, single=%v) = %v, want accepted", stmt, single, err)
		}
		if err := checkStatusRequest(stmt, goodStatusParams(stmt), !single); !errors.Is(err, ErrStatusStatementNotAllowed) {
			t.Errorf("checkStatusRequest(%q, single=%v) = %v, want ErrStatusStatementNotAllowed (method is part of the allowlist)", stmt, !single, err)
		}
	}
	// Empty map is the no-bind shape too.
	if err := checkStatusRequest(StatusRepositoryCountCypher, map[string]any{}, true); err != nil {
		t.Errorf("empty params refused: %v", err)
	}
	// int64 limit (driver integer) and 500-id pages are in shape.
	if err := checkStatusRequest(statusCandidatePageCypher, map[string]any{"after": "workload:z", "limit": int64(2)}, false); err != nil {
		t.Errorf("int64 limit refused: %v", err)
	}
	ids := make([]string, 500)
	for i := range ids {
		ids[i] = "workload:x"
	}
	if err := checkStatusRequest(statusInstanceEdgeCypher, map[string]any{"ids": ids}, false); err != nil {
		t.Errorf("500-id page refused: %v", err)
	}
}

// TestCheckStatusRequestRefuses pins the refused census neighbors and
// every malformed parameter shape.
func TestCheckStatusRequestRefuses(t *testing.T) {
	t.Parallel()

	for _, stmt := range refusedStatusStatements {
		for _, single := range []bool{false, true} {
			if err := checkStatusRequest(stmt, nil, single); !errors.Is(err, ErrStatusStatementNotAllowed) {
				t.Errorf("checkStatusRequest(%q, single=%v) = %v, want ErrStatusStatementNotAllowed", stmt, single, err)
			}
		}
	}

	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = "x"
	}
	bad := []struct {
		stmt   string
		params map[string]any
		single bool
	}{
		{StatusRepositoryCountCypher, map[string]any{"x": 1}, true},
		{statusGraphNodeCountCypher, map[string]any{"x": 1}, true},
		{statusGraphRelationshipCountCypher, map[string]any{"x": 1}, true},
		{statusCountByStateCypher, map[string]any{"ids": []string{"a"}}, false},
		{statusCandidatePageCypher, nil, false},
		{statusCandidatePageCypher, map[string]any{"after": ""}, false},
		{statusCandidatePageCypher, map[string]any{"after": 7, "limit": 10}, false},
		{statusCandidatePageCypher, map[string]any{"after": "", "limit": 0}, false},
		{statusCandidatePageCypher, map[string]any{"after": "", "limit": 502}, false},
		{statusCandidatePageCypher, map[string]any{"after": "", "limit": -1}, false},
		{statusCandidatePageCypher, map[string]any{"after": "", "limit": 1.5}, false},
		{statusCandidatePageCypher, map[string]any{"after": "", "limit": "10"}, false},
		{statusCandidatePageCypher, map[string]any{"after": "", "limit": 10, "extra": 1}, false},
		{statusInstanceEdgeCypher, nil, false},
		{statusInstanceEdgeCypher, map[string]any{"ids": nil}, false},
		{statusInstanceEdgeCypher, map[string]any{"ids": []string{}}, false},
		{statusInstanceEdgeCypher, map[string]any{"ids": tooMany}, false},
		{statusInstanceEdgeCypher, map[string]any{"ids": []any{"a"}}, false},
		{statusInstanceEdgeCypher, map[string]any{"ids": "a"}, false},
		{statusInstanceEdgeCypher, map[string]any{"ids": []string{"a"}, "twin_ids": []string{"b"}}, false},
		{statusTwinCypher, map[string]any{"ids": []string{"a"}}, false},
		{statusTwinCypher, map[string]any{"twin_ids": []string{}}, false},
		{statusRelationshipsCypher, map[string]any{"allowed_repository_ids": []string{"a"}}, false},
	}
	for _, tc := range bad {
		if err := checkStatusRequest(tc.stmt, tc.params, tc.single); !errors.Is(err, ErrStatusParamsNotAllowed) {
			t.Errorf("checkStatusRequest(%q, %v) = %v, want ErrStatusParamsNotAllowed", tc.stmt, tc.params, err)
		}
	}
}
