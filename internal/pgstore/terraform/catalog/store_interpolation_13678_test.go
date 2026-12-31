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
//     ${...} or {{...}} interpolation tokens.
//   - Queries MUST NOT filter out rows solely because raw d.source or
//     d.raw_version carries an interpolated ?ref=${...} / ?ref={{...}} pin
//     (real module consumers stay visible and counted).
//   - Ungrouped (plain and selective CTE) and source_version grouped
//     projections (SELECT, GROUP BY, ORDER BY, and cursor WHERE) emit the
//     exact SQL sanitization CASE expressions so neither interpolated query
//     pins nor pre-reprojection URL userinfo leak to API callers.
func TestReaderExcludesInterpolatedNormalizedSourcesAndSanitizesPins13678(t *testing.T) {
	t.Parallel()

	const (
		wantExcludeSQL = "d.normalized_source NOT LIKE '%${%' AND d.normalized_source NOT LIKE '%{{%'"
		wantSourceSQL  = "CASE WHEN d.source LIKE '%${%' OR d.source LIKE '%{{%' THEN CASE WHEN SPLIT_PART(d.source, '?', 1) LIKE '%${%' OR SPLIT_PART(d.source, '?', 1) LIKE '%{{%' THEN d.normalized_source ELSE SPLIT_PART(d.source, '?', 1) END ELSE d.source END"
		wantVersionSQL = "CASE WHEN d.raw_version LIKE '%${%' OR d.raw_version LIKE '%{{%' THEN '' ELSE d.raw_version END"
	)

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
	if _, err := reader.ListModules(ctx, ModuleFilter{
		SourceKind: ModuleSourceKindGit,
		GroupBy:    GroupBySourceVersion,
		Cursor: &ModuleCursor{
			GroupBy:          GroupBySourceVersion,
			NormalizedSource: "github.com/acme/infra-module",
			SourceKind:       ModuleSourceKindGit,
			VersionMajor:     -1,
			VersionMinor:     -1,
			VersionPatch:     -1,
			RawVersion:       "",
			SpecKind:         SpecKindUnresolved,
		},
	}); err != nil {
		t.Fatalf("ListModules(source_version cursor): %v", err)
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

	if len(q.queries) != 8 {
		t.Fatalf("query count = %d, want 8", len(q.queries))
	}
	for _, rq := range q.queries {
		if !strings.Contains(rq.query, wantExcludeSQL) {
			t.Fatalf("query %s missing normalized_source interpolation filter:\n%s", rq.summary, rq.query)
		}
		if strings.Contains(rq.query, "d.source NOT LIKE") || strings.Contains(rq.query, "d.raw_version NOT LIKE") {
			t.Fatalf("query %s must not drop real ?ref=${...} module consumers in WHERE:\n%s", rq.summary, rq.query)
		}
	}

	// Ungrouped reads (both plain [0] and selective CTE [4]) sanitize source and raw_version.
	for _, idx := range []int{0, 4} {
		rq := q.queries[idx]
		if !strings.Contains(rq.query, wantSourceSQL+" AS source") {
			t.Fatalf("ungrouped query %s missing literal source sanitization CASE:\n%s", rq.summary, rq.query)
		}
		if !strings.Contains(rq.query, wantVersionSQL+" AS raw_version") {
			t.Fatalf("ungrouped query %s missing literal raw_version sanitization CASE:\n%s", rq.summary, rq.query)
		}
	}

	// Grouped by source_version without cursor [2] sanitizes raw_version in SELECT, GROUP BY, and ORDER BY.
	sv := q.queries[2]
	if count := strings.Count(sv.query, wantVersionSQL); count != 3 {
		t.Fatalf("source_version query %s literal raw_version CASE count = %d, want 3 (SELECT, GROUP BY, ORDER BY):\n%s", sv.summary, count, sv.query)
	}

	// Grouped by source_version with cursor [5] sanitizes raw_version in WHERE cursor, SELECT, GROUP BY, and ORDER BY.
	svCursor := q.queries[5]
	if count := strings.Count(svCursor.query, wantVersionSQL); count != 4 {
		t.Fatalf("source_version cursor query %s literal raw_version CASE count = %d, want 4 (WHERE cursor, SELECT, GROUP BY, ORDER BY):\n%s", svCursor.summary, count, svCursor.query)
	}
}
