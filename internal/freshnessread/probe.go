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
	// It also lists "excess table <name> <PRIVILEGE>", "excess owner
	// table <name>", "excess schema <name> CREATE", and "excess role
	// <attribute or predefined role>" for excess privilege the
	// session role holds (#709).
	Missing []string
}

// probeQuery is the single pg_catalog statement Probe runs: census
// schema, table, and column rows, then the trailing excess rows.
//
// The trailing 'excess' branches judge excess privilege in the same
// statement (#709): kind 'excess', present TRUE, granted = excess
// held, shaped TRUE — per distinct census table INSERT, UPDATE,
// DELETE, TRUNCATE, and MAINTAIN (INSERT and UPDATE also by column,
// which has_table_privilege cannot see), census-table owner
// membership, per census schema CREATE, and nine constant role rows
// (the pg_roles attributes rolsuper, rolcreaterole, rolcreatedb,
// rolreplication, rolbypassrls over the member closure, fail-closed
// when no closure row matches, and membership in pg_write_all_data,
// pg_read_all_data, pg_write_server_files, and
// pg_execute_server_program). Privileges are judged held directly
// or through any role the session role is a member of, inherited
// or not: each excess boolean also holds when a member role holds
// the privilege, so a NOINHERIT write group reachable by SET ROLE
// files excess. This intentionally over-approximates an INHERIT
// FALSE, SET FALSE membership, which SET ROLE cannot assume yet
// still files excess, exactly as the owner and predefined rows
// already judge membership. Each privilege gets its own
// has_*_privilege call; Probe files any held excess as a Missing
// "excess ..." row, which the verdict rule below reads
// incompatible — never absent on excess alone, though an absent
// census table in the same probe still files absent with the
// excess named in Missing — and never a probe error.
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
		c.relkind,
		c.relowner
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
	ON tn.oid = t.typnamespace
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' INSERT', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'INSERT')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'INSERT'))
                 OR EXISTS (
                     SELECT 1
                     FROM pg_catalog.pg_attribute AS ea
                     WHERE ea.attrelid = rel.relid
                       AND ea.attnum > 0
                       AND NOT ea.attisdropped
                       AND (has_column_privilege(rel.relid, ea.attnum, 'INSERT') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'INSERT')))
                 )
       END, TRUE
FROM rel_lookup AS rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' UPDATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'UPDATE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'UPDATE'))
                 OR EXISTS (
                     SELECT 1
                     FROM pg_catalog.pg_attribute AS ea
                     WHERE ea.attrelid = rel.relid
                       AND ea.attnum > 0
                       AND NOT ea.attisdropped
                       AND (has_column_privilege(rel.relid, ea.attnum, 'UPDATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'UPDATE')))
                 )
       END, TRUE
FROM rel_lookup AS rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' DELETE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'DELETE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'DELETE'))
       END, TRUE
FROM rel_lookup AS rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' TRUNCATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'TRUNCATE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'TRUNCATE'))
       END, TRUE
FROM rel_lookup AS rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' MAINTAIN', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'MAINTAIN')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'MAINTAIN'))
       END, TRUE
FROM rel_lookup AS rel
UNION ALL
SELECT 'excess', 'owner table ' || rel.table_name, TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE COALESCE(pg_has_role(rel.relowner, 'MEMBER'), FALSE)
       END, TRUE
FROM rel_lookup AS rel
UNION ALL
SELECT 'excess', 'schema ' || s.schema_name || ' CREATE', TRUE,
       COALESCE((SELECT has_schema_privilege(n.oid, 'CREATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_schema_privilege(mr.oid, n.oid, 'CREATE')) FROM pg_catalog.pg_namespace AS n WHERE n.nspname = s.schema_name), FALSE), TRUE
FROM (SELECT DISTINCT schema_name FROM rel_lookup) AS s
UNION ALL
SELECT 'excess', 'role rolsuper', TRUE,
       COALESCE((SELECT bool_or(r.rolsuper) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolcreaterole', TRUE,
       COALESCE((SELECT bool_or(r.rolcreaterole) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolcreatedb', TRUE,
       COALESCE((SELECT bool_or(r.rolcreatedb) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolreplication', TRUE,
       COALESCE((SELECT bool_or(r.rolreplication) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolbypassrls', TRUE,
       COALESCE((SELECT bool_or(r.rolbypassrls) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role pg_write_all_data', TRUE,
       COALESCE(pg_has_role('pg_write_all_data', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'role pg_read_all_data', TRUE,
       COALESCE(pg_has_role('pg_read_all_data', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'role pg_write_server_files', TRUE,
       COALESCE(pg_has_role('pg_write_server_files', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'role pg_execute_server_program', TRUE,
       COALESCE(pg_has_role('pg_execute_server_program', 'MEMBER'), FALSE), TRUE
`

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
	expectedRows := 1 + len(freshnessTableSpecs) + len(columns) + excessRowCount()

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
		case "excess":
			if r.granted {
				incompatible = true
				missing = append(missing, "excess "+r.name)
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

// excessRowCount is the number of trailing excess rows probeQuery
// emits (#709): per distinct census table INSERT, UPDATE, DELETE,
// TRUNCATE, MAINTAIN, and owner membership, per distinct census
// schema CREATE, and the nine constant role rows.
func excessRowCount() int {
	schemas, tables, _ := censusColumns()
	distinctSchemas := map[string]bool{}
	distinctTables := map[string]bool{}
	for i := range tables {
		distinctSchemas[schemas[i]] = true
		distinctTables[schemas[i]+"."+tables[i]] = true
	}
	return len(distinctTables)*6 + len(distinctSchemas) + 9
}
