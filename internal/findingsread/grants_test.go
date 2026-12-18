// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// renderAll renders every row for the suggested role through core's
// Statement and returns the statements sorted.
func renderAll(t *testing.T, grants []coreserve.AdminMutationGrant) []string {
	t.Helper()
	var rendered []string
	for _, g := range grants {
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	slices.Sort(rendered)
	return rendered
}

// secretsIAMWant is the census rendering of the secrets/IAM family
// (docs/decisions/secrets-iam-census.md "Tables, columns,
// privileges"): USAGE on public plus the three column-level SELECT
// rows the five statement shapes read.
var secretsIAMWant = []string{
	`GRANT SELECT ("active_generation_id", "scope_id") ON TABLE "public"."ingestion_scopes" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("alias_name", "auth_method", "bound_namespaces", "bound_service_account_join_keys", "capabilities", "configured_roles", "engine_type", "entity_key", "entity_kind", "entity_name", "fact_id", "generation_id", "group_name", "kv_path", "metadata", "mount_path", "namespace", "observed_at", "policy_name", "policy_names", "role_name", "rule_count", "rules", "scope_id", "vault_cluster_id") ON TABLE "public"."vault_inventory_current" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id") ON TABLE "public"."fact_records" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_findings_read"`,
	`GRANT USAGE ON SCHEMA "public" TO "eshu_api_findings_read"`,
}

// TestSecretsIAMGrantsRenderTheCensus pins the family manifest:
// every row renders through core's Statement, every table row is a
// sorted column-level SELECT in public, and the rendered set is the
// census exactly.
func TestSecretsIAMGrantsRenderTheCensus(t *testing.T) {
	grants := SecretsIAMGrants()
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
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
	}
	want := slices.Clone(secretsIAMWant)
	slices.Sort(want)
	if got := renderAll(t, grants); !slices.Equal(got, want) {
		t.Fatalf("secrets/IAM grants =\n%v\nwant\n%v", got, want)
	}
}

// documentationWant is the census rendering of the documentation
// family (docs/decisions/documentation-census.md "Grant manifest"):
// USAGE on public plus column-level SELECT on the 19 columns Q1–Q13
// reference anywhere in their bodies.
var documentationWant = []string{
	`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind", "source_key", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_record_id", "source_system", "source_uri") ON TABLE "public"."fact_records" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_findings_read"`,
	`GRANT USAGE ON SCHEMA "public" TO "eshu_api_findings_read"`,
}

// TestDocumentationGrantsRenderTheCensus pins the documentation family
// manifest: every row renders through core's Statement and the
// rendered set is the census exactly.
func TestDocumentationGrantsRenderTheCensus(t *testing.T) {
	want := slices.Clone(documentationWant)
	slices.Sort(want)
	if got := renderAll(t, DocumentationGrants()); !slices.Equal(got, want) {
		t.Fatalf("documentation grants =\n%v\nwant\n%v", got, want)
	}
	for _, g := range DocumentationGrants() {
		if g.Kind == coreserve.AdminMutationObjectTable && !slices.IsSorted(g.Columns) {
			t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
		}
	}
}

// unionWant is the role manifest with the secrets/IAM, documentation,
// and full IaC (including #410 dead-IaC) families landed: 47 columns
// across 8 tables.
var unionWant = []string{
	`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind", "source_key", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("artifact_name", "artifact_path", "confidence", "evidence", "family", "finding", "generation_id", "limitations", "observed_at", "reachability", "repo_id", "scope_id", "updated_at") ON TABLE "public"."iac_reachability_rows" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("content", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("data_type", "entity_id", "entity_name", "generation_id", "label", "provider", "relative_path", "repo_id", "resource_type") ON TABLE "public"."infra_resource_entities" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("details", "generation_id", "relationship_type", "resolved_id", "source_repo_id", "target_repo_id") ON TABLE "public"."resolved_relationships" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_record_id", "source_system", "source_uri") ON TABLE "public"."fact_records" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "ingested_at", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "status") ON TABLE "public"."relationship_generations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("marker_name") ON TABLE "public"."infra_resource_entity_backfill_markers" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "line_number", "module_name", "normalized_source", "raw_version", "relative_path", "repo_id", "scope_id", "source", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch") ON TABLE "public"."terraform_module_declarations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("constraints", "generation_id", "hash_count", "line_number", "provider_alias", "provider_name", "provider_source", "raw_version", "relative_path", "repo_id", "scope_id", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch") ON TABLE "public"."terraform_provider_declarations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("alias_name", "auth_method", "bound_namespaces", "bound_service_account_join_keys", "capabilities", "configured_roles", "engine_type", "entity_key", "entity_kind", "entity_name", "fact_id", "generation_id", "group_name", "kv_path", "metadata", "mount_path", "namespace", "observed_at", "policy_name", "policy_names", "role_name", "rule_count", "rules", "scope_id", "vault_cluster_id") ON TABLE "public"."vault_inventory_current" TO "eshu_api_findings_read"`,
	`GRANT USAGE ON SCHEMA "public" TO "eshu_api_findings_read"`,
}

// TestGrantsIsTheFamilyUnion pins the role manifest at this PR: the
// secrets/IAM, documentation, and full IaC (#410 included) families have
// landed, so the union is their column union (47 columns across 8 tables).
func TestGrantsIsTheFamilyUnion(t *testing.T) {
	want := slices.Clone(unionWant)
	slices.Sort(want)
	names := []string{}
	for _, family := range familyManifests() {
		names = append(names, family.name)
	}
	if !slices.Equal(names, []string{"secrets-iam", "documentation", "iac"}) {
		t.Fatalf("landed families = %v, want [secrets-iam documentation iac]", names)
	}
	union := Grants()
	tableCount, colCount := 0, 0
	for _, g := range union {
		if g.Kind == coreserve.AdminMutationObjectTable {
			tableCount++
			colCount += len(g.Columns)
		}
	}
	if tableCount != 13 || colCount != 113 {
		t.Fatalf("Grants union = %d tables / %d columns, want 13 / 113", tableCount, colCount)
	}
	if got := renderAll(t, union); !slices.Equal(got, want) {
		t.Fatalf("Grants =\n%v\nwant\n%v", got, want)
	}
	for _, family := range familyManifests() {
		for _, row := range family.grants {
			if !coveredBy(row, union) {
				t.Errorf("family %s row %+v is not covered by the union", family.name, row)
			}
		}
	}
}

// coveredBy reports whether every column of row is granted by a
// union row of the same object and privilege.
func coveredBy(row coreserve.AdminMutationGrant, union []coreserve.AdminMutationGrant) bool {
	for _, u := range union {
		if u.Kind != row.Kind || u.Schema != row.Schema || u.Table != row.Table || u.Privilege != row.Privilege {
			continue
		}
		for _, c := range row.Columns {
			if !slices.Contains(u.Columns, c) {
				return false
			}
		}
		return true
	}
	return false
}

// TestUnionGrantsIsADeterministicColumnUnion pins the merge rule the
// later family manifests rely on: rows on the same object and
// privilege merge into one row whose columns are the sorted,
// de-duplicated union; distinct objects stay distinct; the result
// does not depend on manifest order; and the schema row sorts first.
func TestUnionGrantsIsADeterministicColumnUnion(t *testing.T) {
	usage := coreserve.AdminMutationGrant{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage}
	sel := func(table string, cols ...string) coreserve.AdminMutationGrant {
		return coreserve.AdminMutationGrant{Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: table, Privilege: coreserve.AdminMutationPrivilegeSelect, Columns: cols}
	}
	a := []coreserve.AdminMutationGrant{usage, sel("fact_records", "payload", "fact_id"), sel("scope_generations", "status")}
	b := []coreserve.AdminMutationGrant{usage, sel("fact_records", "scope_id", "fact_id"), sel("content_files", "content")}
	want := []string{
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_findings_read"`,
		`GRANT SELECT ("content") ON TABLE "public"."content_files" TO "eshu_api_findings_read"`,
		`GRANT SELECT ("fact_id", "payload", "scope_id") ON TABLE "public"."fact_records" TO "eshu_api_findings_read"`,
		`GRANT SELECT ("status") ON TABLE "public"."scope_generations" TO "eshu_api_findings_read"`,
	}
	for name, got := range map[string][]coreserve.AdminMutationGrant{
		"a then b": unionGrants(a, b),
		"b then a": unionGrants(b, a),
	} {
		var rendered []string
		for _, g := range got {
			stmt, err := g.Statement(ReaderRole)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			rendered = append(rendered, stmt)
		}
		if !slices.Equal(rendered, want) {
			t.Errorf("%s: union =\n%v\nwant (in order)\n%v", name, rendered, want)
		}
	}
	// The inputs are not mutated by the merge.
	if !slices.Equal(a[1].Columns, []string{"payload", "fact_id"}) {
		t.Errorf("union mutated its input: %v", a[1].Columns)
	}
}

// TestGrantsReturnsADeepCopy pins that mutating a returned manifest
// cannot widen the census the probe and fixture read.
func TestGrantsReturnsADeepCopy(t *testing.T) {
	for name, get := range map[string]func() []coreserve.AdminMutationGrant{
		"Grants": Grants, "SecretsIAMGrants": SecretsIAMGrants, "DocumentationGrants": DocumentationGrants, "IaCGrants": IaCGrants,
	} {
		got := get()
		for i := range got {
			if len(got[i].Columns) > 0 {
				got[i].Columns[0] = "mutated"
			}
		}
		for _, g := range get() {
			if slices.Contains(g.Columns, "mutated") {
				t.Fatalf("%s shares column storage with its caller: %v", name, g.Columns)
			}
		}
	}
}
