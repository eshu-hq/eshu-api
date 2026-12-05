// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The boot schema probe is dest-owned, mirroring
// internal/packageregistryread. coreserve v0.8.2's
// ProbeAdminMutationSchema cannot judge these columns, so Probe checks
// pg_catalog presence, schema USAGE and column SELECT privileges, table
// relkind ('r'/'p'), and pg_catalog.jsonb type on payload columns, with
// no eshu_schema_migrations ledger requirement.

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census table and column exists and
	// the session role holds every census privilege.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means the census tables exist but a column,
	// privilege, or column type is missing or wrong.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census table does not exist.
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census schemas,
// tables, and columns (a closed vocabulary from Grants), never driver
// text, a role name, or DSN text.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema <name>" for missing USAGE,
	// "table <name>" for an absent or mis-shaped table, and
	// "<table>.<column>" for an absent column, missing SELECT, or
	// non-pg_catalog.jsonb payload column. Per-column rows of an absent
	// or mis-shaped table are suppressed.
	Missing []string
}

// Every object resolves to an OID through pg_catalog joins, and the
// privilege functions take that OID: on PostgreSQL 18 a
// schema-qualified text name (to_regclass or the text forms of
// has_*_privilege) raises "permission denied for schema" when the role
// lacks USAGE, and the privilege functions raise on an absent object,
// so a name-resolving probe would return a query error where Report
// must name the missing piece.
const probeQuery = `
WITH want AS (
    SELECT w.schema_name, w.table_name, w.column_name
    FROM unnest($1::text[], $2::text[], $3::text[]) AS w(schema_name, table_name, column_name)
),
rel AS (
    SELECT DISTINCT want.schema_name, want.table_name, c.oid AS relid, c.relkind
    FROM want
    LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = want.schema_name
    LEFT JOIN pg_catalog.pg_class AS c ON c.relnamespace = n.oid AND c.relname = want.table_name
)
SELECT DISTINCT 'schema', want.schema_name, TRUE,
       COALESCE((
           SELECT has_schema_privilege(n.oid, 'USAGE')
           FROM pg_catalog.pg_namespace AS n
           WHERE n.nspname = want.schema_name
       ), FALSE), TRUE
FROM want
UNION ALL
SELECT 'table',
       CASE WHEN rel.schema_name = 'public' THEN rel.table_name
            ELSE rel.schema_name || '.' || rel.table_name END,
       rel.relid IS NOT NULL, TRUE,
       COALESCE(rel.relkind IN ('r', 'p'), FALSE)
FROM rel
UNION ALL
SELECT 'column',
       CASE WHEN want.schema_name = 'public' THEN want.table_name || '.' || want.column_name
            ELSE want.schema_name || '.' || want.table_name || '.' || want.column_name END,
       a.attnum IS NOT NULL,
       CASE WHEN a.attnum IS NULL THEN FALSE
            ELSE has_column_privilege(rel.relid, a.attnum, 'SELECT')
       END,
       CASE WHEN want.column_name <> 'payload' THEN TRUE
            ELSE COALESCE(t.typname = 'jsonb' AND t.typnamespace = 'pg_catalog'::regnamespace, FALSE)
       END
FROM want
JOIN rel ON rel.schema_name = want.schema_name AND rel.table_name = want.table_name
LEFT JOIN pg_catalog.pg_attribute AS a
       ON a.attrelid = rel.relid AND a.attname = want.column_name AND NOT a.attisdropped
LEFT JOIN pg_catalog.pg_type AS t ON t.oid = a.atttypid
`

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

// Probe judges the database behind db against Grants in one statement
// as the pool's own role. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("codeownersread: probe needs a reader pool")
	}
	schemas, tables, columns := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns))
	if err != nil {
		return Report{}, fmt.Errorf("codeownersread: probe query: %w", err)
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
			return Report{}, fmt.Errorf("codeownersread: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("codeownersread: probe rows: %w", err)
	}
	if want := censusSchemaCount() + len(columns) + censusTableCount(); len(found) != want {
		return Report{}, fmt.Errorf("codeownersread: probe read %d rows, want %d", len(found), want)
	}
	report := Report{Verdict: VerdictCompatible}
	suppressed := map[string]bool{}
	for _, row := range found {
		switch {
		case row.kind == "schema" && !row.granted:
			report.Missing = append(report.Missing, "schema "+row.name)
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

func censusSchemaCount() int {
	seen := map[string]bool{}
	for _, g := range grants {
		if g.Table != "" {
			seen[g.Schema] = true
		}
	}
	return len(seen)
}

func censusTableCount() int {
	n := 0
	for _, g := range grants {
		if g.Table != "" {
			n++
		}
	}
	return n
}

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
