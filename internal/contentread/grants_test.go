// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest
// (docs/decisions/content-census.md "Grant manifest"): every row renders
// through core's Statement, every table row is a column-level SELECT in
// public, every function row is a zero-argument EXECUTE, the schema row
// is USAGE, and the full rendered set for the suggested role matches
// the census exactly — including the lower-trgm readiness function the
// code-content manifest omits.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	t.Parallel()

	grants := Grants()
	var rendered []string
	for _, g := range grants {
		if g.Schema != "public" {
			t.Errorf("grant %+v: schema = %q, want public", g, g.Schema)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			if g.Privilege != coreserve.AdminMutationPrivilegeUsage || g.Table != "" || len(g.Columns) != 0 {
				t.Errorf("schema row = %+v, want bare USAGE", g)
			}
		case coreserve.AdminMutationObjectTable:
			if g.Privilege != coreserve.AdminMutationPrivilegeSelect || g.Table == "" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want a column-level SELECT", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
		case coreserve.AdminMutationObjectFunction:
			if g.Privilege != coreserve.AdminMutationPrivilegeExecute || g.Table == "" || len(g.Columns) != 0 {
				t.Errorf("function row = %+v, want a zero-argument EXECUTE", g)
			}
		default:
			t.Errorf("grant %+v: kind %q is outside the content manifest", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_content_read"`,
		`GRANT SELECT ("artifact_type", "commit_sha", "content", "content_hash", "content_lower", "language", "line_count", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_content_read"`,
		`GRANT SELECT ("end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line") ON TABLE "public"."content_entities" TO "eshu_api_content_read"`,
		`GRANT SELECT ("payload", "scope_id", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_content_read"`,
		`GRANT SELECT ("singleton", "state") ON TABLE "public"."content_substring_index_state" TO "eshu_api_content_read"`,
		`GRANT EXECUTE ON FUNCTION "public"."eshu_content_substring_indexes_valid"() TO "eshu_api_content_read"`,
		`GRANT EXECUTE ON FUNCTION "public"."eshu_require_content_lower_trgm_index_ready"() TO "eshu_api_content_read"`,
		`GRANT EXECUTE ON FUNCTION "public"."eshu_require_content_substring_indexes_ready"() TO "eshu_api_content_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

// TestGrantsNarrowerThanCodeContent pins the ruling's "the code-content
// pool is not reused" in data: every content table column is one the
// code-content manifest also grants (no new table surface), while the
// content manifest drops the code-content columns and tables no content
// leg reads and adds only the lower-trgm readiness function.
func TestGrantsNarrowerThanCodeContent(t *testing.T) {
	t.Parallel()

	code := map[string]bool{}
	for _, g := range coreserve.CodeContentReadGrants() {
		code[g.Table] = true
		for _, c := range g.Columns {
			code[g.Table+"."+c] = true
		}
	}
	var added []string
	for _, g := range Grants() {
		if g.Kind == coreserve.AdminMutationObjectFunction && !code[g.Table] {
			added = append(added, g.Table)
		}
		for _, c := range g.Columns {
			if !code[g.Table+"."+c] {
				added = append(added, g.Table+"."+c)
			}
		}
	}
	if !slices.Equal(added, []string{"eshu_require_content_lower_trgm_index_ready"}) {
		t.Fatalf("content manifest adds %v beyond code-content, want only the lower-trgm function", added)
	}
}

// TestGrantsReturnsADeepCopy pins that mutating a returned manifest
// cannot widen the census the probe and fixture read.
func TestGrantsReturnsADeepCopy(t *testing.T) {
	t.Parallel()

	got := Grants()
	for i := range got {
		if len(got[i].Columns) > 0 {
			got[i].Columns[0] = "mutated"
		}
		got[i].Table += "-mutated"
	}
	for _, g := range Grants() {
		if slices.Contains(g.Columns, "mutated") || strings.HasSuffix(g.Table, "-mutated") {
			t.Fatalf("Grants shares storage with its caller: %+v", g)
		}
	}
}

// TestCensusFunctionsFollowTheManifest pins that the probe's function
// list is exactly the manifest's function rows, as zero-argument
// signatures, so a manifest edit cannot leave a function unprobed.
func TestCensusFunctionsFollowTheManifest(t *testing.T) {
	t.Parallel()

	want := []string{
		"eshu_content_substring_indexes_valid()",
		"eshu_require_content_lower_trgm_index_ready()",
		"eshu_require_content_substring_indexes_ready()",
	}
	if got := censusFunctions(); !slices.Equal(got, want) {
		t.Fatalf("censusFunctions() = %v, want %v", got, want)
	}
}
