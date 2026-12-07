// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidenceread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// The boot schema probe is dest-owned and uses world-readable pg_catalog
// OID joins so PostgreSQL 18.7 never raises "permission denied for schema"
// when the reader role lacks schema USAGE. Every census relation must be
// an ordinary or partitioned table (relkind IN ('r', 'p')), and every
// JSONB column (canonical_write, detail, details, metadata, payload,
// recommended_action, source_handles) must resolve to pg_catalog.jsonb.

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census relation and column exists with
	// the required shape and the session role holds every census privilege.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means every census relation exists in pg_catalog,
	// but a shape requirement, column, or privilege is missing.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census relation does not exist in pg_catalog.
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census schemas, tables,
// and columns (a closed vocabulary from Grants), never driver text, a role
// name, or DSN text.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema <name>" for a missing USAGE privilege,
	// "table <name>" for an absent relation or a mis-shaped object, and
	// "<table>.<column>" for an absent column, missing SELECT privilege, or
	// a JSONB column that is not pg_catalog.jsonb. Per-column rows of an
	// absent or mis-shaped relation are suppressed.
	// It also lists "excess table <name> <PRIVILEGE>", "excess owner
	// table <name>", "excess schema <name> CREATE", and "excess role
	// <attribute or predefined role>" for excess privilege the
	// session role holds (#709).
	Missing []string
}

// probeQuery judges schema USAGE, relation existence/relkind, and
// per-column existence/SELECT privilege/jsonb type in one catalog query
// using OID joins only.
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
    SELECT w.schema_name, w.table_name, w.column_name
    FROM unnest($1::text[], $2::text[], $3::text[]) AS w(schema_name, table_name, column_name)
),
rel AS (
    SELECT DISTINCT want.schema_name, want.table_name, c.oid AS relid, c.relkind, c.relowner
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
       CASE WHEN rel.relid IS NULL THEN FALSE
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
       CASE WHEN want.column_name NOT IN ('canonical_write', 'detail', 'details', 'metadata', 'payload', 'recommended_action', 'source_handles') THEN TRUE
            ELSE COALESCE(t.typname = 'jsonb' AND tn.nspname = 'pg_catalog', FALSE)
       END
FROM want
JOIN rel ON rel.schema_name = want.schema_name AND rel.table_name = want.table_name
LEFT JOIN pg_catalog.pg_attribute AS a
       ON a.attrelid = rel.relid AND a.attname = want.column_name AND NOT a.attisdropped
LEFT JOIN pg_catalog.pg_type AS t ON t.oid = a.atttypid
LEFT JOIN pg_catalog.pg_namespace AS tn ON tn.oid = t.typnamespace
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' INSERT', TRUE,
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
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' UPDATE', TRUE,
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
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' DELETE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'DELETE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'DELETE'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' TRUNCATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'TRUNCATE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'TRUNCATE'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' MAINTAIN', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'MAINTAIN')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'MAINTAIN'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'owner table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END), TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE COALESCE(pg_has_role(rel.relowner, 'MEMBER'), FALSE)
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'schema ' || s.schema_name || ' CREATE', TRUE,
       COALESCE((SELECT has_schema_privilege(n.oid, 'CREATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_schema_privilege(mr.oid, n.oid, 'CREATE')) FROM pg_catalog.pg_namespace AS n WHERE n.nspname = s.schema_name), FALSE), TRUE
FROM (SELECT DISTINCT schema_name FROM rel) AS s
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

// Probe judges the database behind db against Grants in one statement as
// the pool's own role. A run failure (connect, timeout, driver) returns
// the error with cause wrapped, so a ConnectError's Reason remains visible
// through errors.As. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("evidenceread: probe needs a reader pool")
	}
	schemas, tables, columns := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns))
	if err != nil {
		return Report{}, fmt.Errorf("evidenceread: probe query: %w", err)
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
			return Report{}, fmt.Errorf("evidenceread: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("evidenceread: probe rows: %w", err)
	}
	if want := censusSchemaCount() + len(columns) + censusTableCount() + excessRowCount(); len(found) != want {
		return Report{}, fmt.Errorf("evidenceread: probe read %d rows, want %d", len(found), want)
	}
	report := Report{Verdict: VerdictCompatible}
	suppressed := map[string]bool{}
	for _, row := range found {
		switch {
		case row.kind == "schema" && !row.granted:
			report.Missing = append(report.Missing, "schema "+row.name)
		case row.kind == "excess" && row.granted:
			report.Missing = append(report.Missing, "excess "+row.name)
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

// censusColumns flattens the table rows of Grants to parallel
// (schema, table, column) slices in manifest order.
func censusColumns() (schemas, tables, columns []string) {
	for _, g := range grants {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, col := range g.Columns {
			schemas = append(schemas, g.Schema)
			tables = append(tables, g.Table)
			columns = append(columns, col)
		}
	}
	return schemas, tables, columns
}

// censusSchemaCount is the number of distinct schemas in Grants table rows.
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
