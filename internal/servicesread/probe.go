// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The boot schema probe is dest-owned, combining the OID-based PG 18
// pg_catalog resolution of internal/compareread with the security-invoker
// view check of internal/supplyread (container_image_identity_current_supports)
// and the zero-arg readiness function EXECUTE checks of internal/impactread
// (eshu_content_substring_indexes_valid() and
// eshu_require_content_substring_indexes_ready()), with no
// eshu_schema_migrations ledger requirement.

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census relation, column, and function
	// exists with the required shape and the session role holds every
	// census privilege.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means the census relations exist but a column,
	// privilege, view/table shape, jsonb type, or function EXECUTE is
	// missing or wrong.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census table or view does not exist.
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census schemas,
// relations, columns, and functions (a closed vocabulary from Grants and
// censusFunctions), never driver text, a role name, or DSN text.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema <name>" for missing USAGE,
	// "table <name>" for an absent or mis-shaped table/view,
	// "<table>.<column>" for an absent column, missing SELECT, or
	// non-pg_catalog.jsonb payload/metadata/details column, and
	// "function <signature>" for an absent or non-executable census
	// function. Per-column rows of an absent or mis-shaped relation are
	// suppressed.
	Missing []string
}

// censusFunctions is the closed set of zero-argument public functions
// executed as the reader role when consumer-evidence search falls back to
// SearchFileContentAnyRepo/ExactCase (migration 057, both security-invoker).
var censusFunctions = []string{
	"eshu_content_substring_indexes_valid()",
	"eshu_require_content_substring_indexes_ready()",
}

// Every object resolves to an OID through pg_catalog joins, and the
// privilege functions take that OID: on PostgreSQL 18 a schema-qualified
// text name (to_regclass, to_regprocedure, or the text forms of
// has_*_privilege) raises "permission denied for schema" when the role
// lacks USAGE, and the privilege functions raise on an absent object.
const probeQuery = `
WITH want AS (
    SELECT w.schema_name, w.table_name, w.column_name
    FROM unnest($1::text[], $2::text[], $3::text[]) AS w(schema_name, table_name, column_name)
),
rel AS (
    SELECT DISTINCT want.schema_name, want.table_name, c.oid AS relid, c.relkind, c.reloptions
    FROM want
    LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = want.schema_name
    LEFT JOIN pg_catalog.pg_class AS c ON c.relnamespace = n.oid AND c.relname = want.table_name
),
want_fn(fn_name, fn_sig) AS (
    VALUES
        ('eshu_content_substring_indexes_valid', 'eshu_content_substring_indexes_valid()'),
        ('eshu_require_content_substring_indexes_ready', 'eshu_require_content_substring_indexes_ready()')
),
fn AS (
    SELECT want_fn.fn_sig, p.oid AS procid
    FROM want_fn
    LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = 'public'
    LEFT JOIN pg_catalog.pg_proc AS p
           ON p.pronamespace = n.oid
          AND p.proname = want_fn.fn_name
          AND p.pronargs = 0
)
SELECT DISTINCT 'schema', want.schema_name, TRUE,
       COALESCE((
           SELECT has_schema_privilege(n.oid, 'USAGE')
           FROM pg_catalog.pg_namespace AS n
           WHERE n.nspname = want.schema_name
       ), FALSE), TRUE
FROM want
UNION ALL
SELECT 'function', fn.fn_sig,
       fn.procid IS NOT NULL,
       CASE WHEN fn.procid IS NULL THEN FALSE
            ELSE has_function_privilege(fn.procid, 'EXECUTE')
       END, TRUE
FROM fn
UNION ALL
SELECT 'table',
       CASE WHEN rel.schema_name = 'public' THEN rel.table_name
            ELSE rel.schema_name || '.' || rel.table_name END,
       rel.relid IS NOT NULL, TRUE,
       CASE
           WHEN rel.relid IS NULL THEN FALSE
           WHEN rel.schema_name = 'public' AND rel.table_name = 'container_image_identity_current_supports' THEN
               rel.relkind = 'v'
               AND 'security_invoker=true' = ANY(COALESCE(rel.reloptions, '{}'::text[]))
           ELSE rel.relkind IN ('r', 'p')
       END
FROM rel
UNION ALL
SELECT 'column',
       CASE WHEN want.schema_name = 'public' THEN want.table_name || '.' || want.column_name
            ELSE want.schema_name || '.' || want.table_name || '.' || want.column_name END,
       a.attnum IS NOT NULL,
       CASE WHEN a.attnum IS NULL THEN FALSE
            ELSE has_column_privilege(rel.relid, a.attnum, 'SELECT')
       END,
       CASE WHEN want.column_name NOT IN ('payload', 'metadata', 'details') THEN TRUE
            ELSE COALESCE(t.typname = 'jsonb' AND tn.nspname = 'pg_catalog', FALSE)
       END
FROM want
JOIN rel ON rel.schema_name = want.schema_name AND rel.table_name = want.table_name
LEFT JOIN pg_catalog.pg_attribute AS a
       ON a.attrelid = rel.relid AND a.attname = want.column_name AND NOT a.attisdropped
LEFT JOIN pg_catalog.pg_type AS t ON t.oid = a.atttypid
LEFT JOIN pg_catalog.pg_namespace AS tn ON tn.oid = t.typnamespace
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

// Probe judges the database behind db against Grants and censusFunctions
// in one statement as the pool's own role. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("servicesread: probe needs a reader pool")
	}
	schemas, tables, columns := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns))
	if err != nil {
		return Report{}, fmt.Errorf("servicesread: probe query: %w", err)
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
			return Report{}, fmt.Errorf("servicesread: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("servicesread: probe rows: %w", err)
	}
	if want := censusSchemaCount() + len(columns) + censusTableCount() + len(censusFunctions); len(found) != want {
		return Report{}, fmt.Errorf("servicesread: probe read %d rows, want %d", len(found), want)
	}
	report := Report{Verdict: VerdictCompatible}
	suppressed := map[string]bool{}
	for _, row := range found {
		switch {
		case row.kind == "schema" && !row.granted:
			report.Missing = append(report.Missing, "schema "+row.name)
		case row.kind == "function" && (!row.present || !row.granted):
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
