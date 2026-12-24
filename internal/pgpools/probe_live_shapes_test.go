// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

// Destructive schema-shape legs of the live probe proof (#889
// Phase 3), on their own bootstrapped scratch database: the
// container-image view exception is exact, the supplywrite ON
// CONFLICT arbiter indexes are judged, and an absent census table
// files absent (never a raised probe).

import (
	"os"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestProbeLiveSchemaShapes(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the pgpools live shape proof needs a live database")
	}
	db := newLiveProbeDB(t, base)
	_, _, readPool := db.createRole(t, Read, false)
	_, _, adminPool := db.createRole(t, AdminWrite, false)
	requireCompatible(t, Read, db.probeRole(t, Read, readPool, false))
	requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, false))

	t.Run("arbiter index drop files the table", func(t *testing.T) {
		db.exec(t, `ALTER TABLE public.projector_scope_claim_fences DROP CONSTRAINT projector_scope_claim_fences_pkey`)
		report := db.probeRole(t, AdminWrite, adminPool, false)
		requireMissing(t, AdminWrite, report, VerdictIncompatible, "table projector_scope_claim_fences")
		if len(report.Missing) != 1 {
			t.Fatalf("arbiter-dropped missing = %v, want only the arbiter-less table", report.Missing)
		}
		db.exec(t, `ALTER TABLE public.projector_scope_claim_fences ADD PRIMARY KEY (scope_id)`)
		requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, false))
	})

	t.Run("view exception is exact", func(t *testing.T) {
		// Replace the security-invoker view with a same-shaped
		// ordinary table: the read probe must file the table, not
		// accept the masquerade. Runs last: the drop is not undone.
		var cols []string
		for _, g := range ReadGrants() {
			if g.Table == "container_image_identity_current_supports" && g.Kind == coreserve.AdminMutationObjectTable {
				cols = append(cols, g.Columns...)
			}
		}
		if len(cols) == 0 {
			t.Fatal("read census lost the container-image view row")
		}
		db.exec(t, `DROP VIEW public.container_image_identity_current_supports CASCADE`)
		defs := make([]string, len(cols))
		for i, c := range cols {
			defs[i] = c + " TEXT"
		}
		db.exec(t, `CREATE TABLE public.container_image_identity_current_supports (`+strings.Join(defs, ", ")+`)`)
		// Re-grant the census columns on the new table (the view
		// drop took the old ACL with it) so shape alone is judged.
		var readName string
		if err := readPool.QueryRowContext(t.Context(), `SELECT current_user`).Scan(&readName); err != nil {
			t.Fatalf("read current_user: %v", err)
		}
		db.exec(t, "GRANT SELECT ("+strings.Join(cols, ", ")+") ON public.container_image_identity_current_supports TO "+readName)
		report := db.probeRole(t, Read, readPool, false)
		requireMissing(t, Read, report, VerdictIncompatible, "table container_image_identity_current_supports")
	})

	t.Run("absent census table files absent", func(t *testing.T) {
		db.exec(t, `DROP TABLE public.eshu_search_index_stats CASCADE`)
		report := db.probeRole(t, Read, readPool, false)
		requireMissing(t, Read, report, VerdictAbsent, "table eshu_search_index_stats")
	})
}
