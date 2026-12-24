// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// unreachableDB is a pool whose first connection would fail, so a probe
// refused before any SQL returns ErrSchemaProbeInput and never a driver
// error.
func unreachableDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open unreachable pool: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestProbeSchemaRefusesInputBeforeSQL(t *testing.T) {
	valid := adminmut.AuditAppendGrants()
	unshaped := adminmut.AuditAppendGrants()
	unshaped[2].Columns = []string{"event_id", "not_a_shaped_column"}
	unknownTable := []adminmut.Grant{{
		Kind: adminmut.ObjectTable, Schema: "public", Table: "not_a_shaped_table",
		Privilege: adminmut.PrivilegeSelect, Columns: []string{"id"},
	}}
	invalid := []adminmut.Grant{{Kind: adminmut.ObjectTable, Schema: "public", Table: "workflow_work_items", Privilege: adminmut.PrivilegeSelect}}

	for _, tc := range []struct {
		name   string
		db     *sql.DB
		grants []adminmut.Grant
	}{
		{"nil db", nil, valid},
		{"nil grants", unreachableDB(t), nil},
		{"empty grants", unreachableDB(t), []adminmut.Grant{}},
		{"row Grant.Statement refuses", unreachableDB(t), invalid},
		{"column with no shape", unreachableDB(t), unshaped},
		{"table with no shape", unreachableDB(t), unknownTable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := adminmut.ProbeSchema(context.Background(), tc.db, tc.grants)
			if !errors.Is(err, adminmut.ErrSchemaProbeInput) {
				t.Fatalf("ProbeSchema error = %v, want ErrSchemaProbeInput", err)
			}
			if report.LedgerRead || len(report.Findings) != 0 {
				t.Fatalf("refused probe returned a report: %+v", report)
			}
		})
	}
}

func TestProbeSchemaDriverFailureIsNotInputError(t *testing.T) {
	_, err := adminmut.ProbeSchema(context.Background(), unreachableDB(t), adminmut.AuditAppendGrants())
	if err == nil || errors.Is(err, adminmut.ErrSchemaProbeInput) {
		t.Fatalf("ProbeSchema on an unreachable server = %v, want a driver error", err)
	}
	if !strings.HasPrefix(err.Error(), "schema probe: ") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("driver failure text %q is not the fixed bounded text", err)
	}
}

func TestSchemaProbeGrantsRenderAndCopy(t *testing.T) {
	got := adminmut.SchemaProbeGrants()
	want := []string{
		`GRANT USAGE ON SCHEMA "public" TO "lane"`,
		`GRANT SELECT ("checksum_sha256", "path", "variant") ON TABLE "public"."eshu_schema_migrations" TO "lane"`,
	}
	if len(got) != len(want) {
		t.Fatalf("SchemaProbeGrants has %d rows, want %d", len(got), len(want))
	}
	for i, g := range got {
		stmt, err := g.Statement("lane")
		if err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		if stmt != want[i] {
			t.Errorf("row %d = %s, want %s", i, stmt, want[i])
		}
	}
	got[1].Columns[0] = "mutated"
	got[1].Table = "mutated"
	again := adminmut.SchemaProbeGrants()
	if again[1].Columns[0] != "checksum_sha256" || again[1].Table != "eshu_schema_migrations" {
		t.Fatalf("SchemaProbeGrants returned shared rows: %+v", again[1])
	}
}

func TestSchemaVerdictPrecedence(t *testing.T) {
	incompatible := adminmut.SchemaFinding{Kind: adminmut.FindingColumnMissing}
	unknown := adminmut.SchemaFinding{Kind: adminmut.FindingMigrationUnrecognized}
	for _, tc := range []struct {
		name   string
		report adminmut.SchemaReport
		want   adminmut.SchemaVerdict
	}{
		{"zero report", adminmut.SchemaReport{}, adminmut.SchemaIncompatible},
		{"no findings", adminmut.SchemaReport{LedgerRead: true}, adminmut.SchemaCompatible},
		{"unknown only", adminmut.SchemaReport{LedgerRead: true, Findings: []adminmut.SchemaFinding{unknown}}, adminmut.SchemaUnknown},
		{"unknown then incompatible", adminmut.SchemaReport{LedgerRead: true, Findings: []adminmut.SchemaFinding{unknown, incompatible}}, adminmut.SchemaIncompatible},
		{"incompatible then unknown", adminmut.SchemaReport{LedgerRead: true, Findings: []adminmut.SchemaFinding{incompatible, unknown}}, adminmut.SchemaIncompatible},
		{"ledger unread, no findings", adminmut.SchemaReport{Findings: nil}, adminmut.SchemaIncompatible},
	} {
		if got := tc.report.Verdict(); got != tc.want {
			t.Errorf("%s: Verdict() = %q, want %q", tc.name, got, tc.want)
		}
	}

	for kind, want := range map[adminmut.SchemaFindingKind]adminmut.SchemaVerdict{
		adminmut.FindingSchemaMissing:         adminmut.SchemaIncompatible,
		adminmut.FindingRelationMissing:       adminmut.SchemaIncompatible,
		adminmut.FindingColumnMissing:         adminmut.SchemaIncompatible,
		adminmut.FindingColumnType:            adminmut.SchemaIncompatible,
		adminmut.FindingColumnRequired:        adminmut.SchemaIncompatible,
		adminmut.FindingPrivilegeMissing:      adminmut.SchemaIncompatible,
		adminmut.FindingMigrationMissing:      adminmut.SchemaIncompatible,
		adminmut.FindingIncompatibleFloor:     adminmut.SchemaIncompatible,
		adminmut.FindingMigrationChanged:      adminmut.SchemaUnknown,
		adminmut.FindingMigrationUnrecognized: adminmut.SchemaUnknown,
		"a_kind_from_the_future":              adminmut.SchemaIncompatible,
	} {
		if got := (adminmut.SchemaFinding{Kind: kind}).Verdict(); got != want {
			t.Errorf("finding %q verdict = %q, want %q", kind, got, want)
		}
	}
}
