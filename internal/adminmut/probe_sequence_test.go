// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// epochSequence is the sequence the ingestion_scopes reset trigger draws
// from: the one sequence any manifest names today.
const epochSequence = "container_image_identity_activation_epoch_seq"

func sequenceRow() adminmut.Grant {
	return adminmut.Grant{Kind: adminmut.ObjectSequence, Schema: "public", Table: epochSequence, Privilege: adminmut.PrivilegeUsage}
}

func TestGrantStatementRendersSequenceUsage(t *testing.T) {
	t.Parallel()
	got, err := sequenceRow().Statement("r")
	if err != nil {
		t.Fatalf("Statement: %v", err)
	}
	if want := `GRANT USAGE ON SEQUENCE "public"."` + epochSequence + `" TO "r"`; got != want {
		t.Fatalf("Statement = %q, want %q", got, want)
	}
	quoted := adminmut.Grant{
		Kind: adminmut.ObjectSequence, Schema: `we"ird`, Table: `s"q`, Privilege: adminmut.PrivilegeUsage,
		Trigger: "some_trigger", RetiredBy: "999_x.sql",
	}
	if got, err := quoted.Statement(`r"o`); err != nil || got != `GRANT USAGE ON SEQUENCE "we""ird"."s""q" TO "r""o"` {
		t.Fatalf("Statement = %q, %v; want doubled quotes and no change from Trigger or RetiredBy", got, err)
	}
}

func TestGrantStatementRejectsMalformedSequenceRows(t *testing.T) {
	t.Parallel()
	for name, edit := range map[string]func(*adminmut.Grant){
		"select on a sequence":  func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeSelect },
		"update on a sequence":  func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeUpdate },
		"delete on a sequence":  func(g *adminmut.Grant) { g.Privilege = adminmut.PrivilegeDelete },
		"empty sequence name":   func(g *adminmut.Grant) { g.Table = " " },
		"sequence with columns": func(g *adminmut.Grant) { g.Columns = []string{"last_value"} },
		"sequence empty schema": func(g *adminmut.Grant) { g.Schema = "" },
		"usage on a table":      func(g *adminmut.Grant) { g.Kind = adminmut.ObjectTable },
		"bad retired by":        func(g *adminmut.Grant) { g.RetiredBy = "999_x" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := sequenceRow()
			edit(&g)
			if got, err := g.Statement("r"); err == nil || got != "" {
				t.Fatalf("Statement = %q, %v; want no text and an error", got, err)
			}
		})
	}
}

// TestEvaluateSequenceRow covers a sequence row: a held USAGE is no finding,
// a missing one is privilege_missing on the sequence with Column empty, an
// absent sequence is relation_missing alone, and a sequence row never reads
// as a table row.
func TestEvaluateSequenceRow(t *testing.T) {
	t.Parallel()
	expected := adminmut.ExpectedMigrations()
	probed := probedGrants([]adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		sequenceRow(),
	})

	requireFindings(t, adminmut.Evaluate(probed, compatibleCatalog(), expected), adminmut.SchemaCompatible)

	cat := compatibleCatalog()
	for i := range cat.Sequences {
		cat.Sequences[i].Usage = false
	}
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Relation: epochSequence, Privilege: adminmut.PrivilegeUsage,
	})

	cat = compatibleCatalog()
	cat.Sequences = nil
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: epochSequence,
	})

	// A table of the same name is not the sequence.
	cat.Columns = append(cat.Columns, adminmut.CatalogColumn{
		Schema: "public", Relation: epochSequence, Column: "last_value",
		Type: "pg_catalog.int8", Select: true, Insert: true, Update: true, Delete: true,
	})
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: epochSequence,
	})
}

// TestProbeSchemaRefusesMalformedSequenceRow: a sequence row naming columns
// is input the probe refuses before any SQL, like Grant.Statement.
func TestProbeSchemaRefusesMalformedSequenceRow(t *testing.T) {
	t.Parallel()
	bad := sequenceRow()
	bad.Columns = []string{"last_value"}
	report, err := adminmut.ProbeSchema(t.Context(), unreachableDB(t), []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage}, bad,
	})
	if !errors.Is(err, adminmut.ErrSchemaProbeInput) || len(report.Findings) != 0 {
		t.Fatalf("ProbeSchema = %+v, %v; want ErrSchemaProbeInput and no report", report, err)
	}
}
