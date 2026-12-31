// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type liveCatalogTxQueryer struct {
	tx *sql.Tx
}

func (q liveCatalogTxQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return q.tx.QueryContext(ctx, query, args...)
}

func assertNoInterpolationTokens(t *testing.T, contextLabel string, values ...string) {
	t.Helper()
	for _, v := range values {
		if strings.Contains(v, "${") || strings.Contains(v, "{{") {
			t.Fatalf("%s leaked interpolation token in %q", contextLabel, v)
		}
	}
}

// TestReaderInterpolationFilterAndSanitizationLive proves against live
// PostgreSQL that all Terraform module catalog read paths exclude dirty
// normalized_source rows (${...} and {{...}}), preserve static module
// consumers whose query pin or pre-reprojection URL userinfo carried an
// interpolation token, and sanitize source/raw_version across plain,
// selective-CTE, grouped (source, source_version, repo), cursor-paginated,
// excluded-version, and consumer-count queries.
func TestReaderInterpolationFilterAndSanitizationLive(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("set ESHU_TEST_PG_DSN to run the live Terraform module interpolation proof")
	}

	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open Postgres: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin isolated fixture: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
CREATE TEMP TABLE ingestion_scopes (
    scope_id text NOT NULL,
    active_generation_id text NOT NULL
) ON COMMIT DROP;

CREATE TEMP TABLE scope_generations (
    scope_id text NOT NULL,
    generation_id text NOT NULL,
    status text NOT NULL
) ON COMMIT DROP;

CREATE TEMP TABLE terraform_module_declarations (
    scope_id text NOT NULL,
    generation_id text NOT NULL,
    repo_id text NOT NULL,
    relative_path text NOT NULL,
    line_number integer NOT NULL,
    module_name text NOT NULL,
    source text NOT NULL,
    normalized_source text NOT NULL,
    source_kind text NOT NULL,
    raw_version text DEFAULT ''::text NOT NULL,
    spec_kind text NOT NULL,
    version_major integer,
    version_minor integer,
    version_patch integer,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
) ON COMMIT DROP;

SET LOCAL search_path = pg_temp;

INSERT INTO ingestion_scopes (scope_id, active_generation_id) VALUES
    ('scope-dirty-hcl', 'gen-1'),
    ('scope-dirty-tmpl', 'gen-1'),
    ('scope-hcl-pin', 'gen-1'),
    ('scope-tmpl-pin', 'gen-1'),
    ('scope-userinfo', 'gen-1'),
    ('scope-clean', 'gen-1');

INSERT INTO scope_generations (scope_id, generation_id, status) VALUES
    ('scope-dirty-hcl', 'gen-1', 'active'),
    ('scope-dirty-tmpl', 'gen-1', 'active'),
    ('scope-hcl-pin', 'gen-1', 'active'),
    ('scope-tmpl-pin', 'gen-1', 'active'),
    ('scope-userinfo', 'gen-1', 'active'),
    ('scope-clean', 'gen-1', 'active');

INSERT INTO terraform_module_declarations (
    scope_id, generation_id, repo_id, relative_path, line_number, module_name,
    source, normalized_source, source_kind, raw_version, spec_kind,
    version_major, version_minor, version_patch
) VALUES
    ('scope-dirty-hcl', 'gen-1', 'repo-dirty-hcl', 'main.tf', 1, 'dyn_hcl',
     'git::https://github.com/acme/${var.mod}.git?ref=v1.0.0', 'github.com/acme/${var.mod}', 'git', 'v1.0.0', 'exact', 1, 0, 0),
    ('scope-dirty-hcl', 'gen-1', 'repo-dirty-hcl', 'main.tf', 2, 'dyn_hcl_unres',
     'git::https://github.com/acme/${var.mod}.git?ref=${var.ref}', 'github.com/acme/${var.mod}', 'git', '${var.ref}', 'unresolved', NULL, NULL, NULL),
    ('scope-dirty-tmpl', 'gen-1', 'repo-dirty-tmpl', 'terragrunt.hcl', 3, 'dyn_tmpl',
     'git::https://github.com/acme/{{ .Mod }}.git', 'github.com/acme/{{ .Mod }}', 'git', '', 'unresolved', NULL, NULL, NULL),
    ('scope-hcl-pin', 'gen-1', 'repo-hcl-pin', 'main.tf', 10, 'infra_hcl_pin',
     'git::https://github.com/acme/infra-module.git?ref=${var.tag}', 'github.com/acme/infra-module', 'git', '${var.tag}', 'unresolved', NULL, NULL, NULL),
    ('scope-tmpl-pin', 'gen-1', 'repo-tmpl-pin', 'terragrunt.hcl', 12, 'infra_tmpl_pin',
     'git::https://github.com/acme/infra-module.git?ref={{ .Version }}', 'github.com/acme/infra-module', 'git', '{{ .Version }}', 'unresolved', NULL, NULL, NULL),
    ('scope-userinfo', 'gen-1', 'repo-userinfo', 'main.tf', 15, 'infra_userinfo',
     'git::https://oauth2:${var.token}@github.com/acme/infra-module.git?ref=v1.2.3', 'github.com/acme/infra-module', 'git', 'v1.2.3', 'exact', 1, 2, 3),
    ('scope-clean', 'gen-1', 'repo-clean', 'main.tf', 20, 'infra_clean',
     'git::https://github.com/acme/infra-module.git?ref=v1.0.0', 'github.com/acme/infra-module', 'git', 'v1.0.0', 'exact', 1, 0, 0),
    ('scope-clean', 'gen-1', 'repo-clean', 'vpc.tf', 25, 'vpc_clean',
     'terraform-aws-modules/vpc/aws', 'terraform-aws-modules/vpc/aws', 'registry', '5.5.0', 'exact', 5, 5, 0);
`); err != nil {
		t.Fatalf("seed temp terraform catalog fixture: %v", err)
	}

	reader := NewReader(liveCatalogTxQueryer{tx: tx})
	const (
		infraSource = "github.com/acme/infra-module"
		vpcSource   = "terraform-aws-modules/vpc/aws"
	)

	// 1. Plain ungrouped ListModules excludes dirty normalized_source rows and sanitizes pins + userinfo.
	plainPage, err := reader.ListModules(ctx, ModuleFilter{GroupBy: GroupByNone})
	if err != nil {
		t.Fatalf("ListModules(plain): %v", err)
	}
	if len(plainPage.Rows) != 5 {
		t.Fatalf("plain rows = %d, want 5 (3 dirty excluded): %+v", len(plainPage.Rows), plainPage.Rows)
	}
	wantRows := map[string]struct{ source, rawVersion string }{
		"infra_hcl_pin":  {source: "git::https://github.com/acme/infra-module.git", rawVersion: ""},
		"infra_tmpl_pin": {source: "git::https://github.com/acme/infra-module.git", rawVersion: ""},
		"infra_userinfo": {source: infraSource, rawVersion: "v1.2.3"},
		"infra_clean":    {source: "git::https://github.com/acme/infra-module.git?ref=v1.0.0", rawVersion: "v1.0.0"},
		"vpc_clean":      {source: vpcSource, rawVersion: "5.5.0"},
	}
	for _, row := range plainPage.Rows {
		assertNoInterpolationTokens(t, "plain row "+row.ModuleName, row.Source, row.NormalizedSource, row.RawVersion)
		want, ok := wantRows[row.ModuleName]
		if !ok {
			t.Fatalf("unexpected row in plain ListModules: %+v", row)
		}
		if row.Source != want.source || row.RawVersion != want.rawVersion {
			t.Fatalf("plain row %s = (source=%q, raw_version=%q), want (%q, %q)",
				row.ModuleName, row.Source, row.RawVersion, want.source, want.rawVersion)
		}
	}

	// 2. Selective CTE ungrouped ListModules with cursor pagination preserves and sanitizes all 4 infra rows.
	var cteRows []ModuleDeclarationRow
	var cursor *ModuleCursor
	for range 10 {
		page, err := reader.ListModules(ctx, ModuleFilter{
			Source:  infraSource,
			GroupBy: GroupByNone,
			Limit:   2,
			Cursor:  cursor,
		})
		if err != nil {
			t.Fatalf("ListModules(selective CTE): %v", err)
		}
		cteRows = append(cteRows, page.Rows...)
		if !page.Truncated {
			break
		}
		cursor = page.NextCursor
	}
	if len(cteRows) != 4 {
		t.Fatalf("selective CTE rows = %d, want 4: %+v", len(cteRows), cteRows)
	}
	for _, row := range cteRows {
		assertNoInterpolationTokens(t, "CTE row "+row.ModuleName, row.Source, row.NormalizedSource, row.RawVersion)
		want := wantRows[row.ModuleName]
		if row.Source != want.source || row.RawVersion != want.rawVersion {
			t.Fatalf("CTE row %s = (source=%q, raw_version=%q), want (%q, %q)",
				row.ModuleName, row.Source, row.RawVersion, want.source, want.rawVersion)
		}
	}

	// 3. Grouped by source with cursor pagination excludes dirty sources and counts all 4 infra consumers.
	var sourceGroups []ModuleGroupRow
	cursor = nil
	for range 10 {
		page, err := reader.ListModules(ctx, ModuleFilter{
			GroupBy: GroupBySource,
			Limit:   1,
			Cursor:  cursor,
		})
		if err != nil {
			t.Fatalf("ListModules(group_by=source): %v", err)
		}
		sourceGroups = append(sourceGroups, page.Groups...)
		if !page.Truncated {
			break
		}
		cursor = page.NextCursor
	}
	if len(sourceGroups) != 2 {
		t.Fatalf("source groups = %d, want 2: %+v", len(sourceGroups), sourceGroups)
	}
	if sourceGroups[0].NormalizedSource != infraSource || sourceGroups[0].DeclarationCount != 4 || sourceGroups[0].ConsumerCount != 4 {
		t.Fatalf("sourceGroups[0] = %+v, want %s decl=4 consumers=4", sourceGroups[0], infraSource)
	}
	if sourceGroups[1].NormalizedSource != vpcSource || sourceGroups[1].DeclarationCount != 1 || sourceGroups[1].ConsumerCount != 1 {
		t.Fatalf("sourceGroups[1] = %+v, want %s decl=1 consumers=1", sourceGroups[1], vpcSource)
	}

	// 4. Grouped by source_version with cursor pagination merges both interpolated pin rows into raw_version="" without leaking tokens.
	var svGroups []ModuleGroupRow
	cursor = nil
	for range 10 {
		page, err := reader.ListModules(ctx, ModuleFilter{
			GroupBy: GroupBySourceVersion,
			Limit:   1,
			Cursor:  cursor,
		})
		if err != nil {
			t.Fatalf("ListModules(group_by=source_version): %v", err)
		}
		svGroups = append(svGroups, page.Groups...)
		if page.NextCursor != nil {
			assertNoInterpolationTokens(t, "source_version cursor", page.NextCursor.NormalizedSource, page.NextCursor.RawVersion)
		}
		if !page.Truncated {
			break
		}
		cursor = page.NextCursor
	}
	if len(svGroups) != 4 {
		t.Fatalf("source_version groups = %d, want 4: %+v", len(svGroups), svGroups)
	}
	for _, g := range svGroups {
		assertNoInterpolationTokens(t, "source_version group", g.NormalizedSource, g.RawVersion)
	}
	if svGroups[0].NormalizedSource != infraSource || svGroups[0].RawVersion != "" || svGroups[0].SpecKind != SpecKindUnresolved || svGroups[0].DeclarationCount != 2 || svGroups[0].ConsumerCount != 2 {
		t.Fatalf("svGroups[0] = %+v, want %s raw_version=\"\" unresolved decl=2 consumers=2", svGroups[0], infraSource)
	}
	if svGroups[1].RawVersion != "v1.0.0" || svGroups[2].RawVersion != "v1.2.3" || svGroups[3].RawVersion != "5.5.0" {
		t.Fatalf("unexpected source_version order/versions: %+v", svGroups)
	}

	// 5. Grouped by repo with cursor pagination excludes dirty-only repos and preserves pin/userinfo repos.
	var repoGroups []ModuleGroupRow
	cursor = nil
	for range 10 {
		page, err := reader.ListModules(ctx, ModuleFilter{
			GroupBy: GroupByRepo,
			Limit:   2,
			Cursor:  cursor,
		})
		if err != nil {
			t.Fatalf("ListModules(group_by=repo): %v", err)
		}
		repoGroups = append(repoGroups, page.Groups...)
		if !page.Truncated {
			break
		}
		cursor = page.NextCursor
	}
	if len(repoGroups) != 5 {
		t.Fatalf("repo groups = %d, want 5: %+v", len(repoGroups), repoGroups)
	}
	for _, g := range repoGroups {
		assertNoInterpolationTokens(t, "repo group "+g.RepoID, g.NormalizedSource)
		if strings.HasPrefix(g.RepoID, "repo-dirty") {
			t.Fatalf("dirty repo leaked into group_by=repo: %+v", g)
		}
	}

	// 6. CountExcludedModules excludes dirty unresolved rows and counts static-source interpolated pin rows.
	excl, err := reader.CountExcludedModules(ctx, ModuleFilter{VersionBounds: []int{2}})
	if err != nil {
		t.Fatalf("CountExcludedModules: %v", err)
	}
	if excl.Total != 2 || excl.BySpecKind[SpecKindUnresolved] != 2 {
		t.Fatalf("CountExcludedModules = %+v, want Total=2 unresolved=2", excl)
	}

	// 7. ListModuleConsumerCounts excludes dirty sources and counts all 4 infra consumers (including pin + userinfo).
	counts, err := reader.ListModuleConsumerCounts(ctx, []string{
		infraSource,
		vpcSource,
		"github.com/acme/${var.mod}",
		"github.com/acme/{{ .Mod }}",
	}, ModuleFilter{})
	if err != nil {
		t.Fatalf("ListModuleConsumerCounts: %v", err)
	}
	if counts[infraSource] != 4 || counts[vpcSource] != 1 || len(counts) != 2 {
		t.Fatalf("ListModuleConsumerCounts = %+v, want {%s:4, %s:1}", counts, infraSource, vpcSource)
	}
}
