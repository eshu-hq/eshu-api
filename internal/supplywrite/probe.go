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
// — a single-column unique index on exactly the arbiter column,
// which a primary key backs — and every census payload column
// must be pg_catalog.jsonb. The namespace is part of the payload
// check, because a same-named user domain (public.jsonb over
// text) would otherwise probe compatible and only fail at request
// time, where the store SQL's jsonb payload handling does not
// exist on the domain. The $1 quadruples are (schema, table,
// column, privilege) rows from censusColumns; the result carries
// one row per triple plus sentinel rows for each census schema
// and each distinct census table. The privilege functions sit
// behind existence guards: has_schema_privilege raises (does not
// return false) when the schema is absent, and
// has_column_privilege likewise for an absent column, so
// unguarded calls would file a failed probe where the Report
// contract names a missing schema or column (settled against
// PostgreSQL 18 on the reader lane).
const probeQuery = `
SELECT DISTINCT 'schema', want.schema_name, TRUE,
       CASE WHEN EXISTS (
           SELECT 1
           FROM pg_catalog.pg_namespace AS n
           WHERE n.nspname = want.schema_name
       ) THEN has_schema_privilege(want.schema_name, 'USAGE')
            ELSE FALSE
       END, TRUE
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS want(schema_name, table_name, column_name, privilege_name)
UNION ALL
SELECT DISTINCT 'table', want.table_name,
       to_regclass(want.schema_name || '.' || want.table_name) IS NOT NULL, TRUE,
       EXISTS (
           SELECT 1
           FROM pg_catalog.pg_class AS c
           JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
           WHERE n.nspname = want.schema_name
             AND c.relname = want.table_name
             AND c.relkind IN ('r', 'p')
             -- The Upsert transaction's ON CONFLICT clauses need
             -- their arbiter indexes at request time
             -- (ensureVulnerabilitySuppressionScopeQuery ON
             -- CONFLICT (scope_id), upsertFactBatchClassified ON
             -- CONFLICT (fact_id), enqueueProjectorWorkQuery ON
             -- CONFLICT (work_item_id), and the scope-insert
             -- trigger's ON CONFLICT (scope_id) on
             -- projector_scope_claim_fences): a schema missing an
             -- arbiter probes compatible on relkind alone and 500s
             -- at request time. scope_generations carries no
             -- ON CONFLICT on this path, so only its relkind is
             -- judged. The arbiter test is exact: one single-column
             -- unique key on exactly the arbiter column (indnkeyatts
             -- = 1, so a wider unique containing the column does
             -- not satisfy inference), which a primary key backs.
             AND CASE want.table_name
                 WHEN 'scope_generations' THEN TRUE
                 ELSE EXISTS (
                     SELECT 1
                     FROM pg_catalog.pg_index AS i
                     WHERE i.indrelid = c.oid
                       AND i.indisunique
                       AND i.indnkeyatts = 1
                       AND i.indkey[0] = (
                           SELECT a.attnum
                           FROM pg_catalog.pg_attribute AS a
                           WHERE a.attrelid = c.oid
                             AND a.attname = CASE want.table_name
                                 WHEN 'fact_records' THEN 'fact_id'
                                 WHEN 'fact_work_items' THEN 'work_item_id'
                                 ELSE 'scope_id' END
                             AND NOT a.attisdropped
                       )
                 )
             END
       )
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS want(schema_name, table_name, column_name, privilege_name)
UNION ALL
SELECT 'column', want.table_name || '.' || want.column_name || ' ' || want.privilege_name,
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
            ELSE has_column_privilege(want.schema_name || '.' || want.table_name, want.column_name, want.privilege_name)
       END,
       -- Every census payload column the transaction writes
       -- (fact_records, ingestion_scopes, scope_generations, and
       -- fact_work_items) is pg_catalog.jsonb in the migrated
       -- schema, and the store SQL's jsonb handling needs it.
       CASE WHEN want.column_name <> 'payload' THEN TRUE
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
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS want(schema_name, table_name, column_name, privilege_name)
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
	// distinct census table: a short read is a failed probe, never
	// compatible.
	if want := censusSchemaCount() + len(columns) + censusTableCount(); len(found) != want {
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
