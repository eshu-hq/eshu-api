// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// requireContainerSeededViewViolations executes the probe's one
// relkind exception against a real catalog, in the L-ADV
// shadow-jsonb pattern: in its own scratch database, the
// current-supports view is first flipped to a security-definer
// view and then replaced by a same-named plain table holding the
// census columns under full grants. A definer view would answer
// with its owner's privileges and silently widen the reader past
// the census; a table masquerade would pass a non-name-exclusive
// shape check through the generic table branch. Both must probe
// non-compatible naming the table row, and the definer boot must
// answer every store-backed supply route with the local 503 (the
// probe judges the union census) while the static scanner route
// still serves.
func requireContainerSeededViewViolations(t *testing.T, base string) {
	t.Helper()
	const named = "container_image_identity_current_supports"
	db := newRetireLiveDB(t, base)
	manifest := supplyread.Grants()
	reader := db.createLoginRole(t, "cis", slices.Concat(manifest, coreserve.AdminMutationSchemaProbeGrants()))
	pool, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open reader pool: %v", err)
	}
	defer func() { _ = pool.Close() }()
	probe := func() supplyread.Report {
		report, err := supplyread.Probe(db.ctx, pool)
		if err != nil {
			t.Fatalf("Probe over the seeded-violation database: %v", err)
		}
		return report
	}
	if report := probe(); report.Verdict != supplyread.VerdictCompatible {
		t.Fatalf("baseline Probe = %q (missing %v), want compatible over the unmutated view", report.Verdict, report.Missing)
	}

	// Definer view: the object stays a view, only the invoker
	// option flips off.
	db.exec(t, `ALTER VIEW public.`+named+` SET (security_invoker = false)`)
	if report := probe(); report.Verdict != supplyread.VerdictIncompatible ||
		!slices.Contains(report.Missing, "table "+named) {
		t.Fatalf("Probe over the definer view = %q (missing %v), want incompatible naming table %s",
			report.Verdict, report.Missing, named)
	}
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
	if strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("definer-view boot wired store-ready; logs:\n%s", logs.String())
	}
	if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
		t.Errorf("scanner over the definer-view database = %d, want the local 200", rec.Code)
	}
	for _, target := range slices.Concat(containerTargetsLive(), []string{"/api/v0/supply-chain/advisories?limit=10"}) {
		if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s over the definer-view database = %d %q, want the boot-time local 503", target, rec.Code, rec.Body.String())
		}
	}
	// Restoring the option restores compatibility: the option,
	// not collateral damage from the mutation, files the verdict.
	db.exec(t, `ALTER VIEW public.`+named+` SET (security_invoker = true)`)
	if report := probe(); report.Verdict != supplyread.VerdictCompatible {
		t.Fatalf("Probe after restoring security_invoker = %q (missing %v), want compatible", report.Verdict, report.Missing)
	}

	// Table masquerade: a same-named plain table carrying every
	// census column, fully granted, must still fail the shape
	// check — only the name-exclusive view branch may pass this
	// name. Column types are irrelevant to the probe (it judges
	// presence, privilege, and shape; the one type check rides
	// the payload columns, which this object has none of).
	var viewGrant coreserve.AdminMutationGrant
	for _, g := range manifest {
		if g.Table == named {
			viewGrant = g
		}
	}
	if len(viewGrant.Columns) == 0 {
		t.Fatalf("manifest carries no %s row", named)
	}
	cols := make([]string, len(viewGrant.Columns))
	for i, c := range viewGrant.Columns {
		cols[i] = fmt.Sprintf("%q text", c)
	}
	db.exec(t, `DROP VIEW public.`+named)
	db.exec(t, `CREATE TABLE public.`+named+` (`+strings.Join(cols, ", ")+`)`)
	stmt, err := viewGrant.Statement(reader.name)
	if err != nil {
		t.Fatalf("render masquerade grant: %v", err)
	}
	db.exec(t, stmt)
	report := probe()
	if report.Verdict != supplyread.VerdictIncompatible || !slices.Contains(report.Missing, "table "+named) {
		t.Fatalf("Probe over the table masquerade = %q (missing %v), want incompatible naming table %s",
			report.Verdict, report.Missing, named)
	}
	for _, m := range report.Missing {
		if strings.HasPrefix(m, named+".") {
			t.Errorf("Probe missing = %v, want shape alone to file the verdict (every census column is present and granted)", report.Missing)
			break
		}
	}
}
