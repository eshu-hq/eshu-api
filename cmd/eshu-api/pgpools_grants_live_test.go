// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Relocated per-lane grants proofs (#889 Phase 3): the three
// Test*ReadGrantsLive proofs that lived in the retired
// internal/searchread, internal/workitemread, and
// internal/servicecatalogread packages, re-judged against the
// cohesive pgpools read census on the full bootstrapped schema.
// Function names are verbatim: the live-postgres-search and
// live-postgres-w8bnarrow-pg CI jobs select them by name.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// requireCohesiveReadGrantsLive is the shared relocated proof: a
// role holding exactly pgpools.ReadGrants probes compatible and
// refuses writes; revoking any single column of the lane census
// (or public USAGE) probes incompatible naming exactly it; and
// superuser and read-only-primary sessions refuse at connect with
// the pgpools connect error.
func requireCohesiveReadGrantsLive(t *testing.T, db *retireLiveDB, lane, prefix string, denies []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	role := db.createLoginRole(t, prefix, pgpools.ReadGrants())
	pool := openCohesiveReadPool(t, db.roleDSN(role, "auto"))

	report, err := pgpools.ProbeRead(ctx, pool)
	if err != nil || report.Verdict != pgpools.VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("full read census: Probe = (%+v, %v), want compatible with nothing missing", report, err)
	}
	for _, stmt := range denies {
		if got := db.sqlStateAs(t, role, stmt); got != sqlStateDenied {
			t.Errorf("%q as the read role = %q, want %s", stmt, got, sqlStateDenied)
		}
	}

	// Necessity sweep over the lane census on the one role:
	// revoke, probe (exactly the revoked column missing), re-grant,
	// probe compatible again.
	for _, g := range laneGrants(t, lane) {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, col := range g.Columns {
			db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, col, g.Table, role.name))
			rep, err := pgpools.ProbeRead(ctx, pool)
			db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, col, g.Table, role.name))
			want := g.Table + "." + col + " SELECT"
			if err != nil || rep.Verdict != pgpools.VerdictIncompatible || !slices.Equal(rep.Missing, []string{want}) {
				t.Fatalf("revoked %s: Probe = (%+v, %v), want incompatible [%s]", want, rep, err, want)
			}
		}
	}
	db.exec(t, fmt.Sprintf(`REVOKE USAGE ON SCHEMA public FROM %q`, role.name))
	rep, err := pgpools.ProbeRead(ctx, pool)
	db.exec(t, fmt.Sprintf(`GRANT USAGE ON SCHEMA public TO %q`, role.name))
	if err != nil || rep.Verdict != pgpools.VerdictIncompatible || !slices.Equal(rep.Missing, []string{"schema public"}) {
		t.Fatalf("without public USAGE: Probe = (%+v, %v), want incompatible [schema public]", rep, err)
	}
	if report, err := pgpools.ProbeRead(ctx, pool); err != nil || report.Verdict != pgpools.VerdictCompatible {
		t.Fatalf("after the sweep: Probe = (%+v, %v), want compatible (a re-grant was missed)", report, err)
	}

	// Superuser and read-only sessions refuse at connect.
	assertCohesiveConnectRefused(t, ctx, db.dsn("", "", nil))
	ro := db.createLoginRole(t, prefix+"ro", pgpools.ReadGrants())
	db.exec(t, "ALTER ROLE "+ro.name+" SET default_transaction_read_only = on")
	assertCohesiveConnectRefused(t, ctx, db.roleDSN(ro, "auto"))
}

// assertCohesiveConnectRefused pings a cohesive read pool over dsn
// and requires the pgpools connect refusal.
func assertCohesiveConnectRefused(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	pool := openCohesiveReadPool(t, dsn)
	err := pool.PingContext(ctx)
	if err == nil {
		t.Fatal("PingContext succeeded, want the pin refusal")
	}
	var ce *pgpools.ConnectError
	if !errors.As(err, &ce) {
		t.Fatalf("Ping err = %T (%v), want *pgpools.ConnectError", err, err)
	}
}

// TestSemanticSearchReadGrantsLive is the relocated search grants
// proof on the cohesive read census.
func TestSemanticSearchReadGrantsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the cohesive read grants proof needs a live database")
	}
	requireCohesiveReadGrantsLive(t, newRetireLiveDB(t, base), "search", "srch", []string{
		`INSERT INTO public.ingestion_scopes (scope_id, scope_kind, observed_at) VALUES ('s1', 'repository', now())`,
		`UPDATE public.ingestion_scopes SET scope_kind = 'other' WHERE false`,
		`DELETE FROM public.fact_records WHERE false`,
		`TRUNCATE public.eshu_search_index_stats`,
		`CREATE TABLE public.unauthorized_search_write (i int)`,
	})
}

// TestWorkItemReadGrantsLive is the relocated work-item grants
// proof on the cohesive read census.
func TestWorkItemReadGrantsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the cohesive read grants proof needs a live database")
	}
	requireCohesiveReadGrantsLive(t, newRetireLiveDB(t, base), "workitem", "wkgr", []string{
		`DELETE FROM public.fact_records WHERE false`,
		`UPDATE public.ingestion_scopes SET scope_id = scope_id WHERE false`,
		`INSERT INTO public.scope_generations (generation_id, scope_id, status) VALUES ('g', 's', 'active')`,
		`DELETE FROM public.work_items_current WHERE false`,
		`SELECT fencing_token FROM public.work_items_current`,
		`SELECT row_updated_at FROM public.work_items_current`,
		`SELECT * FROM public.work_items_current`,
		`CREATE TABLE public.should_fail_write_test (id int)`,
	})
}

// TestServiceCatalogReadGrantsLive is the relocated service-catalog
// grants proof on the cohesive read census.
func TestServiceCatalogReadGrantsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the cohesive read grants proof needs a live database")
	}
	requireCohesiveReadGrantsLive(t, newRetireLiveDB(t, base), "servicecatalog", "scgr", []string{
		`DELETE FROM public.fact_records WHERE false`,
		`UPDATE public.ingestion_scopes SET scope_id = scope_id WHERE false`,
		`INSERT INTO public.scope_generations (generation_id, scope_id, status) VALUES ('g', 's', 'active')`,
		`CREATE TABLE public.should_fail_write_test (id int)`,
	})
}
