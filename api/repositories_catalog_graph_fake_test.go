// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Catalog local compute graph test fake (epic #69, issue #198):
// hermetic graphread.SessionFactory dispatching all 9 catalog Cypher
// shapes and failing closed on any unrecognized statement.

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// catalogWorkloadSeed is one canned graph workload and its bound
// enrichment rows.
type catalogWorkloadSeed struct {
	id            string
	name          string
	kind          string
	repoID        string
	repoName      string
	instanceCount int64
	instanceEnvs  []any
	evidenceEnvs  []string
	siblings      [][2]string // (sibling_id, sibling_repo_id)
}

// catalogFakeGraph implements graphread.SessionFactory for all 9
// catalog Cypher shapes and fails closed on any unrecognized query.
type catalogFakeGraph struct {
	mu                sync.Mutex
	repos             []map[string]any
	edges             [][2]string
	edgeCountOverride int64 // <0 uses len(edges); >=0 overrides probe count
	workloads         []catalogWorkloadSeed
	fail              map[string]error
	stmts             []string
}

func (f *catalogFakeGraph) NewReadSession(context.Context) graphread.Session {
	return &catalogFakeGraphSession{f: f}
}

func (f *catalogFakeGraph) Close(context.Context) error { return nil }

func (f *catalogFakeGraph) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.stmts)
}

type catalogFakeGraphSession struct {
	f *catalogFakeGraph
}

func (s *catalogFakeGraphSession) Close(context.Context) error { return nil }

func (s *catalogFakeGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.stmts = append(s.f.stmts, cypher)
	for frag, err := range s.f.fail {
		if err != nil && strings.Contains(cypher, frag) {
			return nil, err
		}
	}
	switch {
	case strings.Contains(cypher, "MATCH (r:Repository)") && strings.Contains(cypher, "ORDER BY r.name, r.id"):
		return catalogSliceRows(s.f.repos, intParam(params, "limit")), nil
	case strings.Contains(cypher, "edge_count"):
		count := int64(len(s.f.edges))
		if s.f.edgeCountOverride >= 0 {
			count = s.f.edgeCountOverride
		}
		return []map[string]any{{"edge_count": count}}, nil
	case strings.Contains(cypher, "target_count"):
		return dependencyGroupSizeRows(s.f.edges), nil
	case strings.Contains(cypher, "target_ids"):
		return groupedDependencyRows(s.f.edges, intParam(params, "group_limit")), nil
	case strings.Contains(cypher, "MATCH (w:Workload)") && strings.Contains(cypher, "coalesce(w.kind, 'workload')"):
		return s.f.workloadBaseRows(intParam(params, "limit")), nil
	case strings.Contains(cypher, "repo.id AS repo_id"):
		return s.f.workloadRepoRows(catalogIDSet(params)), nil
	case strings.Contains(cypher, "INSTANCE_OF"):
		return s.f.workloadInstanceRows(catalogIDSet(params)), nil
	case strings.Contains(cypher, "TARGETS_ENVIRONMENT"):
		return s.f.workloadEvidenceEnvRows(catalogIDSet(params)), nil
	case strings.Contains(cypher, "SAME_NAME"):
		return s.f.workloadSiblingRows(catalogIDSet(params)), nil
	default:
		return nil, fmt.Errorf("catalog graph fake: no canned response for cypher %.120q", cypher)
	}
}

func (s *catalogFakeGraphSession) RunSingle(_ context.Context, cypher string, _ map[string]any, _ time.Duration) (map[string]any, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.stmts = append(s.f.stmts, cypher)
	return nil, fmt.Errorf("catalog graph fake: unexpected RunSingle for cypher %.120q", cypher)
}

func catalogSliceRows(rows []map[string]any, limit int) []map[string]any {
	ordered := append([]map[string]any(nil), rows...)
	sort.SliceStable(ordered, func(i, j int) bool {
		ni, nj := stringVal(ordered[i], "name"), stringVal(ordered[j], "name")
		if ni != nj {
			return ni < nj
		}
		return stringVal(ordered[i], "id") < stringVal(ordered[j], "id")
	})
	if limit > 0 && len(ordered) > limit {
		ordered = ordered[:limit]
	}
	return ordered
}

func catalogIDSet(params map[string]any) map[string]bool {
	out := map[string]bool{}
	switch ids := params["ids"].(type) {
	case []string:
		for _, id := range ids {
			out[id] = true
		}
	case []any:
		for _, item := range ids {
			if id, ok := item.(string); ok {
				out[id] = true
			}
		}
	}
	return out
}

func (f *catalogFakeGraph) workloadBaseRows(limit int) []map[string]any {
	sorted := slices.Clone(f.workloads)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].name != sorted[j].name {
			return sorted[i].name < sorted[j].name
		}
		return sorted[i].id < sorted[j].id
	})
	if limit > 0 && len(sorted) > limit {
		sorted = sorted[:limit]
	}
	out := make([]map[string]any, 0, len(sorted))
	for _, w := range sorted {
		kind := w.kind
		if kind == "" {
			kind = "workload"
		}
		out = append(out, map[string]any{"id": w.id, "name": w.name, "kind": kind})
	}
	return out
}

func (f *catalogFakeGraph) workloadRepoRows(ids map[string]bool) []map[string]any {
	var out []map[string]any
	for _, w := range f.workloads {
		if !ids[w.id] || w.repoID == "" {
			continue
		}
		out = append(out, map[string]any{"id": w.id, "repo_id": w.repoID, "repo_name": w.repoName})
	}
	sort.Slice(out, func(i, j int) bool { return stringVal(out[i], "id") < stringVal(out[j], "id") })
	return out
}

func (f *catalogFakeGraph) workloadInstanceRows(ids map[string]bool) []map[string]any {
	var out []map[string]any
	for _, w := range f.workloads {
		if !ids[w.id] || w.instanceCount == 0 {
			continue
		}
		out = append(out, map[string]any{"id": w.id, "instance_count": w.instanceCount, "environments": w.instanceEnvs})
	}
	sort.Slice(out, func(i, j int) bool { return stringVal(out[i], "id") < stringVal(out[j], "id") })
	return out
}

func (f *catalogFakeGraph) workloadEvidenceEnvRows(ids map[string]bool) []map[string]any {
	var out []map[string]any
	for _, w := range f.workloads {
		if !ids[w.id] {
			continue
		}
		for _, env := range w.evidenceEnvs {
			out = append(out, map[string]any{"id": w.id, "environment": env})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if stringVal(out[i], "id") != stringVal(out[j], "id") {
			return stringVal(out[i], "id") < stringVal(out[j], "id")
		}
		return stringVal(out[i], "environment") < stringVal(out[j], "environment")
	})
	return out
}

func (f *catalogFakeGraph) workloadSiblingRows(ids map[string]bool) []map[string]any {
	var out []map[string]any
	for _, w := range f.workloads {
		if !ids[w.id] {
			continue
		}
		for _, sib := range w.siblings {
			out = append(out, map[string]any{"id": w.id, "sibling_id": sib[0], "sibling_repo_id": sib[1]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if stringVal(out[i], "id") != stringVal(out[j], "id") {
			return stringVal(out[i], "id") < stringVal(out[j], "id")
		}
		return stringVal(out[i], "sibling_id") < stringVal(out[j], "sibling_id")
	})
	return out
}
