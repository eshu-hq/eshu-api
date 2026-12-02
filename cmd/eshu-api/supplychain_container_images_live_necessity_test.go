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

	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// requireContainerColumnNecessity proves every column this leaf
// added to the census is necessary, not merely granted: revoke
// one column from the reader role and the real store SQL must
// observably degrade. The assertion is serve-level — status or
// body differs from the unrevoked baseline on the reference mux
// over the reader's own pool — for every object class, never
// probe-level: the probe files incompatible for any census
// column by construction, so a probe assertion cannot catch a
// consistently widened census (manifest, grant pin, and fixture
// all agreeing on a column nothing reads). Serve degradation
// can: a column no store query, view expansion, or readiness
// probe touches serves byte-identically without its grant and
// fails this sweep.
//
// Cheapest true target set per class, one role and one reference
// mux for the whole sweep, no reboot: the identities list picks
// support.* off the security-invoker view, so one list call
// privilege-checks every view column and, through both arms of
// the view definition, every underlying supports, scope-state,
// and legacy-arm fact_records column; the legacy-digest list
// covers the fact arm's rows; the empty-page list is the only
// call that runs the collector_instances readiness probe.
// Columns enumerate from supplyread.Grants for this leaf's new
// objects (so a widened manifest sweeps its own additions) plus
// the five fact_records columns this leaf added.
func requireContainerColumnNecessity(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	defer func() { _ = roleDB.Close() }()
	reference := supplyReferenceMux(t, roleDB, nil)

	targets := []string{
		"/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestA,
		"/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestB,
		"/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:ffff",
	}
	type outcome struct {
		code int
		body string
	}
	serve := func(target string) outcome {
		rec := bootScannerIdentical(reference, "key", target, "")
		return outcome{rec.Code, rec.Body.String()}
	}
	baseline := make([]outcome, len(targets))
	for i, target := range targets {
		baseline[i] = serve(target)
		if baseline[i].code != http.StatusOK {
			t.Fatalf("baseline %s = %d %q, want the seeded 200 before sweeping", target, baseline[i].code, baseline[i].body)
		}
	}
	if !strings.Contains(baseline[0].body, containerDigestA) || !strings.Contains(baseline[1].body, "ghcr.io/acme/legacy") {
		t.Fatalf("baseline lists are vacuous: %q / %q", baseline[0].body, baseline[1].body)
	}

	type censusColumn struct{ table, column string }
	var columns []censusColumn
	newObjects := map[string]bool{
		"container_image_identity_current_supports": true,
		"container_image_identity_scope_state":      true,
		"container_image_identity_supports":         true,
	}
	// collector_instances was new at this leaf with three columns;
	// L-IMPACT later widened the row, and its sweep owns those.
	collectorNew := []string{"collector_kind", "deactivated_at", "enabled"}
	factNew := []string{"collector_kind", "fencing_token", "ingested_at", "source_fact_key", "source_system"}
	for _, g := range supplyread.Grants() {
		switch {
		case newObjects[g.Table]:
			for _, c := range g.Columns {
				columns = append(columns, censusColumn{g.Table, c})
			}
		case g.Table == "collector_instances":
			for _, c := range collectorNew {
				if !slices.Contains(g.Columns, c) {
					t.Fatalf("manifest collector_instances row lacks this leaf's column %q", c)
				}
				columns = append(columns, censusColumn{g.Table, c})
			}
		case g.Table == "fact_records":
			for _, c := range factNew {
				if !slices.Contains(g.Columns, c) {
					t.Fatalf("manifest fact_records row lacks this leaf's column %q", c)
				}
				columns = append(columns, censusColumn{g.Table, c})
			}
		}
	}
	if len(columns) == 0 {
		t.Fatal("necessity sweep enumerated no columns")
	}

	for _, cc := range columns {
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, cc.column, cc.table, reader.name))
		degraded := false
		for i, target := range targets {
			if got := serve(target); got != baseline[i] {
				degraded = true
				break
			}
		}
		db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, cc.column, cc.table, reader.name))
		if !degraded {
			t.Errorf("%s.%s: every sweep target served byte-identically without the grant; the census grants a column nothing on the serve path reads",
				cc.table, cc.column)
			continue
		}
		if got := serve(targets[0]); got != baseline[0] {
			t.Fatalf("%s.%s: baseline not restored after re-grant: %d %q", cc.table, cc.column, got.code, got.body)
		}
	}
	t.Logf("column necessity sweep: swept %d census columns", len(columns))
}
