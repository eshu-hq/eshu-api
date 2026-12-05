// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/eshu-hq/eshu/go/coreserve"
)

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census table and column exists
	// and the session role holds every census privilege, including
	// fact_records.source_uri and ingestion_scopes.{payload,scope_kind}.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means the census tables exist but a column,
	// minimal jsonb column type, or privilege is missing.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census table does not exist.
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census tables and
// columns from Grants (a closed vocabulary), never driver text, a role
// name, or DSN text.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists sorted missing requirements ("schema public",
	// "table <name>", or "<table>.<column>"). Per-column rows of an
	// absent or mis-shaped table are suppressed.
	Missing []string
}

type censusSpec struct {
	schema      string
	table       string
	column      string
	expectJSONB bool
}

var jsonbColumns = map[string]bool{
	"fact_records.payload":     true,
	"ingestion_scopes.payload": true,
}

func censusSpecsFromManifest() []censusSpec {
	specs := make([]censusSpec, 0, 18)
	for _, g := range Grants() {
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			specs = append(specs, censusSpec{schema: g.Schema})
		case coreserve.AdminMutationObjectTable:
			specs = append(specs, censusSpec{schema: g.Schema, table: g.Table})
			for _, col := range g.Columns {
				specs = append(specs, censusSpec{
					schema:      g.Schema,
					table:       g.Table,
					column:      col,
					expectJSONB: jsonbColumns[g.Table+"."+col],
				})
			}
		}
	}
	return specs
}

func buildProbeSQL(specs []censusSpec) (string, []any) {
	var b strings.Builder
	args := make([]any, 0, len(specs)*4)
	b.WriteString("WITH want(schema_name, table_name, column_name, expect_jsonb) AS (VALUES ")
	for i, s := range specs {
		if i > 0 {
			b.WriteString(", ")
		}
		base := i*4 + 1
		fmt.Fprintf(&b, "($%d::text, $%d::text, $%d::text, $%d::boolean)", base, base+1, base+2, base+3)
		args = append(args, s.schema, nullableText(s.table), nullableText(s.column), s.expectJSONB)
	}
	b.WriteString(`),
rel AS (
    SELECT
        w.schema_name,
        w.table_name,
        w.column_name,
        w.expect_jsonb,
        n.oid AS schema_oid,
        c.oid AS rel_oid,
        c.relkind::text AS relkind
    FROM want w
    LEFT JOIN pg_catalog.pg_namespace n
        ON n.nspname = w.schema_name
    LEFT JOIN pg_catalog.pg_class c
        ON c.relnamespace = n.oid
        AND c.relname = w.table_name
        AND w.table_name IS NOT NULL
),
col AS (
    SELECT
        r.schema_name,
        COALESCE(r.table_name, '') AS table_name,
        COALESCE(r.column_name, '') AS column_name,
        r.expect_jsonb,
        CASE WHEN r.schema_oid IS NOT NULL
            THEN has_schema_privilege(r.schema_oid, 'USAGE')
            ELSE false
        END AS has_schema_usage,
        r.rel_oid IS NOT NULL AS rel_exists,
        r.rel_oid IS NOT NULL AND r.relkind IN ('r', 'p') AS table_ok,
        CASE WHEN a.attnum IS NOT NULL AND r.relkind IN ('r', 'p')
            THEN has_column_privilege(r.rel_oid, a.attnum, 'SELECT')
            ELSE false
        END AS col_ok,
        CASE WHEN a.attnum IS NOT NULL
            THEN a.atttypid = 'pg_catalog.jsonb'::regtype
            ELSE false
        END AS is_jsonb
    FROM rel r
    LEFT JOIN pg_catalog.pg_attribute a
        ON r.rel_oid IS NOT NULL
        AND r.column_name IS NOT NULL
        AND a.attrelid = r.rel_oid
        AND a.attname = r.column_name
        AND a.attnum > 0
        AND NOT a.attisdropped
)
SELECT
    schema_name,
    table_name,
    column_name,
    expect_jsonb,
    has_schema_usage,
    rel_exists,
    table_ok,
    col_ok,
    is_jsonb
FROM col`)
	return b.String(), args
}

func nullableText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type probeRow struct {
	schemaName     string
	tableName      string
	columnName     string
	expectJSONB    bool
	hasSchemaUsage bool
	relExists      bool
	tableOK        bool
	colOK          bool
	isJSONB        bool
}

// Probe judges the database behind db against Grants in one statement as
// the pool's own role. It explicitly asserts fact_records.source_uri
// (so local descriptor evidence cannot silently degrade) and
// ingestion_scopes.{payload,scope_kind}, checks jsonb column types on
// fact_records.payload and ingestion_scopes.payload, and never queries
// eshu_schema_migrations. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, errors.New("servicecatalogread: Probe called with nil *sql.DB")
	}
	specs := censusSpecsFromManifest()
	query, args := buildProbeSQL(specs)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("servicecatalogread: census probe: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var parsed []probeRow
	for rows.Next() {
		var r probeRow
		if err := rows.Scan(
			&r.schemaName,
			&r.tableName,
			&r.columnName,
			&r.expectJSONB,
			&r.hasSchemaUsage,
			&r.relExists,
			&r.tableOK,
			&r.colOK,
			&r.isJSONB,
		); err != nil {
			return Report{}, fmt.Errorf("servicecatalogread: census probe scan: %w", err)
		}
		parsed = append(parsed, r)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("servicecatalogread: census probe rows: %w", err)
	}
	if len(parsed) != len(specs) {
		return Report{}, fmt.Errorf("servicecatalogread: census probe returned %d rows, want %d", len(parsed), len(specs))
	}
	return evaluateProbeRows(parsed), nil
}

func evaluateProbeRows(rows []probeRow) Report {
	var missing []string
	badTables := make(map[string]bool)
	hasAbsentTable := false
	hasIncompatible := false

	for _, r := range rows {
		if r.tableName == "" && r.columnName == "" {
			if !r.hasSchemaUsage {
				missing = append(missing, "schema "+r.schemaName)
				hasIncompatible = true
			}
			continue
		}
		if r.tableName != "" && r.columnName == "" {
			if !r.tableOK {
				badTables[r.schemaName+"."+r.tableName] = true
				missing = append(missing, "table "+qualifyTable(r.schemaName, r.tableName))
				if !r.relExists {
					hasAbsentTable = true
				} else {
					hasIncompatible = true
				}
			}
		}
	}
	for _, r := range rows {
		if r.columnName == "" || badTables[r.schemaName+"."+r.tableName] {
			continue
		}
		if !r.colOK || (r.expectJSONB && !r.isJSONB) {
			missing = append(missing, qualifyColumn(r.schemaName, r.tableName, r.columnName))
			hasIncompatible = true
		}
	}
	slices.Sort(missing)
	verdict := VerdictCompatible
	switch {
	case hasAbsentTable:
		verdict = VerdictAbsent
	case hasIncompatible:
		verdict = VerdictIncompatible
	}
	return Report{Verdict: verdict, Missing: missing}
}

func qualifyTable(schema, table string) string {
	if schema == censusSchema {
		return table
	}
	return schema + "." + table
}

func qualifyColumn(schema, table, col string) string {
	return qualifyTable(schema, table) + "." + col
}
