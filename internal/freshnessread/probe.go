// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Verdict summarizes schema and privilege readiness on the primary pool.
type Verdict string

const (
	// VerdictCompatible indicates all required schemas, base tables,
	// column types, and column SELECT grants are present.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible indicates required objects exist with missing
	// privileges, wrong relation kinds, or wrong column types.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent indicates at least one required schema or table is
	// absent from the database catalog.
	VerdictAbsent Verdict = "absent"
)

// Report is the result returned by Probe.
type Report struct {
	Verdict Verdict
	Missing []string
}

const probeQuery = `
WITH want AS (
	SELECT schema_name, table_name, column_name
	FROM unnest($1::text[], $2::text[], $3::text[]) AS t(schema_name, table_name, column_name)
),
want_schemas AS (
	SELECT DISTINCT schema_name FROM want
),
want_tables AS (
	SELECT DISTINCT schema_name, table_name FROM want
),
rel_lookup AS (
	SELECT
		wt.schema_name,
		wt.table_name,
		c.oid AS relid,
		c.relkind
	FROM want_tables wt
	LEFT JOIN pg_catalog.pg_namespace n
		ON n.nspname = wt.schema_name
	LEFT JOIN pg_catalog.pg_class c
		ON c.relnamespace = n.oid
		AND c.relname = wt.table_name
)
SELECT
	'schema'::text AS kind,
	ws.schema_name::text AS name,
	(n.oid IS NOT NULL) AS present,
	(n.oid IS NOT NULL AND has_schema_privilege(n.oid, 'USAGE')) AS granted,
	true AS shaped
FROM want_schemas ws
LEFT JOIN pg_catalog.pg_namespace n
	ON n.nspname = ws.schema_name
UNION ALL
SELECT
	'table'::text AS kind,
	rel.table_name::text AS name,
	(rel.relid IS NOT NULL) AS present,
	true AS granted,
	(rel.relid IS NOT NULL AND rel.relkind IN ('r', 'p')) AS shaped
FROM rel_lookup rel
UNION ALL
SELECT
	'column'::text AS kind,
	(want.table_name || '.' || want.column_name)::text AS name,
	(a.attnum IS NOT NULL) AS present,
	(rel.relid IS NOT NULL AND a.attnum IS NOT NULL AND has_column_privilege(rel.relid, a.attnum, 'SELECT')) AS granted,
	CASE
		WHEN want.table_name = 'fact_records' AND want.column_name = 'payload'
			THEN COALESCE(t.typname = 'jsonb' AND tn.nspname = 'pg_catalog', FALSE)
		ELSE (a.attnum IS NOT NULL)
	END AS shaped
FROM want
LEFT JOIN rel_lookup rel
	ON rel.schema_name = want.schema_name
	AND rel.table_name = want.table_name
LEFT JOIN pg_catalog.pg_attribute a
	ON a.attrelid = rel.relid
	AND a.attname = want.column_name
	AND a.attnum > 0
	AND NOT a.attisdropped
LEFT JOIN pg_catalog.pg_type t
	ON t.oid = a.atttypid
LEFT JOIN pg_catalog.pg_namespace tn
	ON tn.oid = t.typnamespace`

type probeRow struct {
	kind    string
	name    string
	present bool
	granted bool
	shaped  bool
}

// Probe verifies via PostgreSQL catalog OIDs that all required schemas,
// base/partitioned tables, column types, and ReaderRole privileges are
// ready for freshness queries.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, errors.New("freshnessread: probe requires non-nil *sql.DB")
	}
	schemas, tables, columns := censusColumns()
	expectedRows := 1 + len(freshnessTableSpecs) + len(columns)

	rows, err := db.QueryContext(ctx, probeQuery, schemas, tables, columns)
	if err != nil {
		return Report{}, fmt.Errorf("freshnessread: schema probe: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var parsed []probeRow
	for rows.Next() {
		var r probeRow
		if err := rows.Scan(&r.kind, &r.name, &r.present, &r.granted, &r.shaped); err != nil {
			return Report{}, fmt.Errorf("freshnessread: scan probe row: %w", err)
		}
		parsed = append(parsed, r)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("freshnessread: iterate probe rows: %w", err)
	}
	if len(parsed) < expectedRows {
		return Report{}, fmt.Errorf("freshnessread: short probe read (%d rows, want %d)", len(parsed), expectedRows)
	}

	absentTables := make(map[string]bool)
	var absent, incompatible bool
	var missing []string

	for _, r := range parsed {
		switch r.kind {
		case "schema":
			if !r.present {
				absent = true
				missing = append(missing, "schema "+r.name)
			} else if !r.granted {
				incompatible = true
				missing = append(missing, "schema "+r.name)
			}
		case "table":
			if !r.present {
				absent = true
				absentTables[r.name] = true
				missing = append(missing, "table "+r.name)
			} else if !r.shaped {
				incompatible = true
				absentTables[r.name] = true
				missing = append(missing, "table "+r.name)
			}
		}
	}
	for _, r := range parsed {
		if r.kind != "column" {
			continue
		}
		table, _, _ := strings.Cut(r.name, ".")
		if absentTables[table] {
			continue
		}
		if !r.present {
			absent = true
			missing = append(missing, r.name)
		} else if !r.granted || !r.shaped {
			incompatible = true
			missing = append(missing, r.name)
		}
	}

	verdict := VerdictCompatible
	if absent {
		verdict = VerdictAbsent
	} else if incompatible {
		verdict = VerdictIncompatible
	}
	return Report{Verdict: verdict, Missing: missing}, nil
}
