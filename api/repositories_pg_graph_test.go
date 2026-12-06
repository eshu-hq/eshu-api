// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L1 PG graph fake: the dispatching
// graphread.SessionFactory behind the hermetic library mux (see
// api/repositories_pg_fakes_test.go for the PG fake and
// api/repositories_pg_seed_test.go for the canned worlds).

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// repositoriesFakeGraph is a graphread.SessionFactory dispatching
// canned repository rows per cypher shape: the total count, the
// bounded page window with the caller's name filter, selector
// resolution, the base-cypher repository ref, the coverage
// graph-stats read (the REPO_CONTAINS optional-match cypher
// returning file_count/entity_count — a SEPARATE arm from the
// base row, which shares only the {id: $repo_id} parameter),
// and the three DEPENDS_ON dependency-evidence shapes (the
// cardinality probe, the per-source group sizes, and the
// grouped edge read). An unmatched statement fails closed with
// an error naming its head, never an empty success, so a
// missing dispatch shows up as a handler 500 on both parity
// legs instead of a silent pass. The fail map forces matching
// fragments to error for graph-error injection; nil disables
// it.
type repositoriesFakeGraph struct {
	mu    sync.Mutex
	repos []map[string]any
	// edges is the canned DEPENDS_ON world as (source, target)
	// repository ids, backing the three dependency-evidence
	// reads in source order.
	edges [][2]string
	stmts []string
	// fail forces the matching cypher fragment to error, for
	// graph-error injection (a failing base row, selector, or
	// graph-stats read). Nil disables injection.
	fail map[string]error
	// graphCoverage maps a repo id to the (file, entity)
	// counts the coverage graph-stats arm serves, wired from
	// the PG seed by setGraphCoverageFromSeed. The numbers pin
	// the dispatch split only, never a content==graph
	// equivalence claim: the pin reads them from the graph,
	// the fake has no graph rows carrying them.
	graphCoverage map[string][2]int64
	// workloadCounts maps a repo id to the DEFINES workload
	// count the L5 context summary-counts arm serves; absent
	// repos read 0.
	workloadCounts map[string]int64
	// platformCounts maps a repo id to the platform
	// materialization count the L5 context summary-counts arm
	// serves; absent repos read 0.
	platformCounts map[string]int64
	// runtimeDecls maps a repo id to its runtime declaration
	// rows (runtime, declaration_count, resolved_count,
	// lowest_resolved_major) for the L5 context runtime
	// section arm; absent repos read no rows.
	runtimeDecls map[string][][]any
	// endpointCounts maps a repo id to the EXPOSES_ENDPOINT
	// count the L5 context API surface arm serves; absent
	// repos read 0, so the detail read never issues for them.
	endpointCounts map[string]int64
	// apiEndpoints maps a repo id to its endpoint detail rows
	// for the L5 context API surface arm; absent repos read
	// no rows.
	apiEndpoints map[string][]map[string]any
	// storyWorkloads maps a repo id to its workload names for
	// the L6 story graph-fallback string rows; absent repos
	// read no rows (the pin falls back to the base row).
	storyWorkloads map[string][]string
	// storyPlatforms maps a repo id to its platform types for
	// the L6 story graph-fallback string rows; absent repos
	// read no rows.
	storyPlatforms map[string][]string
}

// setGraphCoverageFromSeed wires the coverage graph-stats arm
// from the PG seed: the file count plus the summed entity
// distribution per repo. Repos absent from the map serve the
// pin's no-row shape (unavailable), like the base row.
func (f *repositoriesFakeGraph) setGraphCoverageFromSeed(seed *repositoriesPGSeed) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.graphCoverage = map[string][2]int64{}
	for id, n := range seed.fileCount {
		cur := f.graphCoverage[id]
		cur[0] = n
		f.graphCoverage[id] = cur
	}
	for id, rows := range seed.entityRows {
		var total int64
		for _, row := range rows {
			if n, ok := row[1].(int64); ok {
				total += n
			}
		}
		cur := f.graphCoverage[id]
		cur[1] = total
		f.graphCoverage[id] = cur
	}
}

// failErr reports the injected error when the cypher matches a
// fail fragment.
func (f *repositoriesFakeGraph) failErr(cypher string) error {
	for frag, err := range f.fail {
		if strings.Contains(cypher, frag) {
			return err
		}
	}
	return nil
}

func newRepositoriesFakeGraph(repos []map[string]any) *repositoriesFakeGraph {
	ordered := append([]map[string]any(nil), repos...)
	sort.SliceStable(ordered, func(i, j int) bool {
		ni, nj := stringVal(ordered[i], "name"), stringVal(ordered[j], "name")
		if ni != nj {
			return ni < nj
		}
		return stringVal(ordered[i], "id") < stringVal(ordered[j], "id")
	})
	return &repositoriesFakeGraph{repos: ordered}
}

func stringVal(row map[string]any, key string) string {
	v, _ := row[key].(string)
	return v
}

func (f *repositoriesFakeGraph) NewReadSession(context.Context) graphread.Session {
	return &repositoriesFakeGraphSession{f: f}
}

func (f *repositoriesFakeGraph) Close(context.Context) error { return nil }

// repositoriesFakeGraphSession serves one statement from the
// canned world.
type repositoriesFakeGraphSession struct {
	f *repositoriesFakeGraph
}

func (s *repositoriesFakeGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	err := s.f.failErr(cypher)
	if err == errFakeHonorCtx {
		s.f.mu.Unlock()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer s.f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if rows, handled := s.f.queryStoryGraph(cypher, params); handled {
		return rows, nil
	}
	if rows, handled := s.f.queryContextGraph(cypher, params); handled {
		return rows, nil
	}
	switch {
	case strings.Contains(cypher, "count(r) AS total"):
		return []map[string]any{{"total": int64(countRepositories(s.f.repos, params))}}, nil
	case strings.Contains(cypher, "$repo_selector"):
		return matchRepositoriesBySelector(s.f.repos, stringParam(params, "repo_selector")), nil
	case strings.Contains(cypher, "REPO_CONTAINS"):
		return graphCoverageStatsRows(s.f, stringParam(params, "repo_id")), nil
	case strings.Contains(cypher, "{id: $repo_id}"):
		if row := repoByID(s.f.repos, stringParam(params, "repo_id")); row != nil {
			return []map[string]any{row}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "SKIP $offset"):
		return pageRepositories(s.f.repos, params), nil
	case strings.Contains(cypher, "edge_count"):
		return []map[string]any{{"edge_count": int64(len(s.f.edges))}}, nil
	case strings.Contains(cypher, "target_count"):
		return dependencyGroupSizeRows(s.f.edges), nil
	case strings.Contains(cypher, "target_ids"):
		return groupedDependencyRows(s.f.edges, intParam(params, "group_limit")), nil
	default:
		return nil, fmt.Errorf("repositories graph fake: no canned response for cypher %.120q", cypher)
	}
}

func (s *repositoriesFakeGraphSession) RunSingle(ctx context.Context, cypher string, params map[string]any, _ time.Duration) (map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	err := s.f.failErr(cypher)
	if err == errFakeHonorCtx {
		s.f.mu.Unlock()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer s.f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if rows, handled := s.f.queryStoryGraph(cypher, params); handled {
		if len(rows) == 0 {
			return nil, nil
		}
		return rows[0], nil
	}
	if rows, handled := s.f.queryContextGraph(cypher, params); handled {
		if len(rows) == 0 {
			return nil, nil
		}
		return rows[0], nil
	}
	switch {
	case strings.Contains(cypher, "count(r) AS total"):
		return map[string]any{"total": int64(countRepositories(s.f.repos, params))}, nil
	case strings.Contains(cypher, "$repo_selector"):
		matches := matchRepositoriesBySelector(s.f.repos, stringParam(params, "repo_selector"))
		if len(matches) == 1 {
			return map[string]any{"id": stringVal(matches[0], "id")}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "REPO_CONTAINS"):
		if rows := graphCoverageStatsRows(s.f, stringParam(params, "repo_id")); len(rows) == 1 {
			return rows[0], nil
		}
		return nil, nil
	case strings.Contains(cypher, "{id: $repo_id}"):
		return repoByID(s.f.repos, stringParam(params, "repo_id")), nil
	default:
		return nil, fmt.Errorf("repositories graph fake: no canned response for cypher %.120q", cypher)
	}
}

func (s *repositoriesFakeGraphSession) Close(context.Context) error { return nil }

func stringParam(params map[string]any, key string) string {
	v, _ := params[key].(string)
	return v
}

func intParam(params map[string]any, key string) int {
	switch v := params[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

// matchRepositoriesBySelector emulates the pin's graph
// selector lookup: an exact match on any identity field.
func matchRepositoriesBySelector(repos []map[string]any, selector string) []map[string]any {
	var out []map[string]any
	for _, repo := range repos {
		for _, key := range []string{"id", "name", "path", "local_path", "remote_url", "repo_slug"} {
			if stringVal(repo, key) == selector && selector != "" {
				out = append(out, repo)
				break
			}
		}
	}
	return out
}

// graphCoverageStatsRows answers the pin's coverage
// graph-stats cypher (the REPO_CONTAINS optional-match read
// returning file_count/entity_count) with the seed-wired
// counts. A repo with no wired counts serves the pin's
// no-row shape, never zeros-as-available: the caller must
// wire setGraphCoverageFromSeed first.
func graphCoverageStatsRows(f *repositoriesFakeGraph, id string) []map[string]any {
	counts, ok := f.graphCoverage[id]
	if !ok {
		return nil
	}
	return []map[string]any{{"file_count": counts[0], "entity_count": counts[1]}}
}

func repoByID(repos []map[string]any, id string) map[string]any {
	for _, repo := range repos {
		if stringVal(repo, "id") == id {
			return repo
		}
	}
	return nil
}

// dependencyEdgeTargets groups the canned edges by source repo
// id in source order with sorted target ids, mirroring the
// pin's `ORDER BY source_id` reads.
func dependencyEdgeTargets(edges [][2]string) ([]string, map[string][]any) {
	bySource := map[string][]any{}
	var order []string
	for _, edge := range edges {
		if _, ok := bySource[edge[0]]; !ok {
			order = append(order, edge[0])
		}
		bySource[edge[0]] = append(bySource[edge[0]], edge[1])
	}
	sort.Strings(order)
	for _, source := range order {
		targets := bySource[source]
		sort.Slice(targets, func(i, j int) bool { return targets[i].(string) < targets[j].(string) })
	}
	return order, bySource
}

// groupedDependencyRows answers the grouped DEPENDS_ON read:
// one row per source with its collected target ids, capped at
// the caller's group limit like the pin's LIMIT $group_limit.
// The target list is []any, the way the Bolt driver decodes
// collect(t.id).
func groupedDependencyRows(edges [][2]string, groupLimit int) []map[string]any {
	order, bySource := dependencyEdgeTargets(edges)
	var rows []map[string]any
	for _, source := range order {
		if groupLimit > 0 && len(rows) >= groupLimit {
			break
		}
		rows = append(rows, map[string]any{"source_id": source, "target_ids": bySource[source]})
	}
	return rows
}

// dependencyGroupSizeRows answers the per-source DEPENDS_ON
// group-size read: one row per source with its edge count in
// source order.
func dependencyGroupSizeRows(edges [][2]string) []map[string]any {
	order, bySource := dependencyEdgeTargets(edges)
	var rows []map[string]any
	for _, source := range order {
		rows = append(rows, map[string]any{"source_id": source, "target_count": int64(len(bySource[source]))})
	}
	return rows
}

// countRepositories emulates the bounded COUNT with the
// caller's name filter.
func countRepositories(repos []map[string]any, params map[string]any) int {
	return len(filterRepositoriesByName(repos, stringParam(params, "name_contains")))
}

// pageRepositories emulates the bounded page window: name
// filter, (name, id) order, then the caller's offset and
// limit+1 probe rows.
func pageRepositories(repos []map[string]any, params map[string]any) []map[string]any {
	kept := filterRepositoriesByName(repos, stringParam(params, "name_contains"))
	offset := intParam(params, "offset")
	limit := intParam(params, "limit")
	if offset > len(kept) {
		return nil
	}
	kept = kept[offset:]
	if limit >= 0 && len(kept) > limit+1 {
		kept = kept[:limit+1]
	}
	return kept
}

// TestRepositoriesFakeGraphUnknownCypherFailsClosed pins the
// fail-closed contract the fakes header promises (an unmatched
// query errors, never an empty success): an undispatched
// statement must error in both Run and RunSingle, so a missing
// dispatch shows up as a handler 500 on both parity legs
// instead of a silent pass.
func TestRepositoriesFakeGraphUnknownCypherFailsClosed(t *testing.T) {
	t.Parallel()
	f := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	ctx := context.Background()
	sess := &repositoriesFakeGraphSession{f: f}
	if _, err := sess.Run(ctx, `MATCH (n:Nope) RETURN n`, nil, time.Second); err == nil {
		t.Error("Run: unknown cypher returned nil error, want fail-closed")
	}
	if _, err := sess.RunSingle(ctx, `MATCH (n:Nope) RETURN n`, nil, time.Second); err == nil {
		t.Error("RunSingle: unknown cypher returned nil error, want fail-closed")
	}
}

// TestRepositoriesL1ListDispatchesEveryGraphStatement serves
// the default list page through a caller-held fake and pins
// that every graph statement the serve issues dispatches to a
// canned shape with real rows: the page count, the page
// window, the DEPENDS_ON cardinality probe, and the grouped
// edge read. The is_dependency marker proves the
// dependency-evidence leg is exercised, not silently empty.
func TestRepositoriesL1ListDispatchesEveryGraphStatement(t *testing.T) {
	t.Parallel()
	fake := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	fake.edges = repositoriesSeedGraphEdges()
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, repositoriesL1Seed()), fake)
	rec := serveRepositoriesIdentical(library, "/api/v0/repositories", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	joined := strings.Join(fake.stmts, "\n")
	for _, shape := range []string{"count(r) AS total", "SKIP $offset", "edge_count", "target_ids"} {
		if !strings.Contains(joined, shape) {
			t.Errorf("list serve never issued a %q statement; issued:\n%s", shape, joined)
		}
	}
	t.Logf("list serve issued %d graph statements", len(fake.stmts))
	if !strings.Contains(rec.Body.String(), `"is_dependency":true`) {
		t.Errorf("list body lacks a true is_dependency marker, the dependency leg read no rows: %.500q", rec.Body.String())
	}
}

// filterRepositoriesByName keeps rows whose name or slug
// contains the pre-lowercased substring, mirroring the pin's
// predicate on the fake's side of the seam.
func filterRepositoriesByName(repos []map[string]any, want string) []map[string]any {
	if want == "" {
		return append([]map[string]any(nil), repos...)
	}
	var out []map[string]any
	for _, repo := range repos {
		if strings.Contains(strings.ToLower(stringVal(repo, "name")), want) ||
			strings.Contains(strings.ToLower(stringVal(repo, "repo_slug")), want) {
			out = append(out, repo)
		}
	}
	return out
}
