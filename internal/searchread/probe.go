// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census schema privilege, table (relkind 'r'
	// or 'p'), column, SELECT grant, and jsonb column type holds.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means every census table exists, but a schema USAGE,
	// column, SELECT privilege, or pg_catalog.jsonb type check failed.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means one or more census tables do not exist as ordinary or
	// partitioned tables (relkind IN ('r','p')).
	VerdictAbsent Verdict = "absent"
)

// Report is the structured result of Probe. Missing also lists
// "excess table <name> <PRIVILEGE>", "excess owner table <name>",
// "excess schema <name> CREATE", and "excess role <attribute or
// predefined role>" for excess privilege the role holds (#709).
type Report struct {
	Verdict Verdict
	Missing []string
}

type columnSpec struct {
	schema string
	table  string
	column string
}

// probeQuery checks census schemas (USAGE), tables (relkind IN ('r','p')), and
// columns (existence, SELECT privilege, and pg_catalog.jsonb type on
// payload/metadata/document columns) strictly from pg_catalog. It never queries
// eshu_schema_migrations. The trailing 'excess' rows judge excess privilege in
// the same statement (#709), adapted to this lane's row shape: the excess
// label rides column_name and priv_ok = NOT excess, covering per census table
// INSERT, UPDATE, DELETE, TRUNCATE, and MAINTAIN (INSERT and UPDATE also by
// column), census-table owner membership, per census schema CREATE, five
// pg_roles attributes over the member closure (fail-closed), and four
// predefined escalation-role memberships. Privileges are judged
// held directly or through any role the session role is a member of,
// inherited or not, so a NOINHERIT write group reachable by SET ROLE
// files excess; an INHERIT FALSE, SET FALSE membership still files
// excess, an accepted over-approximation consistent with the owner and
// predefined membership rows. Held excess files a verdict, never a
// probe error; the excess branches emit a census-determined row
// count in every database state (absent tables included), so an
// incomplete or over-long excess row set instead fails the probe —
// the unreturned rows would leave privilege unjudged.
const probeQuery = `
WITH want_schemas AS (
    SELECT s AS schema_name
    FROM unnest(string_to_array($1::text, ',')) AS s
),
schema_check AS (
    SELECT
        'schema'::text AS kind,
        ws.schema_name AS schema_name,
        ''::text AS table_name,
        ''::text AS column_name,
        (n.oid IS NOT NULL) AS exists_ok,
        (n.oid IS NOT NULL AND has_schema_privilege(current_user, n.oid, 'USAGE')) AS priv_ok,
        TRUE AS type_ok
    FROM want_schemas ws
    LEFT JOIN pg_catalog.pg_namespace n
      ON n.nspname = ws.schema_name
),
want_tables AS (
    SELECT t.schema_name, t.table_name
    FROM unnest(string_to_array($2::text, ','), string_to_array($3::text, ',')) AS t(schema_name, table_name)
),
table_check AS (
    SELECT
        'table'::text AS kind,
        wt.schema_name AS schema_name,
        wt.table_name AS table_name,
        ''::text AS column_name,
        (c.oid IS NOT NULL) AS exists_ok,
        (c.oid IS NOT NULL) AS priv_ok,
        TRUE AS type_ok
    FROM want_tables wt
    LEFT JOIN pg_catalog.pg_namespace n
      ON n.nspname = wt.schema_name
    LEFT JOIN pg_catalog.pg_class c
      ON c.relnamespace = n.oid
     AND c.relname = wt.table_name
     AND c.relkind IN ('r', 'p')
),
want_cols AS (
    SELECT c.schema_name, c.table_name, c.column_name
    FROM unnest(string_to_array($4::text, ','), string_to_array($5::text, ','), string_to_array($6::text, ',')) AS c(schema_name, table_name, column_name)
),
col_check AS (
    SELECT
        'column'::text AS kind,
        wc.schema_name AS schema_name,
        wc.table_name AS table_name,
        wc.column_name AS column_name,
        (c.oid IS NOT NULL AND a.attnum IS NOT NULL) AS exists_ok,
        (c.oid IS NOT NULL AND a.attnum IS NOT NULL AND has_column_privilege(current_user, c.oid, a.attnum, 'SELECT')) AS priv_ok,
        (
            c.oid IS NULL
            OR a.attnum IS NULL
            OR wc.column_name NOT IN ('payload', 'metadata', 'document')
            OR (tn.nspname = 'pg_catalog' AND ty.typname = 'jsonb')
        ) AS type_ok,
        (c.oid IS NOT NULL) AS table_exists
    FROM want_cols wc
    LEFT JOIN pg_catalog.pg_namespace n
      ON n.nspname = wc.schema_name
    LEFT JOIN pg_catalog.pg_class c
      ON c.relnamespace = n.oid
     AND c.relname = wc.table_name
     AND c.relkind IN ('r', 'p')
    LEFT JOIN pg_catalog.pg_attribute a
      ON a.attrelid = c.oid
     AND a.attname = wc.column_name
     AND a.attnum > 0
     AND NOT a.attisdropped
    LEFT JOIN pg_catalog.pg_type ty
      ON ty.oid = a.atttypid
    LEFT JOIN pg_catalog.pg_namespace tn
      ON tn.oid = ty.typnamespace
),
excess_rel AS (
    SELECT DISTINCT wt.schema_name, wt.table_name, c.oid AS relid, c.relowner
    FROM want_tables wt
    LEFT JOIN pg_catalog.pg_namespace n
      ON n.nspname = wt.schema_name
    LEFT JOIN pg_catalog.pg_class c
      ON c.relnamespace = n.oid
     AND c.relname = wt.table_name
)
SELECT kind, schema_name, table_name, column_name, exists_ok, priv_ok, type_ok
FROM schema_check
UNION ALL
SELECT kind, schema_name, table_name, column_name, exists_ok, priv_ok, type_ok
FROM table_check
UNION ALL
SELECT kind, schema_name, table_name, column_name, exists_ok, priv_ok, type_ok
FROM col_check
WHERE table_exists
UNION ALL
SELECT 'excess'::text, rel.schema_name, rel.table_name, 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' INSERT', TRUE, NOT (CASE WHEN rel.relid IS NULL THEN FALSE ELSE has_table_privilege(rel.relid, 'INSERT') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'INSERT')) OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute AS ea WHERE ea.attrelid = rel.relid AND ea.attnum > 0 AND NOT ea.attisdropped AND (has_column_privilege(rel.relid, ea.attnum, 'INSERT') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'INSERT')))) END), TRUE
FROM excess_rel AS rel
UNION ALL
SELECT 'excess'::text, rel.schema_name, rel.table_name, 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' UPDATE', TRUE, NOT (CASE WHEN rel.relid IS NULL THEN FALSE ELSE has_table_privilege(rel.relid, 'UPDATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'UPDATE')) OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute AS ea WHERE ea.attrelid = rel.relid AND ea.attnum > 0 AND NOT ea.attisdropped AND (has_column_privilege(rel.relid, ea.attnum, 'UPDATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'UPDATE')))) END), TRUE
FROM excess_rel AS rel
UNION ALL
SELECT 'excess'::text, rel.schema_name, rel.table_name, 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' DELETE', TRUE, NOT (CASE WHEN rel.relid IS NULL THEN FALSE ELSE has_table_privilege(rel.relid, 'DELETE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'DELETE')) END), TRUE
FROM excess_rel AS rel
UNION ALL
SELECT 'excess'::text, rel.schema_name, rel.table_name, 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' TRUNCATE', TRUE, NOT (CASE WHEN rel.relid IS NULL THEN FALSE ELSE has_table_privilege(rel.relid, 'TRUNCATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'TRUNCATE')) END), TRUE
FROM excess_rel AS rel
UNION ALL
SELECT 'excess'::text, rel.schema_name, rel.table_name, 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' MAINTAIN', TRUE, NOT (CASE WHEN rel.relid IS NULL THEN FALSE ELSE has_table_privilege(rel.relid, 'MAINTAIN') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'MAINTAIN')) END), TRUE
FROM excess_rel AS rel
UNION ALL
SELECT 'excess'::text, rel.schema_name, rel.table_name, 'owner table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END), TRUE, NOT (CASE WHEN rel.relid IS NULL THEN FALSE ELSE COALESCE(pg_has_role(rel.relowner, 'MEMBER'), FALSE) END), TRUE
FROM excess_rel AS rel
UNION ALL
SELECT 'excess'::text, ws.schema_name, '', 'schema ' || ws.schema_name || ' CREATE', TRUE,
       NOT COALESCE((SELECT has_schema_privilege(n.oid, 'CREATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_schema_privilege(mr.oid, n.oid, 'CREATE')) FROM pg_catalog.pg_namespace n WHERE n.nspname = ws.schema_name), FALSE), TRUE
FROM want_schemas ws
UNION ALL
SELECT 'excess'::text, '', '', 'role rolsuper', TRUE,
       NOT COALESCE((SELECT bool_or(r.rolsuper) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role rolcreaterole', TRUE,
       NOT COALESCE((SELECT bool_or(r.rolcreaterole) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role rolcreatedb', TRUE,
       NOT COALESCE((SELECT bool_or(r.rolcreatedb) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role rolreplication', TRUE,
       NOT COALESCE((SELECT bool_or(r.rolreplication) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role rolbypassrls', TRUE,
       NOT COALESCE((SELECT bool_or(r.rolbypassrls) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role pg_write_all_data', TRUE,
       NOT COALESCE(pg_has_role('pg_write_all_data', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role pg_read_all_data', TRUE,
       NOT COALESCE(pg_has_role('pg_read_all_data', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role pg_write_server_files', TRUE,
       NOT COALESCE(pg_has_role('pg_write_server_files', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess'::text, '', '', 'role pg_execute_server_program', TRUE,
       NOT COALESCE(pg_has_role('pg_execute_server_program', 'MEMBER'), FALSE), TRUE
`

type probeRow struct {
	kind       string
	schemaName string
	tableName  string
	columnName string
	existsOK   bool
	privOK     bool
	typeOK     bool
}

// Probe judges the database behind db against Grants in one pg_catalog query as
// the pool's own role.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, errors.New("searchread: probe requires non-nil *sql.DB")
	}
	schemas, tableSchemas, tableNames, colSpecs := buildProbeInputs(Grants())
	colSchemas := make([]string, len(colSpecs))
	colTables := make([]string, len(colSpecs))
	colNames := make([]string, len(colSpecs))
	for i, c := range colSpecs {
		colSchemas[i] = c.schema
		colTables[i] = c.table
		colNames[i] = c.column
	}

	rows, err := db.QueryContext(
		ctx,
		probeQuery,
		strings.Join(schemas, ","),
		strings.Join(tableSchemas, ","),
		strings.Join(tableNames, ","),
		strings.Join(colSchemas, ","),
		strings.Join(colTables, ","),
		strings.Join(colNames, ","),
	)
	if err != nil {
		return Report{}, fmt.Errorf("searchread: probe query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var parsed []probeRow
	for rows.Next() {
		var r probeRow
		if err := rows.Scan(&r.kind, &r.schemaName, &r.tableName, &r.columnName, &r.existsOK, &r.privOK, &r.typeOK); err != nil {
			return Report{}, fmt.Errorf("searchread: scan probe row: %w", err)
		}
		parsed = append(parsed, r)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("searchread: iterate probe rows: %w", err)
	}
	return classifyProbeRows(parsed, excessRowCount(schemas, tableSchemas, tableNames))
}

func buildProbeInputs(grants []coreserve.AdminMutationGrant) ([]string, []string, []string, []columnSpec) {
	schemaSet := map[string]struct{}{}
	var tableSchemas, tableNames []string
	var cols []columnSpec
	for _, g := range grants {
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			schemaSet[g.Schema] = struct{}{}
		case coreserve.AdminMutationObjectTable:
			schemaSet[g.Schema] = struct{}{}
			tableSchemas = append(tableSchemas, g.Schema)
			tableNames = append(tableNames, g.Table)
			for _, col := range g.Columns {
				cols = append(cols, columnSpec{schema: g.Schema, table: g.Table, column: col})
			}
		}
	}
	schemas := make([]string, 0, len(schemaSet))
	for s := range schemaSet {
		schemas = append(schemas, s)
	}
	slices.Sort(schemas)
	return schemas, tableSchemas, tableNames, cols
}

// excessRowCount is the number of trailing excess rows probeQuery
// emits (#709): per distinct census table INSERT, UPDATE, DELETE,
// TRUNCATE, MAINTAIN, and owner membership, per distinct census
// schema CREATE, and the nine constant role rows. Distinctness is
// over schema.table, mirroring excess_rel's DISTINCT, and the
// count holds in every database state: an absent census table
// still emits its six excess rows with priv_ok = TRUE.
func excessRowCount(schemas, tableSchemas, tableNames []string) int {
	distinctSchemas := map[string]bool{}
	for _, s := range schemas {
		distinctSchemas[s] = true
	}
	distinctTables := map[string]bool{}
	for i := range tableNames {
		distinctTables[tableSchemas[i]+"."+tableNames[i]] = true
	}
	return len(distinctTables)*6 + len(distinctSchemas) + 9
}

func classifyProbeRows(rows []probeRow, wantExcess int) (Report, error) {
	if len(rows) == 0 {
		return Report{}, errors.New("searchread: probe returned no rows")
	}
	var missing []string
	var absentTable bool
	excessRows := 0
	for _, r := range rows {
		switch r.kind {
		case "schema":
			if !r.existsOK || !r.privOK {
				missing = append(missing, "schema "+r.schemaName)
			}
		case "table":
			if !r.existsOK {
				absentTable = true
				missing = append(missing, "table "+qualifyObject(r.schemaName, r.tableName))
			}
		case "column":
			if !r.existsOK || !r.privOK || !r.typeOK {
				missing = append(missing, qualifyObject(r.schemaName, r.tableName)+"."+r.columnName)
			}
		case "excess":
			excessRows++
			if !r.privOK {
				missing = append(missing, "excess "+r.columnName)
			}
		default:
			return Report{}, fmt.Errorf("searchread: unexpected probe row kind %q", r.kind)
		}
	}
	if excessRows != wantExcess {
		return Report{}, fmt.Errorf("searchread: probe read %d excess rows, want %d", excessRows, wantExcess)
	}
	sort.Strings(missing)
	if len(missing) == 0 {
		return Report{Verdict: VerdictCompatible}, nil
	}
	if absentTable {
		return Report{Verdict: VerdictAbsent, Missing: missing}, nil
	}
	return Report{Verdict: VerdictIncompatible, Missing: missing}, nil
}

func qualifyObject(schema, table string) string {
	if schema == "" || schema == censusSchema {
		return table
	}
	return schema + "." + table
}
