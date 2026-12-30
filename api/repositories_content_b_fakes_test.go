// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
)

// Repositories L4 content-B test fakes (epic #69, repositories
// wave): the hermetic Postgres legs the pinned coreserve
// content, coverage, and stats handlers issue beyond the L3
// arms, dispatched from the shared L1 fake driver
// (api/repositories_pg_fakes_test.go) through queryContentB.
// The L2 queryBranches arms already cover the coverage legs
// the L4 serves issue (file count, language buckets, entity
// distribution, max indexed_at, refs, catalog match, file
// window); the one new arm is the single-file content read.
// An unmatched L4 query fails closed with an error naming its
// fragment, never an empty success, so a missing dispatch
// shows up as a handler 500 on both parity legs instead of a
// silent pass. The graph legs the L4 serves issue — the
// selector match (Run and RunSingle over $repo_selector), the
// repository base row (RunSingle over {id: $repo_id}), and the
// coverage graph-stats read (RunSingle over the REPO_CONTAINS
// cypher, returning file_count/entity_count) — dispatch in the
// L1 graph fake (api/repositories_pg_graph_test.go) on
// SEPARATE arms: the stats cypher matches first so a base-row
// column rename cannot silently satisfy it, and the stats arm
// serves seed-wired counts instead of the identity row.

// errFakeHonorCtx is the failure-injection marker that makes
// the fake honor the query context instead of answering from
// the seed: the serve blocks until the caller's context ends
// and then answers its error. It drives the real route-budget
// paths (the stats 2 s coverage timeout, the client-cancel
// 499s) with genuine context errors instead of canned error
// values. It must only arm single-target dedicated tests — on
// a live context the serve blocks forever.
var errFakeHonorCtx = errors.New("repositories content fake: honor request context")

// queryContentB dispatches one pin SQL string from the L4
// content-B legs to its canned rows. It reports handled=false
// for every non-L4 query so the L1/L2/L3 switches keep their
// shape. The GetFile fragment ("AND relative_path = $2",
// equality on the path) is mutually exclusive with the L3
// pushed-down arms ("language = ANY($2::text[])" and
// "relative_path LIKE $2 ESCAPE") and the fallback list arm
// ("ORDER BY relative_path", which the single-file read never
// carries); the still-green L1/L2/L3 suites verify the
// exclusivity on every run.
func (s *repositoriesPGSeed) queryContentB(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	if strings.Contains(query, "AND relative_path = $2") {
		return s.getFileContent(args)
	}
	return nil, nil, false, nil
}

// getFileContent emulates the pin's single-file content read: the exact
// (repo, path) row with its content bytes, in ListStatement column order
// plus the trailing indexed_at the read selects since #941 (served nil:
// these suites pin content bytes, not freshness age).
// No match returns zero rows, so the pin's QueryRow scan
// reports sql.ErrNoRows and the handler answers its 404, not
// an empty 200.
func (s *repositoriesPGSeed) getFileContent(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type", "indexed_at"}
	repo := fakeArgString(args, 0)
	path := fakeArgString(args, 1)
	for _, row := range s.files[repo] {
		if p, _ := row[1].(string); p == path {
			return cols, toDriverRows([][]any{append(append([]any(nil), row...), nil)}), true, nil
		}
	}
	return cols, nil, true, nil
}

// honorCtxErr reports whether the query's failure-injection
// entry asks the fake to honor the context (see
// errFakeHonorCtx). The caller blocks on ctx and answers its
// error, so the pin maps the genuine context failure.
func honorCtxErr(ctx context.Context, query string, seed *repositoriesPGSeed) bool {
	for _, frag := range repositoriesFakeFailOrder {
		if err, ok := seed.fail[frag]; ok && err == errFakeHonorCtx && strings.Contains(query, frag) {
			return true
		}
	}
	return false
}
