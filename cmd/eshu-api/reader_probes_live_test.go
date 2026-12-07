// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
)

// readerProbeLane is one dest-owned boot probe judged live in this
// file: its documented grant manifest and a probe adapter that
// erases the per-package Report type to a verdict string plus the
// sorted Missing vocabulary.
type readerProbeLane struct {
	name   string
	prefix string
	grants func() []coreserve.AdminMutationGrant
	probe  func(context.Context, *sql.DB) (string, []string, error)
}

// convertedProbeLanes are the six probes #712 converts from text-form
// object resolution to catalog OIDs (the five the issue names plus
// findingsread, which carries the identical text forms).
func convertedProbeLanes() []readerProbeLane {
	return []readerProbeLane{
		{name: "impactread", prefix: "ipu", grants: impactread.Grants, probe: func(ctx context.Context, db *sql.DB) (string, []string, error) {
			r, err := impactread.Probe(ctx, db)
			return string(r.Verdict), r.Missing, err
		}},
		{name: "repositoriesread", prefix: "rpu", grants: repositoriesread.Grants, probe: func(ctx context.Context, db *sql.DB) (string, []string, error) {
			r, err := repositoriesread.Probe(ctx, db)
			return string(r.Verdict), r.Missing, err
		}},
		{name: "statusread", prefix: "stu", grants: statusread.Grants, probe: func(ctx context.Context, db *sql.DB) (string, []string, error) {
			r, err := statusread.Probe(ctx, db)
			return string(r.Verdict), r.Missing, err
		}},
		{name: "supplyread", prefix: "sru", grants: supplyread.Grants, probe: func(ctx context.Context, db *sql.DB) (string, []string, error) {
			r, err := supplyread.Probe(ctx, db)
			return string(r.Verdict), r.Missing, err
		}},
		{name: "supplywrite", prefix: "swu", grants: supplywrite.Grants, probe: func(ctx context.Context, db *sql.DB) (string, []string, error) {
			r, err := supplywrite.Probe(ctx, db)
			return string(r.Verdict), r.Missing, err
		}},
		{name: "findingsread", prefix: "fiu", grants: findingsread.Grants, probe: func(ctx context.Context, db *sql.DB) (string, []string, error) {
			r, err := findingsread.Probe(ctx, db)
			return string(r.Verdict), r.Missing, err
		}},
	}
}

// probeAsRole runs lane.probe on a fresh raw pool logged in as r,
// bypassing the connect-time pin the way contentProbeAs does, so the
// probe statement itself is the system under test.
func probeAsRole(t *testing.T, db *retireLiveDB, lane readerProbeLane, r liveRole) (string, []string, error) {
	t.Helper()
	pool, err := sql.Open("pgx", db.roleDSN(r, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	defer func() { _ = pool.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return lane.probe(ctx, pool)
}

// withoutSchemaGrants returns grants minus every schema row, so the
// role built from it holds every census table/column/function
// privilege but no schema USAGE anywhere (the scratch database has
// already revoked the PUBLIC defaults on public; eshu_security
// carries no PUBLIC usage in the migrated schema, and the
// supplyread leg below proves it by naming both schemas).
func withoutSchemaGrants(grants []coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	return slices.DeleteFunc(slices.Clone(grants), func(g coreserve.AdminMutationGrant) bool {
		return g.Kind == coreserve.AdminMutationObjectSchema
	})
}

// censusSchemas lists the distinct schemas named by the schema rows
// of grants, sorted: the "schema <name>" missing rows a no-USAGE
// role must file.
func censusSchemas(grants []coreserve.AdminMutationGrant) []string {
	seen := map[string]bool{}
	var out []string
	for _, g := range grants {
		if g.Kind == coreserve.AdminMutationObjectSchema && !seen[g.Schema] {
			seen[g.Schema] = true
			out = append(out, g.Schema)
		}
	}
	slices.Sort(out)
	return out
}

// TestReaderProbesMissingUsageLive is the #712 live proof on
// PostgreSQL 18: for each converted lane, a role holding exactly the
// documented grants probes compatible, and the same role minus its
// schema USAGE rows probes incompatible naming "schema <name>" for
// every census schema — never a probe error. Before the OID
// conversion the second leg returned a wrapped "permission denied
// for schema" probe error (to_regclass and the text privilege forms
// raise without USAGE), so the operator log lost the missing grant.
// It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway
// cluster; the live-postgres CI job selects it and fails on a skip.
func TestReaderProbesMissingUsageLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the reader probe USAGE proof needs a live database")
	}
	db := newRetireLiveDB(t, base)

	for _, lane := range convertedProbeLanes() {
		t.Run(lane.name, func(t *testing.T) {
			grants := lane.grants()
			full := db.createLoginRole(t, lane.prefix, grants)
			verdict, missing, err := probeAsRole(t, db, lane, full)
			if err != nil || verdict != "compatible" || len(missing) != 0 {
				t.Fatalf("documented grants: probe = (%q, %v, %v), want compatible with nothing missing", verdict, missing, err)
			}

			noUsage := db.createLoginRole(t, lane.prefix+"n", withoutSchemaGrants(grants))
			verdict, missing, err = probeAsRole(t, db, lane, noUsage)
			if err != nil {
				t.Fatalf("without schema USAGE: probe error = %v, want an incompatible report naming the schema (never a raised probe)", err)
			}
			if verdict != "incompatible" {
				t.Fatalf("without schema USAGE: verdict = %q missing %v, want incompatible", verdict, missing)
			}
			for _, schema := range censusSchemas(grants) {
				if want := "schema " + schema; !slices.Contains(missing, want) {
					t.Errorf("without schema USAGE: missing = %v, want it to name %q", missing, want)
				}
			}
		})
	}
}

// TestImpactReadAbsentFunctionLive is the #712 live proof that an
// absent readiness function files a missing row instead of raising:
// has_function_privilege is called on the resolved OID (NULL once
// the function is gone) and COALESCEd to FALSE, so dropping one
// census function probes incompatible naming only that function.
// It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway
// cluster; the live-postgres CI job selects it and fails on a skip.
func TestImpactReadAbsentFunctionLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the impact absent-function proof needs a live database")
	}
	db := newRetireLiveDB(t, base)

	var lane readerProbeLane
	for _, l := range convertedProbeLanes() {
		if l.name == "impactread" {
			lane = l
		}
	}
	if lane.name == "" {
		t.Fatal("impactread lane missing from convertedProbeLanes")
	}
	role := db.createLoginRole(t, lane.prefix, lane.grants())
	if verdict, missing, err := probeAsRole(t, db, lane, role); err != nil || verdict != "compatible" || len(missing) != 0 {
		t.Fatalf("documented grants: probe = (%q, %v, %v), want compatible with nothing missing", verdict, missing, err)
	}

	const dropped = "eshu_require_content_substring_indexes_ready()"
	db.exec(t, `DROP FUNCTION public.`+dropped)
	verdict, missing, err := probeAsRole(t, db, lane, role)
	if err != nil {
		t.Fatalf("absent function: probe error = %v, want an incompatible report naming only the function (never a raised probe)", err)
	}
	if verdict != "incompatible" || !slices.Equal(missing, []string{"function " + dropped}) {
		t.Fatalf("absent function: probe = (%q, %v, nil), want incompatible missing only [function %s]", verdict, missing, dropped)
	}
}
