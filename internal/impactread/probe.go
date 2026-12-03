// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impactread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The boot schema probe is dest-owned, exactly as in
// internal/supplyread. coreserve v0.8.0's
// ProbeAdminMutationSchema cannot judge these grants: its input
// validation refuses any column without an expected shape, and the
// shape catalog at the pinned parent covers only the columns the
// admin-mutation and collector-failure manifests name — no
// content_entities or content_files column of this census is
// shaped. So this probe follows the same approach: core's
// grant vocabulary for the manifest, a dest-owned
// privilege-and-presence probe over the census, and the digest pin
// in grants_pin_test.go forcing a re-census on a bump. If a later
// coreserve pin shapes these columns (or exports an impact
// manifest), this probe retires in favor of core's.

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

// Report is one probe outcome. Missing names only census tables,
// columns, and functions (a closed vocabulary from Grants and
// censusFunctions), never driver text, a role name, or DSN text, so
// the boot may log and surface it.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema <name>" for a missing USAGE
	// privilege, "table <name>" for an absent table or a mis-shaped
	// census object (relkind outside 'r'/'p'),
	// "<table>.<column>" for an absent column, a missing SELECT, or
	// a payload/metadata column that is not pg_catalog.jsonb, and
	// "function <signature>" for a census function that is absent
	// or whose EXECUTE the session role does not hold. Names are
	// unqualified for public objects and schema-qualified
	// ("table <schema>.<table>", "<schema>.<table>.<column>") for
	// any other census schema, so the closed vocabulary stays
	// unambiguous; census functions live only in public, so their
	// bare signatures are unambiguous. Per-column rows of an absent
	// or mis-shaped table are suppressed: the table row already
	// files the verdict.
	Missing []string
}

// censusFunctions is the closed set of zero-argument public
// functions the censused store SQL executes as the reader role: the
// corpus-wide topic read evaluates
// eshu_require_content_substring_indexes_ready(), which itself
// calls eshu_content_substring_indexes_valid() (migration 057,
// both security-invoker by default, as grants.go records). Their
// EXECUTE defaults to PUBLIC, so Grants carries no row for them —
// but a later REVOKE ... FROM PUBLIC would otherwise surface only
// at request time, so the probe judges EXECUTE on each, the same
// way it judges schema USAGE.
var censusFunctions = []string{
	"eshu_content_substring_indexes_valid()",
	"eshu_require_content_substring_indexes_ready()",
}

// probeQuery reads, in one statement over the reader's own session,
// the schema USAGE verdict, the session role's EXECUTE on each
// census function (censusFunctions; constant rows, no parameters),
// and, per census table and column, presence in pg_catalog
// (world-readable, so a least-privilege role can judge absence),
// the session role's SELECT privilege, and a minimal shape verdict:
// a census table must be a table (relkind 'r' or 'p', never a
// same-named view), and every payload or metadata column must be
// pg_catalog.jsonb — the namespace is part of the check, because a
// same-named user domain (public.jsonb over text) would otherwise
// probe compatible and only fail at request time, where the store
// SQL's jsonb operators do not exist on the domain. The $1 triples
// are (schema, table, column) rows from censusColumns; the result
// carries one row per triple plus sentinel rows for each census
// schema, each table, and each census function. Display names stay
// unqualified in public and qualify with the schema anywhere else,
// so the public rows keep their established Missing spellings byte
// for byte. The privilege functions sit behind existence guards:
// has_schema_privilege raises (does not return false) when the
// schema is absent, has_column_privilege likewise for an absent
// column, and has_function_privilege likewise for an absent
// function signature, so unguarded calls would file a failed probe
// where the Report contract names a missing schema, column, or
// function (settled against PostgreSQL 18).
const probeQuery = `
SELECT DISTINCT 'schema', want.schema_name, TRUE,
       CASE WHEN EXISTS (
           SELECT 1
           FROM pg_catalog.pg_namespace AS n
           WHERE n.nspname = want.schema_name
       ) THEN has_schema_privilege(want.schema_name, 'USAGE')
            ELSE FALSE
       END, TRUE
FROM unnest($1::text[], $2::text[], $3::text[]) AS want(schema_name, table_name, column_name)
UNION ALL
SELECT 'function', 'eshu_content_substring_indexes_valid()',
       to_regprocedure('public.eshu_content_substring_indexes_valid()') IS NOT NULL,
       CASE WHEN to_regprocedure('public.eshu_content_substring_indexes_valid()') IS NULL THEN FALSE
            ELSE has_function_privilege('public.eshu_content_substring_indexes_valid()', 'EXECUTE')
       END, TRUE
UNION ALL
SELECT 'function', 'eshu_require_content_substring_indexes_ready()',
       to_regprocedure('public.eshu_require_content_substring_indexes_ready()') IS NOT NULL,
       CASE WHEN to_regprocedure('public.eshu_require_content_substring_indexes_ready()') IS NULL THEN FALSE
            ELSE has_function_privilege('public.eshu_require_content_substring_indexes_ready()', 'EXECUTE')
       END, TRUE
UNION ALL
SELECT DISTINCT 'table',
       CASE WHEN want.schema_name = 'public' THEN want.table_name
            ELSE want.schema_name || '.' || want.table_name END,
       to_regclass(want.schema_name || '.' || want.table_name) IS NOT NULL, TRUE,
       EXISTS (
           SELECT 1
           FROM pg_catalog.pg_class AS c
           JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
           WHERE n.nspname = want.schema_name
             AND c.relname = want.table_name
             AND c.relkind IN ('r', 'p')
       )
FROM unnest($1::text[], $2::text[], $3::text[]) AS want(schema_name, table_name, column_name)
UNION ALL
SELECT 'column',
       CASE WHEN want.schema_name = 'public' THEN want.table_name || '.' || want.column_name
            ELSE want.schema_name || '.' || want.table_name || '.' || want.column_name END,
       EXISTS (
           SELECT 1
           FROM pg_catalog.pg_attribute AS a
           JOIN pg_catalog.pg_class AS c ON c.oid = a.attrelid
           JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
           WHERE n.nspname = want.schema_name
             AND c.relname = want.table_name
             AND a.attname = want.column_name
             AND NOT a.attisdropped
       ),
       CASE WHEN to_regclass(want.schema_name || '.' || want.table_name) IS NULL THEN FALSE
            WHEN NOT EXISTS (
           SELECT 1
           FROM pg_catalog.pg_attribute AS a
           JOIN pg_catalog.pg_class AS c ON c.oid = a.attrelid
           JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
           WHERE n.nspname = want.schema_name
             AND c.relname = want.table_name
             AND a.attname = want.column_name
             AND NOT a.attisdropped
       ) THEN FALSE
            ELSE has_column_privilege(want.schema_name || '.' || want.table_name, want.column_name, 'SELECT')
       END,
       CASE WHEN want.column_name NOT IN ('payload', 'metadata') THEN TRUE
            ELSE EXISTS (
                SELECT 1
                FROM pg_catalog.pg_attribute AS a
                JOIN pg_catalog.pg_class AS c ON c.oid = a.attrelid
                JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
                JOIN pg_catalog.pg_type AS t ON t.oid = a.atttypid
                WHERE n.nspname = want.schema_name
                  AND c.relname = want.table_name
                  AND a.attname = want.column_name
                  AND NOT a.attisdropped
                  AND t.typname = 'jsonb'
                  AND t.typnamespace = 'pg_catalog'::regnamespace
            )
       END
FROM unnest($1::text[], $2::text[], $3::text[]) AS want(schema_name, table_name, column_name)
`

// censusColumns flattens Grants to parallel (schema, table,
// column) slices in manifest order.
func censusColumns() (schemas, tables, columns []string) {
	for _, g := range grants {
		for _, c := range g.Columns {
			schemas = append(schemas, g.Schema)
			tables = append(tables, g.Table)
			columns = append(columns, c)
		}
	}
	return schemas, tables, columns
}

// Probe judges the database behind db against Grants in one
// statement as the pool's own role. A run failure (connect,
// timeout, driver) returns the error for the boot's closed-reason
// policy; the cause stays wrapped, so a ConnectError's Reason
// remains visible through errors.As. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("impactread: probe needs a reader pool")
	}
	schemas, tables, columns := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns))
	if err != nil {
		return Report{}, fmt.Errorf("impactread: probe query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type probeRow struct {
		kind, name               string
		present, granted, shaped bool
	}
	var found []probeRow
	for rows.Next() {
		var row probeRow
		if err := rows.Scan(&row.kind, &row.name, &row.present, &row.granted, &row.shaped); err != nil {
			return Report{}, fmt.Errorf("impactread: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("impactread: probe rows: %w", err)
	}
	// One row per census schema, one per census column, one per
	// census table, one per census function: a short read is a
	// failed probe, never compatible.
	if want := censusSchemaCount() + len(columns) + censusTableCount() + len(censusFunctions); len(found) != want {
		return Report{}, fmt.Errorf("impactread: probe read %d rows, want %d", len(found), want)
	}
	// Tables first, regardless of row order: an absent or mis-shaped
	// table files one table row and suppresses every per-column row
	// of that table, which adds no signal.
	report := Report{Verdict: VerdictCompatible}
	suppressed := map[string]bool{}
	for _, row := range found {
		switch {
		case row.kind == "schema" && !row.granted:
			report.Missing = append(report.Missing, "schema "+row.name)
		case row.kind == "function" && (!row.present || !row.granted):
			// An absent function files incompatible, not absent:
			// VerdictAbsent is reserved for a missing census table
			// (the wrong database or a schema behind the pinned
			// migrations wholesale, which the same migration's
			// state table already files).
			report.Missing = append(report.Missing, "function "+row.name)
		case row.kind == "table" && !row.present:
			report.Missing = append(report.Missing, "table "+row.name)
			suppressed[row.name] = true
			report.Verdict = VerdictAbsent
		case row.kind == "table" && !row.shaped:
			report.Missing = append(report.Missing, "table "+row.name)
			suppressed[row.name] = true
		}
	}
	for _, row := range found {
		if row.kind != "column" {
			continue
		}
		// The display name is "<table>.<column>" in public and
		// "<schema>.<table>.<column>" anywhere else; the table
		// display name that keys suppression is everything before
		// the final column segment.
		table := row.name
		if i := strings.LastIndex(row.name, "."); i >= 0 {
			table = row.name[:i]
		}
		if suppressed[table] {
			continue
		}
		if !row.present || !row.granted || !row.shaped {
			report.Missing = append(report.Missing, row.name)
		}
	}
	if report.Verdict != VerdictAbsent && len(report.Missing) > 0 {
		report.Verdict = VerdictIncompatible
	}
	slices.Sort(report.Missing)
	report.Missing = slices.Compact(report.Missing)
	return report, nil
}

// censusSchemaCount is the number of distinct schemas the census
// table rows live in (the schema sentinel rows the probe reads).
func censusSchemaCount() int {
	seen := map[string]bool{}
	for _, g := range grants {
		if g.Table != "" {
			seen[g.Schema] = true
		}
	}
	return len(seen)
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
