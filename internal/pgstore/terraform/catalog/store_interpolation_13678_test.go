// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"context"
	"strings"
	"testing"
)

// TestReaderExcludesInterpolatedModuleSources13678 pins #13678 on the eshu-api
// reader surface: every Terraform module read query (ungrouped, all grouped
// modes, excluded-version counts, and consumer counts) must exclude raw HCL
// interpolation tokens (${...}) in both source and normalized_source.
func TestReaderExcludesInterpolatedModuleSources13678(t *testing.T) {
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
		if !strings.Contains(rq.query, "STRPOS(d.source, '${') = 0") || !strings.Contains(rq.query, "STRPOS(d.normalized_source, '${') = 0") {
			t.Fatalf("query %s missing interpolation exclusion predicate:\n%s", rq.summary, rq.query)
		}
	}
}

// TestWriterDropsInterpolatedModuleDeclarations13678 pins #13678 write-side
// defense in depth: rows carrying raw ${...} interpolation tokens in Source or
// NormalizedSource are skipped rather than persisted into
// terraform_module_declarations, while clean rows still persist.
func TestWriterDropsInterpolatedModuleDeclarations13678(t *testing.T) {
	t.Parallel()

	t.Run("drops_interpolated_rows_keeps_clean", func(t *testing.T) {
		t.Parallel()
		tx := &recordingTx{}
		writer := NewWriter(&recordingBeginner{tx: tx})
		err := writer.ReplaceScopeGeneration(
			context.Background(),
			"git:repo-1",
			"gen-1",
			nil,
			[]ModuleDeclarationRow{
				{
					RepoID:           "repo-1",
					RelativePath:     "terragrunt.hcl",
					LineNumber:       5,
					ModuleName:       "dynamic_host",
					Source:           "${feature.mod.value}.git//wrappers?ref=${feature.ver.value}",
					NormalizedSource: "${feature.mod.value}//wrappers",
					SourceKind:       ModuleSourceKindGit,
				},
				{
					RepoID:           "repo-1",
					RelativePath:     "terragrunt.hcl",
					LineNumber:       12,
					ModuleName:       "dynamic_ref",
					Source:           "git::git@github.com:acme/mod.git//wrapper?ref=${feature.ver.value}",
					NormalizedSource: "github.com/acme/mod//wrapper",
					SourceKind:       ModuleSourceKindGit,
				},
				{
					RepoID:           "repo-1",
					RelativePath:     "main.tf",
					LineNumber:       20,
					ModuleName:       "clean_git",
					Source:           "git::https://github.com/acme/vpc.git?ref=v1.2.0",
					NormalizedSource: "github.com/acme/vpc",
					SourceKind:       ModuleSourceKindGit,
				},
			},
		)
		if err != nil {
			t.Fatalf("ReplaceScopeGeneration() error = %v", err)
		}
		// 1 advisory lock + 2 deletes + 1 insert batch for the single clean row.
		if len(tx.execs) != 4 {
			t.Fatalf("exec count = %d, want 4", len(tx.execs))
		}
		insertSQL := tx.execs[3]
		// Only one VALUES tuple ($1..$14, NOW()) should be emitted for the single clean row.
		if strings.Contains(insertSQL, "$15") {
			t.Fatalf("expected only 1 clean module row to be inserted, got multi-row SQL:\n%s", insertSQL)
		}
	})

	t.Run("all_interpolated_rows_skips_insert_after_delete", func(t *testing.T) {
		t.Parallel()
		tx := &recordingTx{}
		writer := NewWriter(&recordingBeginner{tx: tx})
		err := writer.ReplaceScopeGeneration(
			context.Background(),
			"git:repo-1",
			"gen-1",
			nil,
			[]ModuleDeclarationRow{
				{
					RepoID:           "repo-1",
					RelativePath:     "terragrunt.hcl",
					LineNumber:       5,
					ModuleName:       "dynamic_only",
					Source:           "${feature.mod.value}.git//wrappers",
					NormalizedSource: "${feature.mod.value}//wrappers",
					SourceKind:       ModuleSourceKindGit,
				},
			},
		)
		if err != nil {
			t.Fatalf("ReplaceScopeGeneration() error = %v", err)
		}
		// 1 advisory lock + 2 deletes, 0 inserts.
		if len(tx.execs) != 3 {
			t.Fatalf("exec count = %d, want 3 (lock + 2 deletes, no insert)", len(tx.execs))
		}
	})
}
