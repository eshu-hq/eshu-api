// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"slices"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// sensitiveTables carry operator text or collector configuration; any grant
// on them must name columns.
var sensitiveTables = []string{"collector_instances", "workflow_work_items"}

// forbiddenSelectColumns must never be readable by an operation role.
var forbiddenSelectColumns = []string{"configuration", "last_failure_message", "last_failure_status_code"}

const auditTable = "governance_audit_events"

func TestOperationsListsOnlyProvenOperations(t *testing.T) {
	t.Parallel()
	// One row per operation, in registry order: the satellite adminwrite
	// order. Each name is the satellite adminwrite name; every operation is
	// POST. Refinalize is the one that appends no audit event.
	want := []struct {
		id     adminmut.OperationID
		name   string
		path   string
		audits bool
	}{
		{adminmut.WorkflowRetireUnclaimed, "workflow_retire_unclaimed", "/api/v0/admin/workflow-retire-unclaimed", true},
		{adminmut.CollectorFailuresAcknowledge, "collector_failures_acknowledge", "/api/v0/admin/collector-failures/acknowledge", true},
		{adminmut.Replay, "replay", "/api/v0/admin/replay", true},
		{adminmut.Reopen, "reopen", "/api/v0/admin/reopen", true},
		{adminmut.Refinalize, "refinalize", "/api/v0/admin/refinalize", false},
		{adminmut.RecoverGenerations, "recover_generations", "/api/v0/admin/recover-generations", true},
		{adminmut.Backfill, "backfill", "/api/v0/admin/backfill", true},
		{adminmut.DeadLetter, "dead_letter", "/api/v0/admin/dead-letter", true},
		{adminmut.Skip, "skip", "/api/v0/admin/skip", true},
		{adminmut.Reindex, "reindex", "/api/v0/admin/reindex", true},
		{adminmut.RepositoryRetirements, "repository_retirements", "/api/v0/admin/repository-retirements", true},
		{adminmut.ScopeRetirements, "scope_retirements", "/api/v0/admin/scope-retirements", true},
		{adminmut.NVDBaselineTripClose, "nvd_baseline_trip_close", "/api/v0/admin/nvd-baseline-trip/close", true},
	}
	ops := adminmut.Operations()
	if len(ops) != len(want) {
		t.Fatalf("Operations() has %d entries, want %d (only operations with a live least-privilege proof)", len(ops), len(want))
	}
	for i, w := range want {
		op := ops[i]
		if op.ID != w.id || string(op.ID) != w.name {
			t.Fatalf("operation %d id = %q, want %q (the satellite adminwrite name)", i, op.ID, w.name)
		}
		if op.Method != "POST" || op.Path != w.path {
			t.Fatalf("%s route = %s %s, want POST %s", op.ID, op.Method, op.Path, w.path)
		}
		if op.Audits != w.audits {
			t.Fatalf("%s Audits = %t, want %t (whether core's handler appends governance audit events)", op.ID, op.Audits, w.audits)
		}
	}
}

func TestOperationManifestsFollowGrantRules(t *testing.T) {
	t.Parallel()
	seen := map[adminmut.OperationID]bool{}
	for _, op := range adminmut.Operations() {
		if seen[op.ID] {
			t.Fatalf("duplicate operation id %q", op.ID)
		}
		seen[op.ID] = true
		if len(op.Grants) == 0 {
			t.Fatalf("operation %q has no grants", op.ID)
		}
		checkManifestRules(t, string(op.ID), op.Grants)
		for _, g := range op.Grants {
			if g.Table == auditTable {
				t.Fatalf("operation %q grants %s on %s; audit appends use the separate audit role", op.ID, g.Privilege, auditTable)
			}
		}
	}
}

func TestAuditAppendGrantsTouchOnlyTheAuditTable(t *testing.T) {
	t.Parallel()
	grants := adminmut.AuditAppendGrants()
	if len(grants) == 0 {
		t.Fatal("AuditAppendGrants() is empty")
	}
	checkManifestRules(t, "audit_append", grants)
	hasInsert := false
	for _, g := range grants {
		if g.Kind == adminmut.ObjectTable && g.Table != auditTable {
			t.Fatalf("audit role grant on %s; it may hold only %s", g.Table, auditTable)
		}
		if g.Trigger != "" {
			t.Fatalf("audit grant names trigger %q; %s has no trigger", g.Trigger, auditTable)
		}
		if g.Privilege == adminmut.PrivilegeInsert {
			hasInsert = true
		}
	}
	if !hasInsert {
		t.Fatal("audit role must hold INSERT on the audit table")
	}
}

// checkManifestRules applies the package invariants to one manifest: every
// row renders, one row per (object, privilege), sorted unique columns,
// column-level grants on tables except table-level DELETE, a schema USAGE
// row, and the sensitive-table rule.
func checkManifestRules(t *testing.T, name string, grants []adminmut.Grant) {
	t.Helper()
	type key struct {
		kind          adminmut.ObjectKind
		schema, table string
		privilege     adminmut.Privilege
	}
	rows := map[key]bool{}
	hasUsage := false
	for _, g := range grants {
		if _, err := g.Statement("manifest_check"); err != nil {
			t.Fatalf("%s: grant %+v does not render: %v", name, g, err)
		}
		k := key{g.Kind, g.Schema, g.Table, g.Privilege}
		if rows[k] {
			t.Fatalf("%s: two rows for %s %s.%s; merge them", name, g.Privilege, g.Schema, g.Table)
		}
		rows[k] = true
		if g.Kind == adminmut.ObjectSchema {
			hasUsage = true
			continue
		}
		if !slices.IsSorted(g.Columns) || len(slices.Compact(slices.Clone(g.Columns))) != len(g.Columns) {
			t.Fatalf("%s: columns of %s %s are not sorted and unique: %v", name, g.Privilege, g.Table, g.Columns)
		}
		if slices.Contains(sensitiveTables, g.Table) && (len(g.Columns) == 0 || g.Privilege == adminmut.PrivilegeDelete) {
			t.Fatalf("%s: %s on sensitive table %s must be column-level", name, g.Privilege, g.Table)
		}
		if g.Privilege == adminmut.PrivilegeSelect {
			for _, c := range g.Columns {
				if slices.Contains(forbiddenSelectColumns, c) {
					t.Fatalf("%s: SELECT on %s.%s is forbidden", name, g.Table, c)
				}
			}
		}
	}
	if !hasUsage {
		t.Fatalf("%s: no schema USAGE row", name)
	}
}

func TestRegistryReturnsCopies(t *testing.T) {
	t.Parallel()
	ops := adminmut.Operations()
	original := ops[0].Grants[1].Columns[0]
	ops[0].Grants[1].Columns[0] = "tampered"
	ops[0].Grants[0].Schema = "tampered"
	ops[0].Grants = ops[0].Grants[:0]
	again := adminmut.Operations()
	if again[0].Grants[1].Columns[0] != original || again[0].Grants[0].Schema == "tampered" || len(again[0].Grants) == 0 {
		t.Fatal("Operations() shares backing arrays with the registry")
	}

	audit := adminmut.AuditAppendGrants()
	originalAudit := audit[1].Columns[0]
	audit[1].Columns[0] = "tampered"
	if adminmut.AuditAppendGrants()[1].Columns[0] != originalAudit {
		t.Fatal("AuditAppendGrants() shares backing arrays with the manifest")
	}
}

func TestLiveScenarioCoverage(t *testing.T) {
	t.Parallel()
	ops := adminmut.Operations()
	if missing, extra := scenarioCoverageGaps(ops, liveScenarios); len(missing) != 0 || len(extra) != 0 {
		t.Fatalf("live scenario table out of step with Operations(): missing %v, extra %v", missing, extra)
	}
	seeded := append(slices.Clone(ops), adminmut.Operation{ID: "seeded_unproven_operation"})
	missing, _ := scenarioCoverageGaps(seeded, liveScenarios)
	if !slices.Equal(missing, []adminmut.OperationID{"seeded_unproven_operation"}) {
		t.Fatalf("coverage guard missed a registry row with no live scenario: missing %v", missing)
	}
	_, extra := scenarioCoverageGaps(nil, liveScenarios)
	if len(extra) != len(liveScenarios) {
		t.Fatalf("coverage guard missed a scenario with no registry row: extra %v", extra)
	}
}

// deleteTables are the tables the refinalize manifests may hold table-level
// DELETE on: the three core's refinalize transaction deletes from.
var deleteTables = []string{"fact_work_items", "graph_projection_phase_state", "shared_projection_acceptance"}

// retirementDeleteTables is the one table the retirement manifest holds
// table-level DELETE on: the fence deletes the retiring scopes' reindex
// requests (#10822 S5; the purge deletes moved to the reducer runner).
var retirementDeleteTables = []string{"repository_reindex_requests"}

// TestDeleteRowsOnlyWhereCoreDeletes keeps table-level DELETE to the three
// operations whose core statements delete: the two that run core's
// refinalize transaction, on exactly its three tables, and the retirement,
// on exactly its one fence table.
func TestDeleteRowsOnlyWhereCoreDeletes(t *testing.T) {
	t.Parallel()
	for _, op := range adminmut.Operations() {
		var tables []string
		for _, g := range op.Grants {
			if g.Privilege == adminmut.PrivilegeDelete {
				tables = append(tables, g.Table)
			}
		}
		slices.Sort(tables)
		switch op.ID {
		case adminmut.Refinalize, adminmut.RecoverGenerations:
			if !slices.Equal(tables, deleteTables) {
				t.Fatalf("%s DELETE rows on %v, want exactly %v", op.ID, tables, deleteTables)
			}
		case adminmut.RepositoryRetirements:
			if len(retirementDeleteTables) != 1 || !slices.Equal(tables, retirementDeleteTables) {
				t.Fatalf("%s DELETE rows on %v, want exactly the %d tables %v", op.ID, tables, len(retirementDeleteTables), retirementDeleteTables)
			}
		default:
			if len(tables) != 0 {
				t.Fatalf("%s holds DELETE on %v; only refinalize, recover_generations and repository_retirements delete", op.ID, tables)
			}
		}
	}
	for _, g := range adminmut.AuditAppendGrants() {
		if g.Privilege == adminmut.PrivilegeDelete {
			t.Fatalf("audit role holds DELETE on %s", g.Table)
		}
	}
}

// TestRecoverGenerationsIsRefinalizePlusTheLedger pins how the two
// manifests relate: refinalize holds nothing on the ledger, and
// recover_generations is refinalize's rows followed by the ledger rows
// replay and reopen hold.
func TestRecoverGenerationsIsRefinalizePlusTheLedger(t *testing.T) {
	t.Parallel()
	refinalize := operationGrants(t, adminmut.Refinalize)
	for _, g := range refinalize {
		if g.Table == replayLedgerTable {
			t.Fatalf("refinalize grants %s on %s; it claims no key", g.Privilege, replayLedgerTable)
		}
		if g.Trigger != "" || g.RetiredBy != "" {
			t.Fatalf("refinalize row %s %s names Trigger %q RetiredBy %q; no trigger needs a privilege", g.Privilege, g.Table, g.Trigger, g.RetiredBy)
		}
	}
	var ledger []adminmut.Grant
	for _, g := range operationGrants(t, adminmut.Replay) {
		if g.Table == replayLedgerTable {
			ledger = append(ledger, g)
		}
	}
	want := slices.Concat(refinalize, ledger)
	if got := operationGrants(t, adminmut.RecoverGenerations); !slices.EqualFunc(got, want, sameGrant) {
		t.Fatalf("recover_generations grants:\n got  %+v\n want %+v", got, want)
	}
}

func sameGrant(a, b adminmut.Grant) bool {
	return a.Kind == b.Kind && a.Schema == b.Schema && a.Table == b.Table && a.Privilege == b.Privilege &&
		slices.Equal(a.Columns, b.Columns) && a.Trigger == b.Trigger && a.RetiredBy == b.RetiredBy
}
