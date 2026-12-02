// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The boot schema probe is dest-owned. coreserve v0.6.2's
// ProbeAdminMutationSchema cannot judge these grants: its input
// validation refuses any column without an expected shape, and the
// shape catalog at the pinned parent covers only the columns the
// admin-mutation and collector-failure manifests name — no
// fact_records, ingestion_scopes, scope_generations, or
// advisory_catalog_rollup* column is shaped, settled empirically by
// running it (it returns ErrAdminMutationSchemaProbeInput before
// any SQL). So this probe follows the failureread vocabulary-pin
// approach instead: core's grant vocabulary for the manifest, a
// dest-owned privilege-and-presence probe over the census, and the
// digest pin in grants_pin_test.go forcing a re-census on a bump.
// If a later coreserve pin shapes these columns (or exports an
// advisory manifest), this probe retires in favor of core's.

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
	// the lane reads is not present (behind the pinned migrations
	// or the wrong database).
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census tables and
// columns (a closed vocabulary from Grants), never driver text, a
// role name, or DSN text, so the boot may log and surface it.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted, "schema <name>" for a missing USAGE
	// privilege, "table <name>" for an absent table or a mis-shaped
	// census object (relkind outside 'r'/'p', or the one named
	// view exception not a security-invoker view), and
	// "<table>.<column>" for an absent column, a missing SELECT, or
	// a payload column that is not pg_catalog.jsonb. Names are
	// unqualified for public objects and schema-qualified
	// ("table eshu_security.role_policy_state",
	// "eshu_security.role_policy_state.active") for any other
	// census schema, so the closed vocabulary stays unambiguous.
	// Per-column rows of an
	// absent or mis-shaped table are suppressed: the table row
	// already files the verdict.
	Missing []string
}

// probeQuery reads, in one statement over the reader's own session,
// the schema USAGE verdict and, per census table and column,
// presence in pg_catalog (world-readable, so a least-privilege role
// can judge absence — this covers both winner-support marker tables
// the same way as every other census table), the session role's
// SELECT privilege, and a minimal shape verdict: a census table
// must be a table (relkind 'r' or 'p', never a same-named view) —
// with exactly one exception, the L-CIMG read surface
// container_image_identity_current_supports, which must be a view
// (relkind 'v') carrying security_invoker=true, because only then
// do the reader's own underlying column grants gate the read (a
// security-definer view would answer with its owner's privileges
// and silently widen the role past the census). The two shape
// branches are name-exclusive: the named object can only pass
// the view branch and every other census name only the table
// branch, so a same-named plain table cannot masquerade as the
// view through the generic branch. And
// every payload column must be pg_catalog.jsonb — the namespace is
// part of the check, because a same-named user domain (public.jsonb
// over text) would otherwise probe compatible and only fail at
// request time, where the store SQL's jsonb operators do not exist
// on the domain; the owner-ledger winning_row column carries the
// same jsonb operators and the same check. The $1 triples are
// (schema, table, column) rows from censusColumns; the result
// carries one row per triple plus sentinel rows for each census
// schema and each table. Display names stay unqualified in public
// and qualify with the schema anywhere else, so the public rows
// keep their established Missing spellings byte for byte. The
// view exception stays named to its one public object: a
// same-named object in another schema can only pass the table
// branch, exactly as a same-named public table cannot pass the
// view branch. The privilege functions sit behind existence
// guards: has_schema_privilege raises (does not return false)
// when the schema is absent, and has_column_privilege likewise
// for an absent column, so unguarded calls would file a failed
// probe where the Report contract names a missing schema or
// column (settled against PostgreSQL 18).
const probeQuery = `
SELECT DISTINCT 'schema', want.schema_name, TRUE,
       CASE WHEN EXISTS (
           SELECT 1
           FROM pg_catalog.pg_namespace AS n
           WHERE n.nspname = want.schema_name
       ) THEN has_schema_privilege(want.schema_name, 'USAGE')
            ELSE FALSE
       END, TRUE
FROM unnest($1::text[], $2::text[], $3::text[]) AS want(schema_name, table_name, column_name)
UNION ALL
SELECT DISTINCT 'table',
       CASE WHEN want.schema_name = 'public' THEN want.table_name
            ELSE want.schema_name || '.' || want.table_name END,
       to_regclass(want.schema_name || '.' || want.table_name) IS NOT NULL, TRUE,
       EXISTS (
           SELECT 1
           FROM pg_catalog.pg_class AS c
           JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
           WHERE n.nspname = want.schema_name
             AND c.relname = want.table_name
             AND (
                 (
                     n.nspname = 'public'
                     AND c.relname = 'container_image_identity_current_supports'
                     AND c.relkind = 'v'
                     AND 'security_invoker=true' = ANY(COALESCE(c.reloptions, '{}'::text[]))
                 )
                 OR (
                     (n.nspname <> 'public' OR c.relname <> 'container_image_identity_current_supports')
                     AND c.relkind IN ('r', 'p')
                 )
             )
       )
FROM unnest($1::text[], $2::text[], $3::text[]) AS want(schema_name, table_name, column_name)
UNION ALL
SELECT 'column',
       CASE WHEN want.schema_name = 'public' THEN want.table_name || '.' || want.column_name
            ELSE want.schema_name || '.' || want.table_name || '.' || want.column_name END,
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
            ELSE has_column_privilege(want.schema_name || '.' || want.table_name, want.column_name, 'SELECT')
       END,
       CASE WHEN want.column_name NOT IN ('payload', 'winning_row') THEN TRUE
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
FROM unnest($1::text[], $2::text[], $3::text[]) AS want(schema_name, table_name, column_name)
`

// censusColumns flattens Grants to parallel (schema, table,
// column) slices in manifest order.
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

// Probe judges the database behind db against Grants in one
// statement as the pool's own role. A run failure (connect,
// timeout, driver) returns the error for the boot's closed-reason
// policy; the cause stays wrapped, so a ConnectError's Reason
// remains visible through errors.As. A nil db is refused.
func Probe(ctx context.Context, db *sql.DB) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("supplyread: probe needs a reader pool")
	}
	schemas, tables, columns := censusColumns()
	rows, err := db.QueryContext(ctx, probeQuery, textArray(schemas), textArray(tables), textArray(columns))
	if err != nil {
		return Report{}, fmt.Errorf("supplyread: probe query: %w", err)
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
			return Report{}, fmt.Errorf("supplyread: probe scan: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("supplyread: probe rows: %w", err)
	}
	// One row per census schema, one per census column, one per
	// census table: a short read is a failed probe, never compatible.
	if want := censusSchemaCount() + len(columns) + censusTableCount(); len(found) != want {
		return Report{}, fmt.Errorf("supplyread: probe read %d rows, want %d", len(found), want)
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
		// The display name is "<table>.<column>" in public and
		// "<schema>.<table>.<column>" anywhere else; the table
		// display name that keys suppression is everything before
		// the final column segment.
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

// textArray renders values as a one-dimensional text[] literal for
// the pgx stdlib driver's parameter encoder. The values are census
// constants (table and column names), never caller input.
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
