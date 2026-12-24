// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"slices"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// headerKeyedOperations take the optional Idempotency-Key header, which core
// claims on the shared admin_replay_requests ledger when it is present.
var headerKeyedOperations = []adminmut.OperationID{adminmut.Backfill, adminmut.DeadLetter, adminmut.Skip, adminmut.Reindex}

// TestHeaderKeyedOperationsEndWithTheLedgerRows pins the ledger rows of the
// four header-keyed manifests: dead_letter, skip, and reindex end with exactly
// replay's three admin_replay_requests rows (including CAS reclaim UPDATE
// columns), while backfill ends with the no-reclaim variant (same INSERT and
// SELECT, UPDATE without created_at and reason_code). None holds another
// ledger row or names a Trigger or RetiredBy.
func TestHeaderKeyedOperationsEndWithTheLedgerRows(t *testing.T) {
	t.Parallel()
	var ledger []adminmut.Grant
	for _, g := range operationGrants(t, adminmut.Replay) {
		if g.Table == replayLedgerTable {
			ledger = append(ledger, g)
		}
	}
	if len(ledger) != 3 {
		t.Fatalf("replay has %d %s rows, want 3", len(ledger), replayLedgerTable)
	}
	noReclaimLedger := make([]adminmut.Grant, len(ledger))
	for i, g := range ledger {
		g.Columns = slices.Clone(g.Columns)
		if g.Privilege == adminmut.PrivilegeUpdate {
			g.Columns = slices.DeleteFunc(g.Columns, func(c string) bool {
				return c == "created_at" || c == "reason_code"
			})
		}
		noReclaimLedger[i] = g
	}
	for _, id := range headerKeyedOperations {
		grants := operationGrants(t, id)
		wantLedger := ledger
		if id == adminmut.Backfill {
			wantLedger = noReclaimLedger
		}
		if len(grants) < len(wantLedger)+2 {
			t.Fatalf("%s has %d rows, want USAGE, its own rows and the ledger", id, len(grants))
		}
		head, tail := grants[:len(grants)-len(wantLedger)], grants[len(grants)-len(wantLedger):]
		if !slices.EqualFunc(tail, wantLedger, sameGrant) {
			t.Fatalf("%s ends with %+v, want the ledger rows %+v", id, tail, wantLedger)
		}
		for _, g := range grants {
			if g.Trigger != "" || g.RetiredBy != "" {
				t.Fatalf("%s row %s %s names Trigger %q RetiredBy %q; no trigger needs a privilege", id, g.Privilege, g.Table, g.Trigger, g.RetiredBy)
			}
		}
		for _, g := range head {
			if g.Table == replayLedgerTable {
				t.Fatalf("%s holds a second %s %s row", id, g.Privilege, replayLedgerTable)
			}
		}
	}
}

// TestOnlyCatalogMatchersReadAPayloadColumn keeps payload reads to the rows
// core's repository catalog matcher needs (the ingestion_scopes SELECT of
// reindex and of repository_retirements, the two operations that resolve
// repository selectors) plus, since #10822 S1, repository_retirements'
// fact_records SELECT for the in-fence graph capture's repository-fact
// root read. No other row may read a payload column.
func TestOnlyCatalogMatchersReadAPayloadColumn(t *testing.T) {
	t.Parallel()
	var readers []string
	for _, op := range adminmut.Operations() {
		for _, g := range op.Grants {
			if g.Privilege == adminmut.PrivilegeSelect && slices.Contains(g.Columns, payloadField) {
				readers = append(readers, string(op.ID)+":"+g.Table)
			}
		}
	}
	want := []string{
		string(adminmut.Reindex) + ":ingestion_scopes",
		string(adminmut.RepositoryRetirements) + ":ingestion_scopes",
		string(adminmut.RepositoryRetirements) + ":fact_records",
	}
	if !slices.Equal(readers, want) {
		t.Fatalf("SELECT(%s) rows = %v, want exactly %v", payloadField, readers, want)
	}
}

// TestBackfillHoldsOnlyItsInsert pins backfill's reach: besides USAGE and
// the ledger, one INSERT on fact_backfill_requests and nothing else.
func TestBackfillHoldsOnlyItsInsert(t *testing.T) {
	t.Parallel()
	var own []adminmut.Grant
	for _, g := range operationGrants(t, adminmut.Backfill) {
		if g.Kind == adminmut.ObjectTable && g.Table != replayLedgerTable {
			own = append(own, g)
		}
	}
	if len(own) != 1 || own[0].Table != "fact_backfill_requests" || own[0].Privilege != adminmut.PrivilegeInsert {
		t.Fatalf("backfill's own rows = %+v, want one INSERT on fact_backfill_requests", own)
	}
}
