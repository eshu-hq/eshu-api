// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L1 PG graph fake: the dispatching
// graphread.SessionFactory behind the hermetic library mux (see
// api/repositories_pg_fakes_test.go for the PG fake and
// api/repositories_pg_seed_test.go for the canned worlds).

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// repositoriesFakeGraph is a graphread.SessionFactory dispatching
// canned repository rows per cypher shape: the total count, the
// bounded page window with the caller's name filter, selector
// resolution, and the base-cypher repository ref.
type repositoriesFakeGraph struct {
	mu    sync.Mutex
	repos []map[string]any
	stmts []string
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

func (s *repositoriesFakeGraphSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.stmts = append(s.f.stmts, cypher)
	switch {
	case strings.Contains(cypher, "count(r) AS total"):
		return []map[string]any{{"total": int64(countRepositories(s.f.repos, params))}}, nil
	case strings.Contains(cypher, "$repo_selector"):
		return matchRepositoriesBySelector(s.f.repos, stringParam(params, "repo_selector")), nil
	case strings.Contains(cypher, "{id: $repo_id}"):
		if row := repoByID(s.f.repos, stringParam(params, "repo_id")); row != nil {
			return []map[string]any{row}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "SKIP $offset"):
		return pageRepositories(s.f.repos, params), nil
	default:
		return nil, nil
	}
}

func (s *repositoriesFakeGraphSession) RunSingle(_ context.Context, cypher string, params map[string]any, _ time.Duration) (map[string]any, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.stmts = append(s.f.stmts, cypher)
	switch {
	case strings.Contains(cypher, "count(r) AS total"):
		return map[string]any{"total": int64(countRepositories(s.f.repos, params))}, nil
	case strings.Contains(cypher, "$repo_selector"):
		matches := matchRepositoriesBySelector(s.f.repos, stringParam(params, "repo_selector"))
		if len(matches) == 1 {
			return map[string]any{"id": stringVal(matches[0], "id")}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "{id: $repo_id}"):
		return repoByID(s.f.repos, stringParam(params, "repo_id")), nil
	default:
		return nil, nil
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

func repoByID(repos []map[string]any, id string) map[string]any {
	for _, repo := range repos {
		if stringVal(repo, "id") == id {
			return repo
		}
	}
	return nil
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
