// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Repositories L6 per-read degradation matrix (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L6): each serving sub-read failing independently
// answers its exact degraded vocabulary (or its fixed fatal
// shape) with partial payload bytes byte-identical ON vs
// standalone vs OFF-forward. The table names the failing
// read, the injected fragment (PG fail map or graph fail
// map), the serving target, and the exact expected outcome.
//
// The coverage row triples the verdict split
// (writeCoverageVerdict/failure.go:113, traced): a plain
// content error degrades to the 200 with the fixed
// last_error vocabulary; a verdict-classified error answers
// its graph shape (503/504); a client cancel answers 499
// (pinned in the zero suite, like L5).

// storyPartialReasons extracts the partial_reasons set from
// one story body for exact-vocabulary assertions.
func storyPartialReasons(t *testing.T, body string) []string {
	t.Helper()
	const prefix = `"partial_reasons":[`
	start := strings.Index(body, prefix)
	if start < 0 {
		t.Fatalf("story body lacks partial_reasons: %.300q", body)
	}
	rest := body[start+len(prefix):]
	end := strings.Index(rest, "]")
	if end < 0 {
		t.Fatalf("story partial_reasons unterminated: %.300q", body)
	}
	inner := strings.TrimSpace(rest[:end])
	if inner == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(inner, ",") {
		out = append(out, strings.Trim(strings.TrimSpace(part), `"`))
	}
	return out
}

// storyVerdictError bridges a verdict classification into a
// planted failure the way the production graph runner does:
// CoreGraphError.Is matches the pin's sentinels by exact
// public text, so an error carrying the same text classifies
// the same way. It proves the verdict branch of
// writeCoverageVerdict maps to its 503/504 shape through the
// real pin code; production graph timeouts arrive through
// the identical text bridge.
type storyVerdictError struct{ text string }

func (e storyVerdictError) Error() string { return e.text }

func (e storyVerdictError) Is(target error) bool {
	if target == nil {
		return false
	}
	return target.Error() == e.text
}

// repositoriesStoryDegradeRow is one matrix row: the failing
// sub-read, its injection, and the exact expected outcome on
// all three legs.
type repositoriesStoryDegradeRow struct {
	name string
	// target is the serving target; pgFail arms the PG fail
	// map, graphFail the graph fail map (never both on one
	// row). pgErr/graphErr override the planted error for
	// the verdict rows.
	target    string
	pgFail    string
	pgErr     error
	graphFail string
	graphErr  error
	status    int
	// reasons is the exact partial_reasons set on the 200s;
	// fatal rows carry no reasons.
	reasons []string
	// present lists body markers that must survive the
	// degradation; absent lists markers that must be gone.
	present []string
	absent  []string
}

// repositoriesStoryDegradeRows is the L6 matrix. Fragments
// are chosen for isolation: each matches only the serving
// read it names (verified by the dispatch test's per-serve
// statement lists).
var repositoriesStoryDegradeRows = []repositoriesStoryDegradeRow{
	{
		name: "coverage content", target: "/api/v0/repositories/repo-current/story",
		pgFail: "FROM repository_content_coverage_summaries", status: http.StatusOK,
		reasons: []string{"content_store_coverage_error"},
		present: []string{`"last_error":"content store coverage read failed"`, `"status":"unavailable"`},
	},
	{
		name: "coverage verdict deadline", target: "/api/v0/repositories/repo-current/story",
		pgFail: "FROM repository_content_coverage_summaries", pgErr: storyVerdictError{text: "graph query exceeded its deadline"},
		status:  http.StatusGatewayTimeout,
		present: []string{`"detail":"graph query exceeded its deadline"`, `"error":"Gateway Timeout"`},
	},
	{
		name: "coverage verdict unavailable", target: "/api/v0/repositories/repo-current/story",
		pgFail: "FROM repository_content_coverage_summaries", pgErr: storyVerdictError{text: "graph temporarily unavailable; retry after graph health is restored"},
		status:  http.StatusServiceUnavailable,
		present: []string{`"detail":"graph temporarily unavailable; retry after graph health is restored"`, `"error":"Service Unavailable"`},
	},
	{
		name: "lookup", target: "/api/v0/repositories/repo-current/story",
		graphFail: "r.id as id, r.name as name", status: http.StatusInternalServerError,
		present: []string{"repository story lookup failed"},
	},
	{
		name: "graph summary", target: "/api/v0/repositories/repo-notselected/story",
		graphFail: "AS workload_name", status: http.StatusInternalServerError,
		present: []string{"repository story graph summary query failed"},
	},
	{
		// The planted error wraps the context deadline so the
		// dest QueryRunner classifies it as the deadline
		// verdict (classifyCore), exactly like a production
		// graph timeout; the pin then answers its 504 shape.
		name: "summary deadline", target: "/api/v0/repositories/repo-notselected/story",
		graphFail: "AS workload_name",
		graphErr:  fmt.Errorf("repositories-l6-forced-graph-failure: %w", context.DeadlineExceeded),
		status:    http.StatusGatewayTimeout,
		present:   []string{`"detail":"graph query exceeded its deadline"`, `"error":"Gateway Timeout"`},
	},
	{
		name: "semantic entities", target: "/api/v0/repositories/repo-current/story",
		pgFail: "ORDER BY relative_path, start_line", status: http.StatusInternalServerError,
		present: []string{"repository story semantic overview read failed"},
	},
	{
		name: "narrative files", target: "/api/v0/repositories/repo-current/story",
		pgFail: "AND relative_path = $2", status: http.StatusInternalServerError,
		present: []string{"repository story narrative file read failed"},
	},
	{
		name: "deployment evidence", target: "/api/v0/repositories/repo-current/story",
		pgFail: "WITH scoped_relationships", status: http.StatusInternalServerError,
		present: []string{"repository story deployment evidence read failed"},
	},
	{
		name: "ci/cd evidence", target: "/api/v0/repositories/repo-current/story",
		pgFail: "->>'run_id'", status: http.StatusInternalServerError,
		present: []string{"repository story ci/cd evidence read failed"},
	},
	{
		name: "target documentation", target: "/api/v0/repositories/repo-current/story",
		pgFail: "documentation_finding", status: http.StatusInternalServerError,
		present: []string{"repository story target documentation read failed"},
	},
	{
		name: "target support", target: "/api/v0/repositories/repo-current/story",
		pgFail: "work_item.external_link", status: http.StatusInternalServerError,
		present: []string{"repository story target support read failed"},
	},
	{
		name: "selector catalog", target: "/api/v0/repositories/payments/story",
		pgFail: "local_path' = $1", status: http.StatusInternalServerError,
		present: []string{"repository selector lookup failed"},
	},
	{
		name: "infrastructure content", target: "/api/v0/repositories/repo-current/story",
		pgFail: "entity_type = ANY($2::text[])", status: http.StatusOK,
		reasons: nil,
		// The failed type read falls back to the empty
		// graph world, so the overview serves without the
		// content-derived families (which live on in the
		// unaffected semantic panel).
		present: []string{`"infrastructure_overview"`},
		absent:  []string{`"families"`},
	},
	{
		name: "infrastructure graph", target: "/api/v0/repositories/repo-billing/story",
		graphFail: "CONTAINS]->(infra)", status: http.StatusOK,
		reasons: []string{"infrastructure_read_degraded"},
	},
	{
		name: "relationships", target: "/api/v0/repositories/repo-current/story",
		graphFail: "RETURN type(rel) AS type, target.name AS target_name", status: http.StatusOK,
		reasons: []string{"relationships_read_degraded"},
		// The failed traversal empties the overview, so the
		// section and its story fragment vanish with it.
		absent: []string{`"relationship_overview"`, `"target_name"`},
	},
	{
		name: "deployment evidence graph", target: "/api/v0/repositories/repo-billing/story",
		graphFail: "HAS_DEPLOYMENT_EVIDENCE]->(artifact", status: http.StatusInternalServerError,
		present: []string{"repository story deployment evidence read failed"},
	},
	{
		name: "related sources", target: "/api/v0/repositories/repo-current/story",
		graphFail: "related.id AS repo_id", status: http.StatusOK,
		reasons: []string{"deployment_artifacts_read_degraded"},
	},
	{
		name: "cold read model", target: "/api/v0/repositories/repo-current/story",
		pgFail: "source_key = $1", status: http.StatusOK,
		reasons: nil,
		// The scope lookup fails so the summary reads nil:
		// the graph fallbacks serve the same workload names
		// and the platform types the warm read model cannot
		// name.
		present: []string{`"workloads":["api","web"]`, `"platform-1"`, `"platform-2"`},
	},
}

// TestRepositoriesStoryDegradationParity runs every matrix
// row across all three legs: the injected failure answers
// its exact vocabulary with partial payload bytes
// byte-identical ON vs standalone vs OFF-forward.
func TestRepositoriesStoryDegradationParity(t *testing.T) {
	t.Parallel()
	for _, row := range repositoriesStoryDegradeRows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesStorySeed()
			if row.pgFail != "" {
				err := row.pgErr
				if err == nil {
					err = errors.New("repositories-l6-forced-read-failure")
				}
				seed.fail = map[string]error{row.pgFail: err}
			}
			fake := repositoriesStoryGraph(t, seed)
			if row.graphFail != "" {
				err := row.graphErr
				if err == nil {
					err = errors.New("repositories-l6-forced-graph-failure")
				}
				fake.fail = map[string]error{row.graphFail: err}
			}
			library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
			runRepositoriesStoryDifferential(t, "repositories-story-degrade/"+row.name,
				[]repositoriesParityInput{{row.name, row.target, ""}}, library)

			got := serveRepositoriesIdentical(library, row.target, "")
			if got.Code != row.status {
				t.Fatalf("%s = %d %q, want the handler %d", row.name, got.Code, got.Body.String(), row.status)
			}
			if row.status == http.StatusOK {
				reasons := storyPartialReasons(t, got.Body.String())
				if len(reasons) != len(row.reasons) {
					t.Fatalf("%s reasons = %q, want exactly %q: %.600q", row.name, reasons, row.reasons, got.Body.String())
				}
				for i, want := range row.reasons {
					if reasons[i] != want {
						t.Fatalf("%s reasons = %q, want exactly %q: %.600q", row.name, reasons, row.reasons, got.Body.String())
					}
				}
			}
			for _, want := range row.present {
				if !strings.Contains(got.Body.String(), want) {
					t.Errorf("%s lacks %s: %.600q", row.name, want, got.Body.String())
				}
			}
			for _, want := range row.absent {
				if strings.Contains(got.Body.String(), want) {
					t.Errorf("%s still carries %s: %.600q", row.name, want, got.Body.String())
				}
			}
			for _, leaked := range []string{"repositories-l6-forced", "127.0.0.1", "dial", "connect"} {
				if strings.Contains(got.Body.String(), leaked) {
					t.Errorf("%s body leaks backend text %q: %.400q", row.name, leaked, got.Body.String())
				}
			}
		})
	}
}
