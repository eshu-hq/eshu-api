// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// revokeTableDelete clears the table-level DELETE answer the catalog
// repeats on every column of relation.
func revokeTableDelete(cat *adminmut.Catalog, relation string) {
	for i := range cat.Columns {
		if cat.Columns[i].Relation == relation {
			cat.Columns[i].Delete = false
		}
	}
}

// TestEvaluateTableDelete covers a DELETE row, which names no columns: a
// held table privilege is no finding, a missing one is privilege_missing on
// the relation with Column empty, and an absent relation is relation_missing
// alone.
func TestEvaluateTableDelete(t *testing.T) {
	t.Parallel()
	expected := adminmut.ExpectedMigrations()
	const table = "graph_projection_phase_state"
	manifest := []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{Kind: adminmut.ObjectTable, Schema: "public", Table: table, Privilege: adminmut.PrivilegeSelect, Columns: []string{"scope_id"}},
		{Kind: adminmut.ObjectTable, Schema: "public", Table: table, Privilege: adminmut.PrivilegeDelete},
	}
	probed := probedGrants(manifest)

	requireFindings(t, adminmut.Evaluate(probed, compatibleCatalog(), expected), adminmut.SchemaCompatible)

	cat := compatibleCatalog()
	revokeTableDelete(&cat, table)
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Relation: table, Privilege: adminmut.PrivilegeDelete,
	})

	// DELETE on one table says nothing about another: a column-level
	// SELECT on the same table still passes with DELETE missing elsewhere.
	cat = compatibleCatalog()
	revokeTableDelete(&cat, "fact_work_items")
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaCompatible)

	cat = compatibleCatalog()
	dropColumns(&cat, func(c adminmut.CatalogColumn) bool { return c.Relation == table })
	requireFindings(t, adminmut.Evaluate(probed, cat, expected), adminmut.SchemaIncompatible, adminmut.SchemaFinding{
		Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: table,
	})
}

// TestProbeSchemaRefusesDeleteWithColumns: a DELETE row naming columns is
// input the probe refuses before any SQL, like Grant.Statement.
func TestProbeSchemaRefusesDeleteWithColumns(t *testing.T) {
	t.Parallel()
	report, err := adminmut.ProbeSchema(t.Context(), unreachableDB(t), []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "fact_work_items", Privilege: adminmut.PrivilegeDelete,
			Columns: []string{"scope_id"},
		},
	})
	if !errors.Is(err, adminmut.ErrSchemaProbeInput) || len(report.Findings) != 0 {
		t.Fatalf("ProbeSchema = %+v, %v; want ErrSchemaProbeInput and no report", report, err)
	}
}
