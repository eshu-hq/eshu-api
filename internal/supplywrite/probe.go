// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The boot schema probe is dest-owned. The arbiter ruling on #443
// allows coreserve.ProbeAdminMutationSchema only if running it
// against the full writer census live records no
// ErrAdminMutationSchemaProbeInput; run against exactly Grants()
// on the real migrated schema it returns that input error ("no
// expected shape for public.fact_records(collector_kind)") before
// any SQL — settled live at census time and re-pinned by the live
// proof (cmd/eshu-api/supplychain_suppressions_live_test.go) — so
// it cannot judge this census and this probe is the judge. Like the reader
// lane's probe, this one follows the failureread approach: core's
// grant vocabulary for the manifest, a dest-owned
// privilege-and-presence probe over the census, and the digest pin
// in grants_pin_test.go forcing a re-census on a bump. Unlike the
// reader's, every census row is judged with its own privilege —
// the writer census mixes SELECT, INSERT, and UPDATE rows over the
// same columns, and the scope-row lock capability is exactly the
// conjunction of the SELECT and UPDATE rows on ingestion_scopes
// (see grants.go), so a per-row has_column_privilege is the only
// faithful judge.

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
	// the lane writes is not present (behind the pinned migrations
	// or the wrong database).
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census tables,
// columns, and privileges (a closed vocabulary from Grants), never
// driver text, a role name, or DSN text, so the boot may log and
// surface it.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema <name>" for a missing USAGE
	// privilege, "table <name>" for an absent table or a mis-shaped
	// census object (relkind outside 'r'/'p', or the Upsert
	// transaction's ON CONFLICT arbiter index missing), and
	// "<table>.<column> <PRIVILEGE>" for an absent column, a missing
	// privilege of that row, or a census payload column that is not
	// pg_catalog.jsonb. Per-column rows of an absent or mis-shaped
	// table are suppressed: the table row already files the verdict.
	// It also lists "excess table <name> <PRIVILEGE>", "excess owner
	// table <name>", "excess schema <name> CREATE", and "excess role
	// <attribute or predefined role>" for excess privilege the
	// session role holds beyond the census INSERT/UPDATE/SELECT
	// columns (#709).
	Missing []string
}

// probeQuery reads, in one statement over the writer's own session,
// the schema USAGE verdict and, per census (table, column,
// privilege) triple, presence in pg_catalog (world-readable, so a
// least-privilege role can judge absence), the session role's
// privilege for that exact row via has_column_privilege with the
// row's own privilege keyword, and a minimal shape verdict: a
// census table must be a table (relkind 'r' or 'p', never a
// same-named view — this lane writes, so there is no view
// exception) carrying the Upsert transaction's ON CONFLICT arbiter
// — a 2-column unique index on (domain_family, fact_id) for
// fact_records and a single-column unique index on the arbiter
// column for the other tables, each backed by a primary key — and
// every census payload column must be pg_catalog.jsonb. The namespace is part of the payload
// check, because a same-named user domain (public.jsonb over
// text) would otherwise probe compatible and only fail at request
// time, where the store SQL's jsonb payload handling does not
// exist on the domain. The $1 quadruples are (schema, table,
// column, privilege) rows from censusColumns; the result carries
// one row per triple plus sentinel rows for each census schema
// and each distinct census table.
//
// Every object resolves to an OID through pg_catalog joins, and the
// privilege functions take that OID: on PostgreSQL 18 a
// schema-qualified text name (to_regclass, to_regprocedure, or the
// text forms of has_*_privilege) raises "permission denied for
// schema" when the role lacks USAGE, and the privilege functions
// raise on an absent object, so a name-resolving probe would file a
// failed probe where the Report contract names the missing piece
// (eshu-hq/eshu-api#712).
//
// The trailing 'excess' branches judge excess privilege in the same
// statement (#709), with the writer variant: the census
// INSERT/UPDATE/SELECT columns are the lane's purpose and are never
// excess, so INSERT and UPDATE count only on non-census columns of a
// census table (a table-level grant surfaces only on a census table
// that carries a column outside its INSERT/UPDATE census; a fully
// write-censused table such as fact_records does not), alongside
// per-table DELETE and TRUNCATE,
// census-table owner membership, per census schema CREATE, and the
// nine constant role rows (five pg_roles attributes over the member
// closure, fail-closed, and four predefined escalation-role
// memberships). Privileges are judged held directly or through any
// role the session role is a member of, inherited or not, so a
// NOINHERIT write group reachable by SET ROLE files excess; the
// INSERT/UPDATE membership term stays inside the non-census-column
// scoping above, so census columns remain never-excess even via a
// group. This intentionally over-approximates an INHERIT FALSE,
// SET FALSE membership, which SET ROLE cannot assume yet still files
// excess. Probe files any held excess as a Missing "excess ..."
// row, incompatible — never absent on excess alone, though an
// absent census table in the same probe still files absent with the
// excess named in Missing.
const probeQuery = `
WITH want AS (
    SELECT w.schema_name, w.table_name, w.column_name, w.privilege_name
    FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS w(schema_name, table_name, column_name, privilege_name)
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
SELECT 'table', rel.table_name,
       rel.relid IS NOT NULL, TRUE,
       -- The Upsert transaction's ON CONFLICT clauses need their
       -- arbiter indexes at request time
       -- (ensureVulnerabilitySuppressionScopeQuery ON CONFLICT
       -- (scope_id), upsertFactBatchClassified ON CONFLICT
       -- (domain_family, fact_id) since eshu#11944/#12927,
       -- enqueueProjectorWorkQuery ON CONFLICT (work_item_id), and
       -- the scope-insert trigger's ON CONFLICT (scope_id) on
       -- projector_scope_claim_fences): a schema missing an arbiter
       -- probes compatible on relkind alone and 500s at request time.
       -- scope_generations carries no ON CONFLICT on this path, so
       -- only its relkind is judged. The arbiter test is exact: for
       -- fact_records, one live 2-column unique key on exactly
       -- (domain_family, fact_id) (either column order satisfies PG
       -- arbiter inference, indnkeyatts = 2, so the legacy
       -- single-column (fact_id) key fails closed before 42P10); for
       -- the other arbiter tables, one live single-column unique key
       -- (indnkeyatts = 1) on exactly the arbiter column. Only a
       -- usable arbiter counts: indisvalid (a failed CONCURRENTLY
       -- build never enforces), indisready (a still-building index
       -- answers no conflict), indimmediate (a DEFERRABLE unique
       -- defers to commit and cannot arbitrate a row-level
       -- conflict), and indpred IS NULL (a partial predicate does
       -- not cover every conflicting row).
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE rel.relkind IN ('r', 'p')
                 AND CASE rel.table_name
                     WHEN 'scope_generations' THEN TRUE
                     WHEN 'fact_records' THEN EXISTS (
                         SELECT 1
                         FROM pg_catalog.pg_index AS i
                         WHERE i.indrelid = rel.relid
                           AND i.indisunique
                           AND i.indisvalid
                           AND i.indisready
                           AND i.indimmediate
                           AND i.indpred IS NULL
                           AND i.indnkeyatts = 2
                           AND (
                               (i.indkey[0] = (
                                   SELECT a.attnum FROM pg_catalog.pg_attribute AS a
                                   WHERE a.attrelid = rel.relid AND a.attname = 'domain_family' AND NOT a.attisdropped
                               ) AND i.indkey[1] = (
                                   SELECT a.attnum FROM pg_catalog.pg_attribute AS a
                                   WHERE a.attrelid = rel.relid AND a.attname = 'fact_id' AND NOT a.attisdropped
                               ))
                               OR
                               (i.indkey[0] = (
                                   SELECT a.attnum FROM pg_catalog.pg_attribute AS a
                                   WHERE a.attrelid = rel.relid AND a.attname = 'fact_id' AND NOT a.attisdropped
                               ) AND i.indkey[1] = (
                                   SELECT a.attnum FROM pg_catalog.pg_attribute AS a
                                   WHERE a.attrelid = rel.relid AND a.attname = 'domain_family' AND NOT a.attisdropped
                               ))
                           )
                     )
                     ELSE EXISTS (
                         SELECT 1
                         FROM pg_catalog.pg_index AS i
                         WHERE i.indrelid = rel.relid
                           AND i.indisunique
                           AND i.indisvalid
                           AND i.indisready
                           AND i.indimmediate
                           AND i.indpred IS NULL
                           AND i.indnkeyatts = 1
                           AND i.indkey[0] = (
                               SELECT a.attnum
                               FROM pg_catalog.pg_attribute AS a
                               WHERE a.attrelid = rel.relid
                                 AND a.attname = CASE rel.table_name
                                     WHEN 'fact_work_items' THEN 'work_item_id'
                                     ELSE 'scope_id' END
                                 AND NOT a.attisdropped
                           )
                     )
                 END
       END
FROM rel
UNION ALL
SELECT 'column', want.table_name || '.' || want.column_name || ' ' || want.privilege_name,
       a.attnum IS NOT NULL,
       CASE WHEN a.attnum IS NULL THEN FALSE
            ELSE has_column_privilege(rel.relid, a.attnum, want.privilege_name)
       END,
       -- Every census payload column the transaction writes
       -- (fact_records, ingestion_scopes, scope_generations, and
       -- fact_work_items) is pg_catalog.jsonb in the migrated
       -- schema, and the store SQL's jsonb handling needs it.
       CASE WHEN want.column_name <> 'payload' THEN TRUE
            ELSE COALESCE(t.typname = 'jsonb' AND t.typnamespace = 'pg_catalog'::regnamespace, FALSE)
       END
FROM want
JOIN rel ON rel.schema_name = want.schema_name AND rel.table_name = want.table_name
LEFT JOIN pg_catalog.pg_attribute AS a
       ON a.attrelid = rel.relid AND a.attname = want.column_name AND NOT a.attisdropped
LEFT JOIN pg_catalog.pg_type AS t ON t.oid = a.atttypid
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' DELETE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'DELETE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'DELETE'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' TRUNCATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'TRUNCATE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'TRUNCATE'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' INSERT', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE EXISTS (
                SELECT 1
                FROM pg_catalog.pg_attribute AS ea
                WHERE ea.attrelid = rel.relid
                  AND ea.attnum > 0
                  AND NOT ea.attisdropped
                  AND (has_column_privilege(rel.relid, ea.attnum, 'INSERT') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'INSERT')))
                  AND NOT EXISTS (
                      SELECT 1
                      FROM want AS w
                      WHERE w.schema_name = rel.schema_name
                        AND w.table_name = rel.table_name
                        AND w.column_name = ea.attname
                        AND w.privilege_name = 'INSERT'
                  )
            )
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || rel.table_name || ' UPDATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE EXISTS (
                SELECT 1
                FROM pg_catalog.pg_attribute AS ea
                WHERE ea.attrelid = rel.relid
                  AND ea.attnum > 0
                  AND NOT ea.attisdropped
                  AND (has_column_privilege(rel.relid, ea.attnum, 'UPDATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'UPDATE')))
                  AND NOT EXISTS (
                      SELECT 1
                      FROM want AS w
                      WHERE w.schema_name = rel.schema_name
                        AND w.table_name = rel.table_name
                        AND w.column_name = ea.attname
                        AND w.privilege_name = 'UPDATE'
                  )
            )
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'owner table ' || rel.table_name, TRUE,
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

// censusColumns flattens Grants to parallel (schema, table, column,
// privilege) slices in manifest order, one entry per column of
// every table row, carrying that row's privilege keyword.
func censusColumns() (schemas, tables, columns, privileges []string) {
	for _, g := range grants {
		for _, c := range g.Columns {
			schemas = append(schemas, g.Schema)
			tables = append(tables, g.Table)
			columns = append(columns, c)
			privileges = append(privileges, string(g.Privilege))
		}
	}
	return schemas, tables, columns, privileges
}

// Probe judges the database behind db against Grants in one
// statement as the pool's own role. A run failure (connect,
// timeout, driver) returns the error for the boot's closed-reason
// policy; the cause stays wrapped, so a ConnectError's Reason
// remains visible through errors.As. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("supplywrite: probe needs a writer pool")
	}
	schemas, tables, columns, privileges := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns), textArray(privileges))
	if err != nil {
		return Report{}, fmt.Errorf("supplywrite: probe query: %w", err)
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
			return Report{}, fmt.Errorf("supplywrite: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("supplywrite: probe rows: %w", err)
	}
	// One row per census schema, one per census triple, one per
	// distinct census table, plus the trailing excess rows: a short read is a failed probe, never
	// compatible.
	if want := censusSchemaCount() + len(columns) + censusTableCount() + excessRowCount(); len(found) != want {
		return Report{}, fmt.Errorf("supplywrite: probe read %d rows, want %d", len(found), want)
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
		// The display name is "<table>.<column> <PRIVILEGE>"; the
		// table display name that keys suppression is the segment
		// before the column, after the privilege suffix is cut.
		name := row.name
		if i := strings.LastIndex(name, " "); i >= 0 {
			name = name[:i]
		}
		table := name
		if i := strings.LastIndex(name, "."); i >= 0 {
			table = name[:i]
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

// censusTableCount is the number of distinct tables in Grants (a
// table with SELECT, INSERT, and UPDATE rows is one census table).
func censusTableCount() int {
	seen := map[string]bool{}
	for _, g := range grants {
		if g.Table != "" {
			seen[g.Schema+"."+g.Table] = true
		}
	}
	return len(seen)
}

// excessRowCount is the number of trailing excess rows probeQuery
// emits (#709, writer variant): per distinct census table DELETE,
// TRUNCATE, non-census-column INSERT, non-census-column UPDATE, and
// owner membership, per distinct census schema CREATE, and the nine
// constant role rows.
func excessRowCount() int {
	schemas, tables, _, _ := censusColumns()
	distinctSchemas := map[string]bool{}
	distinctTables := map[string]bool{}
	for i := range tables {
		distinctSchemas[schemas[i]] = true
		distinctTables[schemas[i]+"."+tables[i]] = true
	}
	return len(distinctTables)*5 + len(distinctSchemas) + 9
}

// textArray renders values as a one-dimensional text[] literal for
// the pgx stdlib driver's parameter encoder. The values are census
// constants (table, column, and privilege names), never caller
// input.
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
