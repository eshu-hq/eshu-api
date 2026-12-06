// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census table and column exists with
	// the expected shape and the session role holds every census
	// privilege (including function EXECUTE).
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means the census tables exist but a column,
	// column shape, function, or privilege is missing: the role or schema
	// is misprovisioned for the objects that are there.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census table does not exist: the schema the
	// lane reads is not present.
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census schemas,
// tables, columns, and functions (a closed vocabulary from Grants),
// never driver text, a role name, or DSN text, so the boot may log and
// surface it safely.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted:
	//   - "schema <name>" for a missing USAGE privilege,
	//   - "table <name>" for an absent or mis-shaped census object
	//     (relkind outside 'r'/'p'),
	//   - "<table>.<column>" for an absent column, missing SELECT, or a
	//     metadata/payload column that is not pg_catalog.jsonb, and
	//   - "function <signature>" for an absent census function or missing
	//     EXECUTE privilege.
	// Per-column entries for an absent or mis-shaped table are
	// suppressed.
	Missing []string
}

func censusFunctions() []string {
	var out []string
	for _, g := range grants {
		if g.Kind == coreserve.AdminMutationObjectFunction {
			out = append(out, g.Table+"("+strings.Join(g.Columns, ", ")+")")
		}
	}
	return out
}

// probeQuery checks schema USAGE, function EXECUTE, table presence and
// relkind ('r' or 'p'), and column presence/SELECT/jsonb shape via
// pg_catalog OID joins so a role without schema USAGE never aborts on
// name-resolving functions.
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
SELECT 'function', fn.signature,
       p.oid IS NOT NULL,
       COALESCE(has_function_privilege(p.oid, 'EXECUTE'), FALSE), TRUE
FROM unnest($4::text[]) AS fn(signature)
LEFT JOIN LATERAL (
    SELECT pr.oid
    FROM pg_catalog.pg_proc AS pr
    JOIN pg_catalog.pg_namespace AS n ON n.oid = pr.pronamespace
    WHERE n.nspname = 'public'
      AND pr.proname || '(' || pg_catalog.pg_get_function_identity_arguments(pr.oid) || ')' = fn.signature
) AS p ON TRUE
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
       CASE WHEN want.column_name NOT IN ('payload', 'metadata') THEN TRUE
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
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, c := range g.Columns {
			schemas = append(schemas, g.Schema)
			tables = append(tables, g.Table)
			columns = append(columns, c)
		}
	}
	return schemas, tables, columns
}

// Probe judges the database behind db against Grants in one statement
// as the pool's own role without probing eshu_schema_migrations. A nil
// db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("entityread: probe needs a reader pool")
	}
	schemas, tables, columns := censusColumns()
	functions := censusFunctions()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns), textArray(functions))
	if err != nil {
		return Report{}, fmt.Errorf("entityread: probe query: %w", err)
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
			return Report{}, fmt.Errorf("entityread: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("entityread: probe rows: %w", err)
	}
	if want := censusSchemaCount() + len(columns) + censusTableCount() + len(functions); len(found) != want {
		return Report{}, fmt.Errorf("entityread: probe read %d rows, want %d", len(found), want)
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
		if g.Kind == coreserve.AdminMutationObjectTable {
			seen[g.Schema] = true
		}
	}
	return len(seen)
}

func censusTableCount() int {
	n := 0
	for _, g := range grants {
		if g.Kind == coreserve.AdminMutationObjectTable {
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
