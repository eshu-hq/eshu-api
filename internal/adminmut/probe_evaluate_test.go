// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

const ledgerTable = "eshu_schema_migrations"

// probedGrants is what ProbeSchema checks for a manifest: its rows plus
// SchemaProbeGrants.
func probedGrants(grants []adminmut.Grant) []adminmut.Grant {
	return append(slices.Clone(grants), adminmut.SchemaProbeGrants()...)
}

// compatibleCatalog is a catalog read that matches every shape, grants every
// privilege, and holds a full ledger row for every embedded migration.
func compatibleCatalog() adminmut.Catalog {
	cat := adminmut.Catalog{
		Schemas:    map[string]adminmut.SchemaState{"public": {Present: true, Usage: true}},
		Sequences:  []adminmut.CatalogSequence{{Schema: "public", Name: epochSequence, Usage: true}},
		LedgerRead: true,
	}
	for _, s := range adminmut.RelationShapes() {
		cat.Columns = append(cat.Columns, adminmut.CatalogColumn{
			Schema: s.Schema, Relation: s.Relation, Column: s.Column, Type: s.Type,
			Select: true, Insert: true, Update: true, Delete: true,
		})
	}
	for _, m := range adminmut.ExpectedMigrations() {
		cat.Ledger = append(cat.Ledger, adminmut.LedgerRow{Path: m.Path, Variant: "full", Checksum: m.Checksum})
	}
	return cat
}

// editColumn applies edit to one catalog column, failing when it is absent.
func editColumn(t *testing.T, cat *adminmut.Catalog, relation, column string, edit func(*adminmut.CatalogColumn)) {
	t.Helper()
	for i := range cat.Columns {
		if cat.Columns[i].Relation == relation && cat.Columns[i].Column == column {
			edit(&cat.Columns[i])
			return
		}
	}
	t.Fatalf("catalog has no %s(%s)", relation, column)
}

// dropColumns removes catalog columns that match.
func dropColumns(cat *adminmut.Catalog, match func(adminmut.CatalogColumn) bool) {
	cat.Columns = slices.DeleteFunc(slices.Clone(cat.Columns), match)
}

func retireGrants(t *testing.T) []adminmut.Grant {
	return operationGrants(t, adminmut.WorkflowRetireUnclaimed)
}

// requireFindings fails unless the report holds exactly want, in order.
func requireFindings(t *testing.T, report adminmut.SchemaReport, verdict adminmut.SchemaVerdict, want ...adminmut.SchemaFinding) {
	t.Helper()
	if len(want) == 0 {
		want = nil
	}
	if !reflect.DeepEqual(report.Findings, want) {
		t.Fatalf("findings:\n got  %+v\n want %+v", report.Findings, want)
	}
	if got := report.Verdict(); got != verdict {
		t.Fatalf("verdict = %q, want %q", got, verdict)
	}
}

func TestEvaluateCompatibleManifests(t *testing.T) {
	expected := adminmut.ExpectedMigrations()
	manifests := map[string][]adminmut.Grant{"audit": adminmut.AuditAppendGrants(), "collector_failure_read": adminmut.CollectorFailureReadGrants()}
	for _, op := range adminmut.Operations() {
		manifests[string(op.ID)] = op.Grants
	}
	for name, grants := range manifests {
		report := adminmut.Evaluate(probedGrants(grants), compatibleCatalog(), expected)
		requireFindings(t, report, adminmut.SchemaCompatible)
		if !report.LedgerRead || report.MigrationsExpected != len(expected) || report.MigrationsMissing != 0 || report.MigrationsUnrecognized != 0 {
			t.Fatalf("%s: totals %+v, want ledger read with %d expected and nothing missing", name, report, len(expected))
		}
	}
	if len(expected) == 0 {
		t.Fatal("no embedded migrations: the ledger rule would pass vacuously")
	}
}

func TestEvaluateObjectFindings(t *testing.T) {
	expected := adminmut.ExpectedMigrations()
	for _, tc := range []struct {
		name    string
		edit    func(*testing.T, *adminmut.Catalog)
		verdict adminmut.SchemaVerdict
		want    []adminmut.SchemaFinding
	}{
		{
			name: "schema missing",
			edit: func(_ *testing.T, cat *adminmut.Catalog) {
				cat.Schemas = map[string]adminmut.SchemaState{}
				cat.LedgerRead, cat.Ledger = false, nil
			},
			verdict: adminmut.SchemaIncompatible,
			want:    []adminmut.SchemaFinding{{Kind: adminmut.FindingSchemaMissing, Schema: "public"}},
		},
		{
			name: "schema usage missing",
			edit: func(_ *testing.T, cat *adminmut.Catalog) {
				cat.Schemas["public"] = adminmut.SchemaState{Present: true}
				cat.LedgerRead, cat.Ledger = false, nil
			},
			verdict: adminmut.SchemaIncompatible,
			want:    []adminmut.SchemaFinding{{Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Privilege: adminmut.PrivilegeUsage}},
		},
		{
			name: "relation missing reported once",
			edit: func(_ *testing.T, cat *adminmut.Catalog) {
				dropColumns(cat, func(c adminmut.CatalogColumn) bool { return c.Relation == "scanner_image_target_attempts" })
			},
			verdict: adminmut.SchemaIncompatible,
			want:    []adminmut.SchemaFinding{{Kind: adminmut.FindingRelationMissing, Schema: "public", Relation: "scanner_image_target_attempts"}},
		},
		{
			name: "column missing deduplicated across SELECT and UPDATE rows",
			edit: func(_ *testing.T, cat *adminmut.Catalog) {
				dropColumns(cat, func(c adminmut.CatalogColumn) bool {
					return c.Relation == "workflow_work_items" && c.Column == "status"
				})
			},
			verdict: adminmut.SchemaIncompatible,
			want: []adminmut.SchemaFinding{{
				Kind: adminmut.FindingColumnMissing, Schema: "public", Relation: "workflow_work_items", Column: "status",
			}},
		},
		{
			name: "column type deduplicated across SELECT and UPDATE rows",
			edit: func(t *testing.T, cat *adminmut.Catalog) {
				editColumn(t, cat, "workflow_work_items", "updated_at", func(c *adminmut.CatalogColumn) { c.Type = "pg_catalog.timestamp" })
			},
			verdict: adminmut.SchemaIncompatible,
			want: []adminmut.SchemaFinding{{
				Kind: adminmut.FindingColumnType, Schema: "public", Relation: "workflow_work_items", Column: "updated_at",
				Expected: "pg_catalog.timestamptz", Actual: "pg_catalog.timestamp",
			}},
		},
		{
			name: "only the missing privilege of a column",
			edit: func(t *testing.T, cat *adminmut.Catalog) {
				editColumn(t, cat, "workflow_work_items", "status", func(c *adminmut.CatalogColumn) { c.Update = false })
			},
			verdict: adminmut.SchemaIncompatible,
			want: []adminmut.SchemaFinding{{
				Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Relation: "workflow_work_items", Column: "status",
				Privilege: adminmut.PrivilegeUpdate,
			}},
		},
		{
			name: "an unheld privilege (a NULL answer) and an ungranted one are both missing",
			edit: func(t *testing.T, cat *adminmut.Catalog) {
				editColumn(t, cat, "collector_instances", "enabled", func(c *adminmut.CatalogColumn) {
					*c = adminmut.CatalogColumn{Schema: c.Schema, Relation: c.Relation, Column: c.Column, Type: c.Type}
				})
			},
			verdict: adminmut.SchemaIncompatible,
			want: []adminmut.SchemaFinding{{
				Kind: adminmut.FindingPrivilegeMissing, Schema: "public", Relation: "collector_instances", Column: "enabled",
				Privilege: adminmut.PrivilegeSelect,
			}},
		},
		{
			name: "extra columns and privileges are ignored",
			edit: func(_ *testing.T, cat *adminmut.Catalog) {
				cat.Columns = append(cat.Columns,
					adminmut.CatalogColumn{Schema: "public", Relation: "workflow_work_items", Column: "brand_new", Type: "pg_catalog.text"},
					adminmut.CatalogColumn{Schema: "public", Relation: "workflow_work_items", Column: "brand_new_required", Type: "pg_catalog.text", Required: true},
				)
			},
			verdict: adminmut.SchemaCompatible,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cat := compatibleCatalog()
			tc.edit(t, &cat)
			requireFindings(t, adminmut.Evaluate(probedGrants(retireGrants(t)), cat, expected), tc.verdict, tc.want...)
		})
	}
}

func TestEvaluateColumnRequiredOnlyForInsertRows(t *testing.T) {
	expected := adminmut.ExpectedMigrations()
	required := adminmut.CatalogColumn{Schema: "public", Relation: "governance_audit_events", Column: "new_required", Type: "pg_catalog.text", Required: true}

	cat := compatibleCatalog()
	cat.Columns = append(cat.Columns, required)
	requireFindings(t, adminmut.Evaluate(probedGrants(adminmut.AuditAppendGrants()), cat, expected), adminmut.SchemaIncompatible,
		adminmut.SchemaFinding{Kind: adminmut.FindingColumnRequired, Schema: "public", Relation: "governance_audit_events", Column: "new_required"})

	defaulted := required
	defaulted.Required = false
	cat = compatibleCatalog()
	cat.Columns = append(cat.Columns, defaulted)
	requireFindings(t, adminmut.Evaluate(probedGrants(adminmut.AuditAppendGrants()), cat, expected), adminmut.SchemaCompatible)

	// The retire role updates but never inserts, so a required column on a
	// table it touches is no finding.
	onUpdated := required
	onUpdated.Relation = "workflow_work_items"
	cat = compatibleCatalog()
	cat.Columns = append(cat.Columns, onUpdated)
	requireFindings(t, adminmut.Evaluate(probedGrants(retireGrants(t)), cat, expected), adminmut.SchemaCompatible)
}

// TestEvaluateEveryPrivilegeUnit removes each privilege unit of every
// manifest from the catalog in turn and expects exactly that finding, so
// every Privilege constant a manifest uses is checked.
func TestEvaluateEveryPrivilegeUnit(t *testing.T) {
	expected := adminmut.ExpectedMigrations()
	manifests := [][]adminmut.Grant{adminmut.AuditAppendGrants(), adminmut.CollectorFailureReadGrants()}
	for _, op := range adminmut.Operations() {
		manifests = append(manifests, op.Grants)
	}
	seen := map[adminmut.Privilege]bool{}
	for _, grants := range manifests {
		probed := probedGrants(grants)
		for _, unit := range columnUnits(probed) {
			g := probed[unit.row]
			seen[g.Privilege] = true
			t.Run(unit.label(probed), func(t *testing.T) {
				cat := compatibleCatalog()
				want := adminmut.SchemaFinding{Kind: adminmut.FindingPrivilegeMissing, Schema: g.Schema, Privilege: g.Privilege}
				switch {
				case g.Kind == adminmut.ObjectSchema:
					cat.Schemas[g.Schema] = adminmut.SchemaState{Present: true}
				case g.Kind == adminmut.ObjectSequence:
					want.Relation = g.Table
					cat.Sequences = []adminmut.CatalogSequence{{Schema: g.Schema, Name: g.Table}}
				case g.Privilege == adminmut.PrivilegeDelete:
					want.Relation = g.Table
					revokeTableDelete(&cat, g.Table)
				default:
					want.Relation, want.Column = g.Table, unit.column
					editColumn(t, &cat, g.Table, unit.column, func(c *adminmut.CatalogColumn) {
						switch g.Privilege {
						case adminmut.PrivilegeSelect:
							c.Select = false
						case adminmut.PrivilegeInsert:
							c.Insert = false
						case adminmut.PrivilegeUpdate:
							c.Update = false
						default:
							t.Fatalf("no catalog flag for privilege %q", g.Privilege)
						}
					})
				}
				readable := adminmut.LedgerReadable(cat)
				cat.LedgerRead = readable
				if !readable {
					cat.Ledger = nil
				}
				report := adminmut.Evaluate(probed, cat, expected)
				requireFindings(t, report, adminmut.SchemaIncompatible, want)
			})
		}
	}
	for _, p := range []adminmut.Privilege{
		adminmut.PrivilegeUsage, adminmut.PrivilegeSelect, adminmut.PrivilegeInsert, adminmut.PrivilegeUpdate, adminmut.PrivilegeDelete,
	} {
		if !seen[p] {
			t.Errorf("no manifest unit exercises privilege %s", p)
		}
	}
}

// TestLedgerUnreadableIsIncompatible proves each condition that keeps the
// probe from reading the ledger also leaves an incompatible finding naming
// it.
func TestLedgerUnreadableIsIncompatible(t *testing.T) {
	expected := adminmut.ExpectedMigrations()
	if !adminmut.LedgerReadable(compatibleCatalog()) {
		t.Fatal("a compatible catalog must make the ledger readable")
	}
	for name, edit := range map[string]func(*testing.T, *adminmut.Catalog){
		"no schema": func(_ *testing.T, c *adminmut.Catalog) { delete(c.Schemas, "public") },
		"no usage":  func(_ *testing.T, c *adminmut.Catalog) { c.Schemas["public"] = adminmut.SchemaState{Present: true} },
		"no relation": func(_ *testing.T, c *adminmut.Catalog) {
			dropColumns(c, func(x adminmut.CatalogColumn) bool { return x.Relation == ledgerTable })
		},
		"no column": func(_ *testing.T, c *adminmut.Catalog) {
			dropColumns(c, func(x adminmut.CatalogColumn) bool { return x.Relation == ledgerTable && x.Column == "variant" })
		},
		"wrong type": func(t *testing.T, c *adminmut.Catalog) {
			editColumn(t, c, ledgerTable, "path", func(x *adminmut.CatalogColumn) { x.Type = "pg_catalog.int4" })
		},
		"no select": func(t *testing.T, c *adminmut.Catalog) {
			editColumn(t, c, ledgerTable, "checksum_sha256", func(x *adminmut.CatalogColumn) { x.Select = false })
		},
	} {
		t.Run(name, func(t *testing.T) {
			cat := compatibleCatalog()
			edit(t, &cat)
			if adminmut.LedgerReadable(cat) {
				t.Fatal("ledger reads as readable")
			}
			cat.LedgerRead, cat.Ledger = false, nil
			report := adminmut.Evaluate(probedGrants(adminmut.AuditAppendGrants()), cat, expected)
			if report.LedgerRead || report.Verdict() != adminmut.SchemaIncompatible {
				t.Fatalf("report %+v: want an unread ledger and an incompatible verdict", report)
			}
			if !slices.ContainsFunc(report.Findings, func(f adminmut.SchemaFinding) bool { return f.Verdict() == adminmut.SchemaIncompatible }) {
				t.Fatalf("no incompatible finding explains the unread ledger: %+v", report.Findings)
			}
		})
	}
}

func TestEvaluateLedger(t *testing.T) {
	expected := adminmut.ExpectedMigrations()
	last := expected[len(expected)-1]
	grants := probedGrants(adminmut.AuditAppendGrants())
	ledgerIndex := func(t *testing.T, cat *adminmut.Catalog, path string) int {
		t.Helper()
		i := slices.IndexFunc(cat.Ledger, func(r adminmut.LedgerRow) bool { return r.Path == path })
		if i < 0 {
			t.Fatalf("ledger has no row for %s", path)
		}
		return i
	}

	t.Run("missing migration", func(t *testing.T) {
		cat := compatibleCatalog()
		cat.Ledger = slices.Delete(cat.Ledger, ledgerIndex(t, &cat, last.Path), ledgerIndex(t, &cat, last.Path)+1)
		report := adminmut.Evaluate(grants, cat, expected)
		requireFindings(t, report, adminmut.SchemaIncompatible, adminmut.SchemaFinding{Kind: adminmut.FindingMigrationMissing, Migration: last.Path})
		if report.MigrationsMissing != 1 {
			t.Fatalf("MigrationsMissing = %d, want 1", report.MigrationsMissing)
		}
	})
	t.Run("non-full variant only counts as applied", func(t *testing.T) {
		cat := compatibleCatalog()
		cat.Ledger[ledgerIndex(t, &cat, last.Path)] = adminmut.LedgerRow{Path: last.Path, Variant: "deferred", Checksum: "other"}
		requireFindings(t, adminmut.Evaluate(grants, cat, expected), adminmut.SchemaCompatible)
	})
	t.Run("changed full checksum is unknown", func(t *testing.T) {
		cat := compatibleCatalog()
		cat.Ledger[ledgerIndex(t, &cat, last.Path)].Checksum = "edited"
		requireFindings(t, adminmut.Evaluate(grants, cat, expected), adminmut.SchemaUnknown,
			adminmut.SchemaFinding{Kind: adminmut.FindingMigrationChanged, Migration: last.Path})
	})
	t.Run("superseded checksum alias is accepted", func(t *testing.T) {
		const path = "go/internal/storage/postgres/migrations/093_cross_scope_completion_queue.sql"
		const shipped = "c95cae2762bd4d0d42da4720eb0ad5545d2d032914bded15a65ab01acb92ce42"
		const alias = "6cdb3e58545d3cbf13649402549ee7c1e577f99666bc2a5e0e87c1b9d0735e50"
		if !adminmut.IsSupersededChecksum(path, "full", alias, shipped) {
			t.Fatalf("fixture alias is no longer accepted for %s; pick a current entry of the alias table", path)
		}
		synExpected := append(slices.Clone(expected), adminmut.ExpectedMigration{Path: path, Checksum: shipped})
		cat := compatibleCatalog()
		cat.Ledger = append(cat.Ledger, adminmut.LedgerRow{Path: path, Variant: "full", Checksum: alias})
		requireFindings(t, adminmut.Evaluate(grants, cat, synExpected), adminmut.SchemaCompatible)
	})
	t.Run("newer additive path is compatible", func(t *testing.T) {
		cat := compatibleCatalog()
		cat.Ledger = append(cat.Ledger, adminmut.LedgerRow{Path: "go/internal/storage/postgres/migrations/999_future.sql", Variant: "full", Checksum: "x"})
		report := adminmut.Evaluate(grants, cat, expected)
		requireFindings(t, report, adminmut.SchemaCompatible)
		if report.MigrationsUnrecognized != 1 {
			t.Fatalf("MigrationsUnrecognized = %d, want 1", report.MigrationsUnrecognized)
		}
	})
	t.Run("caps missing and floor findings per kind and keeps full totals", func(t *testing.T) {
		const n = 20
		synExpected := make([]adminmut.ExpectedMigration, 0, n+2)
		cat := compatibleCatalog()
		cat.Ledger = nil
		for i := range n + 2 {
			p := fmt.Sprintf("go/internal/storage/postgres/migrations/%03d_fixture.sql", i+1)
			sum := strings.Repeat("a", 64)
			synExpected = append(synExpected, adminmut.ExpectedMigration{Path: p, Checksum: sum})
			if i >= n {
				cat.Ledger = append(cat.Ledger, adminmut.LedgerRow{Path: p, Variant: "full", Checksum: sum})
			}
		}
		for i := range n {
			cat.Ledger = append(cat.Ledger,
				adminmut.LedgerRow{Path: fmt.Sprintf("future/%03d.sql", i), Variant: "full", Checksum: "x"},
				adminmut.LedgerRow{Path: fmt.Sprintf("breaking/%03d.sql", i), Variant: adminmut.IncompatibleFloorVariant, Checksum: "brk"},
			)
		}
		report := adminmut.Evaluate(grants, cat, synExpected)
		if report.MigrationsMissing != n || report.MigrationsUnrecognized != n {
			t.Fatalf("totals missing=%d unrecognized=%d, want %d each", report.MigrationsMissing, report.MigrationsUnrecognized, n)
		}
		var missing, floors []string
		for _, f := range report.Findings {
			switch f.Kind {
			case adminmut.FindingMigrationMissing:
				missing = append(missing, f.Migration)
			case adminmut.FindingIncompatibleFloor:
				floors = append(floors, f.Migration)
			}
		}
		if len(missing) != adminmut.MaxMigrationFindings || len(floors) != adminmut.MaxMigrationFindings {
			t.Fatalf("findings missing=%d floors=%d, want %d each", len(missing), len(floors), adminmut.MaxMigrationFindings)
		}
		for i := range missing {
			if missing[i] != synExpected[i].Path {
				t.Fatalf("missing finding %d = %s, want embed order %s", i, missing[i], synExpected[i].Path)
			}
		}
		if report.Verdict() != adminmut.SchemaIncompatible {
			t.Fatalf("verdict = %q, want incompatible", report.Verdict())
		}
	})
}

func TestEvaluateLedgerCapsChangedFindingsAndKeepsFullTotal(t *testing.T) {
	const n = 20
	expected := make([]adminmut.ExpectedMigration, 0, n+2)
	cat := compatibleCatalog()
	cat.Ledger = nil
	for i := range n + 2 {
		p := fmt.Sprintf("go/internal/storage/postgres/migrations/%03d_fixture.sql", i+1)
		sum := strings.Repeat("a", 64)
		expected = append(expected, adminmut.ExpectedMigration{Path: p, Checksum: sum})
		cat.Ledger = append(cat.Ledger, adminmut.LedgerRow{Path: p, Variant: "full", Checksum: sum})
	}
	changed := map[string]bool{}
	for i := range cat.Ledger {
		if i < n && cat.Ledger[i].Variant == "full" {
			cat.Ledger[i].Checksum = "edited"
			changed[cat.Ledger[i].Path] = true
		}
	}
	if len(changed) != n {
		t.Fatalf("fixture changed %d checksums, want %d", len(changed), n)
	}
	report := adminmut.Evaluate(probedGrants(adminmut.AuditAppendGrants()), cat, expected)
	if report.MigrationsChanged != n {
		t.Fatalf("MigrationsChanged = %d, want the full total %d", report.MigrationsChanged, n)
	}
	got := 0
	for _, f := range report.Findings {
		if f.Kind == adminmut.FindingMigrationChanged {
			got++
		}
	}
	if got != adminmut.MaxMigrationFindings {
		t.Fatalf("changed findings = %d, want the cap %d", got, adminmut.MaxMigrationFindings)
	}
	if report.MigrationsMissing != 0 || report.MigrationsUnrecognized != 0 {
		t.Fatalf("totals missing=%d unrecognized=%d, want 0 each", report.MigrationsMissing, report.MigrationsUnrecognized)
	}
	if report.Verdict() != adminmut.SchemaUnknown {
		t.Fatalf("verdict = %q, want unknown", report.Verdict())
	}
}

func TestEvaluateIsDeterministic(t *testing.T) {
	cat := compatibleCatalog()
	dropColumns(&cat, func(c adminmut.CatalogColumn) bool { return c.Relation == "collector_instances" })
	editColumn(t, &cat, "workflow_work_items", "status", func(c *adminmut.CatalogColumn) { c.Select, c.Update = false, false })
	editColumn(t, &cat, "workflow_work_items", "attempt_count", func(c *adminmut.CatalogColumn) { c.Type = "pg_catalog.int8" })
	cat.Ledger = append(cat.Ledger,
		adminmut.LedgerRow{Path: "future/b.sql", Variant: adminmut.IncompatibleFloorVariant, Checksum: "brk"},
		adminmut.LedgerRow{Path: "future/a.sql", Variant: adminmut.IncompatibleFloorVariant, Checksum: "brk"},
	)
	first := adminmut.Evaluate(probedGrants(retireGrants(t)), cat, adminmut.ExpectedMigrations())
	for range 20 {
		again := adminmut.Evaluate(probedGrants(retireGrants(t)), cat, adminmut.ExpectedMigrations())
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("reports differ:\n%+v\n%+v", first, again)
		}
	}
	kinds := []adminmut.SchemaFindingKind{}
	for _, f := range first.Findings {
		kinds = append(kinds, f.Kind)
	}
	want := []adminmut.SchemaFindingKind{
		adminmut.FindingRelationMissing, adminmut.FindingColumnType, adminmut.FindingPrivilegeMissing,
		adminmut.FindingPrivilegeMissing, adminmut.FindingIncompatibleFloor, adminmut.FindingIncompatibleFloor,
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("finding kinds in order %v, want %v", kinds, want)
	}
	if first.Findings[4].Migration != "future/a.sql" {
		t.Fatalf("incompatible floor paths are not sorted: %+v", first.Findings[4:])
	}
}
