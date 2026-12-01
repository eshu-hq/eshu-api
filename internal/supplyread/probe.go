// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The boot schema probe is dest-owned. coreserve v0.4.1's
// ProbeAdminMutationSchema cannot judge these grants: its input
// validation refuses any column without an expected shape, and the
// shape catalog at the pinned parent covers only the columns the
// admin-mutation and collector-failure manifests name — no
// fact_records, ingestion_scopes, scope_generations, or
// advisory_catalog_rollup* column is shaped, settled empirically by
// running it (it returns ErrAdminMutationSchemaProbeInput before
// any SQL). So this probe follows the failureread vocabulary-pin
// approach instead: core's grant vocabulary for the manifest, a
// dest-owned privilege-and-presence probe over the census, and the
// digest pin in grants_pin_test.go forcing a re-census on a bump.
// If a later coreserve pin shapes these columns (or exports an
// advisory manifest), this probe retires in favor of core's.

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census table and column exists
	// and the session role holds every census privilege.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means the census tables exist but a column
	// or a privilege is missing: the role is misprovisioned for the
	// schema that is there.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census table does not exist: the schema
	// the lane reads is not present (behind the pinned migrations
	// or the wrong database).
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census tables and
// columns (a closed vocabulary from Grants), never driver text, a
// role name, or DSN text, so the boot may log and surface it.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema public" for a missing USAGE
	// privilege, "table <name>" for an absent table, and
	// "<table>.<column>" for an absent column or a missing SELECT.
	Missing []string
}

// probeQuery reads, in one statement over the reader's own session,
// the schema USAGE verdict and, per census table and column,
// presence in pg_catalog (world-readable, so a least-privilege role
// can judge absence) and the session role's SELECT privilege. The
// $1 pairs are (table, column) rows from censusColumns; the result
// carries one row per pair plus sentinel rows for the schema and
// each table (empty column).
const probeQuery = `
SELECT 'schema', '', TRUE, has_schema_privilege('public', 'USAGE')
UNION ALL
SELECT DISTINCT 'table', want.table_name,
       to_regclass('public.' || want.table_name) IS NOT NULL, TRUE
FROM unnest($1::text[], $2::text[]) AS want(table_name, column_name)
UNION ALL
SELECT 'column', want.table_name || '.' || want.column_name,
       EXISTS (
           SELECT 1
           FROM pg_catalog.pg_attribute AS a
           JOIN pg_catalog.pg_class AS c ON c.oid = a.attrelid
           JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
           WHERE n.nspname = 'public'
             AND c.relname = want.table_name
             AND a.attname = want.column_name
             AND NOT a.attisdropped
       ),
       CASE WHEN to_regclass('public.' || want.table_name) IS NULL THEN FALSE
            ELSE has_column_privilege('public.' || want.table_name, want.column_name, 'SELECT')
       END
FROM unnest($1::text[], $2::text[]) AS want(table_name, column_name)
`

// censusColumns flattens Grants to parallel (table, column) slices
// in manifest order.
func censusColumns() (tables, columns []string) {
	for _, g := range grants {
		for _, c := range g.Columns {
			tables = append(tables, g.Table)
			columns = append(columns, c)
		}
	}
	return tables, columns
}

// Probe judges the database behind db against Grants in one
// statement as the pool's own role. A run failure (connect,
// timeout, driver) returns the error for the boot's closed-reason
// policy; the cause stays wrapped, so a ConnectError's Reason
// remains visible through errors.As. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("supplyread: probe needs a reader pool")
	}
	tables, columns := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(tables), textArray(columns))
	if err != nil {
		return Report{}, fmt.Errorf("supplyread: probe query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	report := Report{Verdict: VerdictCompatible}
	seen := 0
	for rows.Next() {
		var kind, name string
		var present, granted bool
		if err := rows.Scan(&kind, &name, &present, &granted); err != nil {
			return Report{}, fmt.Errorf("supplyread: probe scan: %w", err)
		}
		seen++
		switch {
		case kind == "schema" && !granted:
			report.Missing = append(report.Missing, "schema public")
			report.Verdict = VerdictIncompatible
		case kind == "table" && !present:
			report.Missing = append(report.Missing, "table "+name)
			report.Verdict = VerdictAbsent
		case kind == "column" && !present:
			report.Missing = append(report.Missing, name)
			if report.Verdict == VerdictCompatible {
				report.Verdict = VerdictIncompatible
			}
		case kind == "column" && !granted:
			// An absent table already files the verdict; its
			// columns' missing privileges add no signal.
			if report.Verdict != VerdictAbsent {
				report.Missing = append(report.Missing, name)
				report.Verdict = VerdictIncompatible
			}
		}
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("supplyread: probe rows: %w", err)
	}
	// One schema row, one row per census column, one per census
	// table: a short read is a failed probe, never compatible.
	if want := 1 + len(columns) + censusTableCount(); seen != want {
		return Report{}, fmt.Errorf("supplyread: probe read %d rows, want %d", seen, want)
	}
	slices.Sort(report.Missing)
	return report, nil
}

// censusTableCount is the number of table rows in Grants.
func censusTableCount() int {
	n := 0
	for _, g := range grants {
		if g.Table != "" {
			n++
		}
	}
	return n
}

// textArray renders values as a one-dimensional text[] literal for
// the pgx stdlib driver's parameter encoder. The values are census
// constants (table and column names), never caller input.
func textArray(values []string) string {
	var b strings.Builder
	b.WriteString("{")
	for i, v := range values {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(v)
	}
	b.WriteString("}")
	return b.String()
}
