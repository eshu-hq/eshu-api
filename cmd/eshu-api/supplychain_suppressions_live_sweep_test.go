// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// L-SUPPRESS necessity sweeps (eshu-hq/eshu-api#443): every census
// (table, column, privilege) triple of the writer role is proven
// necessary twice — once against the boot probe (a role missing
// the triple never probes compatible, so the lane stays on its
// local 503) and once against execution (revoking the triple from
// the live writer role degrades the upsert itself). A triple that
// survives either sweep is census the role does not need and the
// manifest must shrink.

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// suppCensusTriple is one (table, column, privilege) census unit.
type suppCensusTriple struct {
	table     string
	privilege coreserve.AdminMutationPrivilege
	column    string
}

// suppCensusTriples flattens the manifest to its census units.
func suppCensusTriples(manifest []coreserve.AdminMutationGrant) []suppCensusTriple {
	var out []suppCensusTriple
	for _, g := range manifest {
		for _, c := range g.Columns {
			out = append(out, suppCensusTriple{table: g.Table, privilege: g.Privilege, column: c})
		}
	}
	return out
}

// requireSuppressionProbeSweep proves the dest-owned probe judges
// every census triple with its own privilege: one role holding the
// full manifest loses exactly one triple at a time (revoke, probe,
// re-grant — one role for the whole sweep so the leg stays lean),
// and each probe must file not-compatible naming that triple.
func requireSuppressionProbeSweep(t *testing.T, db *retireLiveDB, manifest []coreserve.AdminMutationGrant) {
	t.Helper()
	weak := db.createLoginRole(t, "spw", pgpools.AdminWriteGrants(true))
	roleDB, err := sql.Open("pgx", db.roleDSN(weak, "auto"))
	if err != nil {
		t.Fatalf("open probe role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	if report, err := pgpools.ProbeAdminWrite(context.Background(), roleDB, true); err != nil || report.Verdict != pgpools.VerdictCompatible {
		t.Fatalf("full-manifest probe = (%v, %v), want compatible before the sweep", report, err)
	}
	for _, triple := range suppCensusTriples(manifest) {
		db.exec(t, fmt.Sprintf(`REVOKE %s (%s) ON TABLE "public".%q FROM "%s"`, triple.privilege, triple.column, triple.table, weak.name))
		report, err := pgpools.ProbeAdminWrite(context.Background(), roleDB, true)
		stmt, gerr := (coreserve.AdminMutationGrant{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     triple.table,
			Privilege: triple.privilege,
			Columns:   []string{triple.column},
		}).Statement(weak.name)
		if gerr != nil {
			t.Fatalf("render re-grant for %v: %v", triple, gerr)
		}
		db.exec(t, stmt)
		if err != nil {
			t.Errorf("drop %s.%s %s: probe error = %v, want a verdict", triple.table, triple.column, triple.privilege, err)
			continue
		}
		want := fmt.Sprintf("%s.%s %s", triple.table, triple.column, triple.privilege)
		if report.Verdict == pgpools.VerdictCompatible || !slices.Contains(report.Missing, want) {
			t.Errorf("drop %s: verdict = %s missing %v, want not-compatible naming the triple", want, report.Verdict, report.Missing)
		}
	}
	if report, err := pgpools.ProbeAdminWrite(context.Background(), roleDB, true); err != nil || report.Verdict != pgpools.VerdictCompatible {
		t.Fatalf("after the sweep, full-manifest probe = (%v, %v), want compatible (a re-grant was missed)", report, err)
	}
}

// requireSuppressionExecutionSweep proves every census triple is
// executed: with the lane booted write-ready over the full writer
// role, revoking one triple and replaying create → identical
// repeat → mutated payload from a reset scope must degrade at
// least one step (never the full 201/200/201 sequence). Each
// triple is re-granted before the next, and a final full-role
// upsert proves the sweep left the role whole.
func requireSuppressionExecutionSweep(t *testing.T, db *retireLiveDB, writer liveRole, manifest []coreserve.AdminMutationGrant, handler http.Handler) {
	t.Helper()
	grant := func(triple suppCensusTriple) {
		stmt, err := (coreserve.AdminMutationGrant{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     triple.table,
			Privilege: triple.privilege,
			Columns:   []string{triple.column},
		}).Statement(writer.name)
		if err != nil {
			t.Fatalf("render re-grant for %v: %v", triple, err)
		}
		db.exec(t, stmt)
	}
	for i, triple := range suppCensusTriples(manifest) {
		suppReset(t, db)
		db.exec(t, fmt.Sprintf(`REVOKE %s (%s) ON TABLE "public".%q FROM "%s"`, triple.privilege, triple.column, triple.table, writer.name))
		id := fmt.Sprintf("sweep-%d", i)
		degraded := false
		if rec := suppPostLive(handler, "key", suppLivePath, suppBody(id, "sweep"), ""); rec.Code != http.StatusCreated {
			degraded = true
		} else if rec := suppPostLive(handler, "key", suppLivePath, suppBody(id, "sweep"), ""); rec.Code != http.StatusOK {
			degraded = true
		} else if rec := suppPostLive(handler, "key", suppLivePath, suppBody(id, "sweep-mutated"), ""); rec.Code != http.StatusCreated {
			degraded = true
		}
		grant(triple)
		if !degraded {
			t.Errorf("revoke %s (%s) on %s: create/repeat/mutate all served — the census grants a privilege the upsert never executes", triple.privilege, triple.column, triple.table)
		}
	}
	suppReset(t, db)
	if rec := suppPostLive(handler, "key", suppLivePath, suppBody("sweep-final", "whole"), ""); rec.Code != http.StatusCreated {
		t.Fatalf("after the sweep, full-role create = %d %q, want 201 (a re-grant was missed)", rec.Code, rec.Body.String())
	}
}
