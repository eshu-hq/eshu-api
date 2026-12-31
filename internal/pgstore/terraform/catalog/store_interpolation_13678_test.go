// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"context"
	"strings"
	"testing"
)

// TestReaderExcludesInterpolatedNormalizedSourcesAndSanitizesPins13678 pins
// #13678 on the eshu-api reader surface while preserving the #13585 contract:
//   - Every module read path excludes rows whose normalized_source carries raw
//     ${...} HCL interpolation tokens (`d.normalized_source NOT LIKE '%${%'`).
//   - Queries MUST NOT filter out rows solely because raw d.source or
//     d.raw_version carries an interpolated ?ref=${...} pin (real module
//     consumers stay visible and counted).
//   - Ungrouped and source_version grouped projections sanitize historical
//     interpolated ?ref=${...} pins so raw ${...} never leaks to API callers.
func TestReaderExcludesInterpolatedNormalizedSourcesAndSanitizesPins13678(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	q := &recordingQueryer{}
	reader := NewReader(q)

	for _, gb := range []string{GroupByNone, GroupBySource, GroupBySourceVersion, GroupByRepo} {
		if _, err := reader.ListModules(ctx, ModuleFilter{
			SourceKind: ModuleSourceKindGit,
			GroupBy:    gb,
		}); err != nil {
			t.Fatalf("ListModules(group_by=%s): %v", gb, err)
		}
	}
	if _, err := reader.ListModules(ctx, ModuleFilter{
		Source:  "github.com/acme/infra-module",
		GroupBy: GroupByNone,
	}); err != nil {
		t.Fatalf("ListModules(selective source): %v", err)
	}
	if _, err := reader.CountExcludedModules(ctx, ModuleFilter{
		SourceKind:    ModuleSourceKindGit,
		VersionBounds: []int{2},
	}); err != nil {
		t.Fatalf("CountExcludedModules(): %v", err)
	}
	if _, err := reader.ListModuleConsumerCounts(ctx, []string{"github.com/acme/infra-module"}, ModuleFilter{}); err != nil {
		t.Fatalf("ListModuleConsumerCounts(): %v", err)
	}

	if len(q.queries) != 7 {
		t.Fatalf("query count = %d, want 7", len(q.queries))
	}
	for _, rq := range q.queries {
		if !strings.Contains(rq.query, "d.normalized_source NOT LIKE '%${%' AND d.normalized_source NOT LIKE '%{{%'") {
			t.Fatalf("query %s missing normalized_source interpolation filter:\n%s", rq.summary, rq.query)
		}
		if strings.Contains(rq.query, "d.source NOT LIKE") || strings.Contains(rq.query, "d.raw_version NOT LIKE") {
			t.Fatalf("query %s must not drop real ?ref=${...} module consumers in WHERE:\n%s", rq.summary, rq.query)
		}
	}

	// Ungrouped reads (both plain and selective CTE) sanitize source and raw_version.
	for _, idx := range []int{0, 4} {
		rq := q.queries[idx]
		if !strings.Contains(rq.query, sanitizedModuleSourceSQL) || !strings.Contains(rq.query, sanitizedRawVersionSQL) {
			t.Fatalf("ungrouped query %s missing read-time pin sanitization:\n%s", rq.summary, rq.query)
		}
	}

	// Grouped by source_version sanitizes raw_version in SELECT, GROUP BY, and ORDER BY.
	sv := q.queries[2]
	if count := strings.Count(sv.query, sanitizedRawVersionSQL); count < 3 {
		t.Fatalf("source_version query %s sanitizedRawVersionSQL count = %d, want >= 3 (SELECT, GROUP BY, ORDER BY):\n%s", sv.summary, count, sv.query)
	}
}
