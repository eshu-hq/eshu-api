// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// readyFunction is the zero-argument readiness gate the corpus-wide code
// investigation reads call: the one function a manifest names today.
const readyFunction = "eshu_require_content_substring_indexes_ready"

func functionRow() adminmut.Grant {
	return adminmut.Grant{Kind: adminmut.ObjectFunction, Schema: "public", Table: readyFunction, Privilege: adminmut.PrivilegeExecute}
}

func TestGrantStatementRendersFunctionExecute(t *testing.T) {
	t.Parallel()
	got, err := functionRow().Statement("r")
	if err != nil {
		t.Fatalf("Statement: %v", err)
	}
	if want := `GRANT EXECUTE ON FUNCTION "public"."` + readyFunction + `"() TO "r"`; got != want {
		t.Fatalf("Statement = %q, want %q", got, want)
	}
	withArgs := adminmut.Grant{
		Kind: adminmut.ObjectFunction, Schema: "public", Table: "f", Privilege: adminmut.PrivilegeExecute,
		Columns: []string{"text", "int4", "text"},
	}
	if got, err := withArgs.Statement("r"); err != nil || got != `GRANT EXECUTE ON FUNCTION "public"."f"(text, int4, text) TO "r"` {
		t.Fatalf("Statement = %q, %v; want argument types in order, duplicates kept", got, err)
	}
	quoted := adminmut.Grant{
		Kind: adminmut.ObjectFunction, Schema: `we"ird`, Table: `f"n`, Privilege: adminmut.PrivilegeExecute,
		RetiredBy: "999_x.sql",
	}
	if got, err := quoted.Statement(`r"o`); err != nil || got != `GRANT EXECUTE ON FUNCTION "we""ird"."f""n"() TO "r""o"` {
		t.Fatalf("Statement = %q, %v; want doubled quotes and no change from RetiredBy", got, err)
	}
}

func TestGrantStatementRejectsMalformedFunctionRows(t *testing.T) {
	t.Parallel()
	for name, edit := range map[string]func(*adminmut.Grant){
		"usage on a function":         func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeUsage },
		"select on a function":        func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeSelect },
		"insert on a function":        func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeInsert },
		"update on a function":        func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeUpdate },
		"delete on a function":        func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeDelete },
		"empty function name":         func(g *adminmut.Grant) { g.Table = " " },
		"function empty schema":       func(g *adminmut.Grant) { g.Schema = "" },
		"function with a trigger":     func(g *adminmut.Grant) { g.Trigger = "some_trigger" },
		"empty argument type":         func(g *adminmut.Grant) { g.Columns = []string{"text", ""} },
		"blank argument type":         func(g *adminmut.Grant) { g.Columns = []string{" "} },
		"array argument type":         func(g *adminmut.Grant) { g.Columns = []string{"text[]"} },
		"multiword argument type":     func(g *adminmut.Grant) { g.Columns = []string{"double precision"} },
		"qualified argument type":     func(g *adminmut.Grant) { g.Columns = []string{"pg_catalog.text"} },
		"typmod argument type":        func(g *adminmut.Grant) { g.Columns = []string{"varchar(64)"} },
		"leading digit argument type": func(g *adminmut.Grant) { g.Columns = []string{"9text"} },
		"injection argument type":     func(g *adminmut.Grant) { g.Columns = []string{"text); DROP TABLE t; --"} },
		"execute on a table": func(g *adminmut.Grant) {
			g.Kind, g.Columns = adminmut.ObjectTable, []string{"a"}
		},
		"execute on a schema":   func(g *adminmut.Grant) { g.Kind, g.Table = adminmut.ObjectSchema, "" },
		"execute on a sequence": func(g *adminmut.Grant) { g.Kind = adminmut.ObjectSequence },
		"bad retired by":        func(g *adminmut.Grant) { g.RetiredBy = "999_x" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := functionRow()
			edit(&g)
			if got, err := g.Statement("r"); err == nil || got != "" {
				t.Fatalf("Statement = %q, %v; want no text and an error", got, err)
			}
		})
	}
}

// TestEvaluateFunctionRow covers a function row: a held EXECUTE is no
// finding, a missing one is privilege_missing with Relation the signature
// and Column empty, an absent function (or an absent overload) is
// relation_missing alone, and a function row never reads as a table row.
func TestEvaluateFunctionRow(t *testing.T) {
	t.Parallel()
	expected := adminmut.ExpectedMigrations()
	probed := probedGrants([]adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		functionRow(),
	})
	signature := readyFunction + "()"
	withFunction := func(execute bool) adminmut.Catalog {
		cat := compatibleCatalog()
		cat.Functions = []adminmut.CatalogFunction{{Schema: "public", Signature: signature, Execute: execute}}
		return cat
	}

	requireFindings(t, adminmut.Evaluate(probed, withFunction(true), expected), adminmut.SchemaCompatible)

	requireFindings(t, adminmut.Evaluate(probed, withFunction(false), expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Relation: signature, Privilege: adminmut.PrivilegeExecute,
	})

	cat := compatibleCatalog()
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: signature,
	})

	// A table of the same name is not the function.
	cat.Columns = append(cat.Columns, adminmut.CatalogColumn{
		Schema: "public", Relation: readyFunction, Column: "x",
		Type: "pg_catalog.bool", Select: true, Insert: true, Update: true, Delete: true,
	})
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: signature,
	})

	// A different overload is not the named signature.
	cat = withFunction(true)
	cat.Functions[0].Signature = readyFunction + "(text)"
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: signature,
	})
}

// TestEvaluateFunctionRowWithArguments keys the finding by the full
// signature, argument types included.
func TestEvaluateFunctionRowWithArguments(t *testing.T) {
	t.Parallel()
	expected := adminmut.ExpectedMigrations()
	row := adminmut.Grant{
		Kind: adminmut.ObjectFunction, Schema: "public", Table: "eshu_secret_line_findings",
		Privilege: adminmut.PrivilegeExecute, Columns: []string{"text"},
	}
	probed := probedGrants([]adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage}, row,
	})
	cat := compatibleCatalog()
	cat.Functions = []adminmut.CatalogFunction{{Schema: "public", Signature: "eshu_secret_line_findings(text)"}}
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Relation: "eshu_secret_line_findings(text)", Privilege: adminmut.PrivilegeExecute,
	})
}

// contentReadManifest is the code investigation reader manifest the host
// library defines over this package's Grant type, plus the function row
// its corpus-wide legs need. The column lists are copied from that
// manifest on purpose: they pin the shape table to the reader's columns.
func contentReadManifest() []adminmut.Grant {
	return []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_entities", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"end_line", "entity_id", "entity_name", "entity_type", "language",
				"metadata", "relative_path", "repo_id", "source_cache", "start_line",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_files", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"content", "language", "line_count", "relative_path", "repo_id"},
		},
		functionRow(),
	}
}

// secretReadManifest is the hardcoded-secret reader manifest the host
// library defines, copied like contentReadManifest.
func secretReadManifest() []adminmut.Grant {
	return []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_file_secret_lines_state", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"singleton", "state"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_file_secret_lines", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"finding_kind", "language", "line_number", "line_text",
				"relative_path", "repo_id", "suppressed",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_files", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"content", "language", "relative_path", "repo_id"},
		},
	}
}

// substringStateRow is the SELECT row eshu_require_content_substring_indexes_ready()
// needs as invoker: the gate (migration 057) reads state WHERE singleton from
// content_substring_index_state, so the v0.7.0 code content read manifest
// carries exactly the exercised columns, singleton first to stay sorted.
func substringStateRow() adminmut.Grant {
	return adminmut.Grant{
		Kind: adminmut.ObjectTable, Schema: "public", Table: "content_substring_index_state",
		Privilege: adminmut.PrivilegeSelect, Columns: []string{"singleton", "state"},
	}
}

// TestProbeSchemaAcceptsContentReaderManifests proves the probe takes the
// two content reader manifests as input: every column has a shape and the
// function row validates, so the call gets past input checking and fails
// only on the unreachable database. The substring state case mirrors the
// v0.7.0 code content read manifest, which adds the readiness gate's
// EXECUTE row and its SELECT row to the investigation reader.
func TestProbeSchemaAcceptsContentReaderManifests(t *testing.T) {
	t.Parallel()
	for name, manifest := range map[string][]adminmut.Grant{
		"content investigation reader":             contentReadManifest(),
		"hardcoded secret reader":                  secretReadManifest(),
		"code content reader with substring state": append(contentReadManifest(), substringStateRow()),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := adminmut.ProbeSchema(t.Context(), unreachableDB(t), manifest)
			if err == nil {
				t.Fatal("ProbeSchema on an unreachable database returned no error")
			}
			if errors.Is(err, adminmut.ErrSchemaProbeInput) {
				t.Fatalf("ProbeSchema refused the manifest as input: %v", err)
			}
		})
	}
}

// TestProbeSchemaRefusesMalformedFunctionRow: a function row naming an
// argument type that is not one identifier is input the probe refuses
// before any SQL, like Grant.Statement.
func TestProbeSchemaRefusesMalformedFunctionRow(t *testing.T) {
	t.Parallel()
	bad := functionRow()
	bad.Columns = []string{"text[]"}
	report, err := adminmut.ProbeSchema(t.Context(), unreachableDB(t), []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage}, bad,
	})
	if !errors.Is(err, adminmut.ErrSchemaProbeInput) || len(report.Findings) != 0 {
		t.Fatalf("ProbeSchema = %+v, %v; want ErrSchemaProbeInput and no report", report, err)
	}
}
