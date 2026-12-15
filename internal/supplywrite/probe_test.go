// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// probeRowsDriver serves one scripted result set: (kind, name,
// present, granted, shaped) rows, so Probe's verdict mapping runs
// without a server. The live proof runs the real query.
type probeRowsDriver struct {
	rows [][]driver.Value
	err  error
}

func (d probeRowsDriver) Open(string) (driver.Conn, error) { return probeConn{d: d}, nil }

type probeConnector struct{ d probeRowsDriver }

func (c probeConnector) Connect(context.Context) (driver.Conn, error) { return probeConn(c), nil }
func (c probeConnector) Driver() driver.Driver                        { return c.d }

type probeConn probeConnector

func (probeConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (probeConn) Close() error                             { return nil }
func (probeConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (probeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c probeConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.d.err != nil {
		return nil, c.d.err
	}
	return &probeRows{rows: c.d.rows}, nil
}

type probeRows struct {
	rows [][]driver.Value
	next int
}

func (probeRows) Columns() []string { return []string{"kind", "name", "present", "granted", "shaped"} }
func (probeRows) Close() error      { return nil }

func (r *probeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

// fullCensusRows is the all-present, all-granted probe answer over
// the real census. Column display names follow probeQuery:
// "<table>.<column> <PRIVILEGE>".
func fullCensusRows() [][]driver.Value {
	var rows [][]driver.Value
	seenSchema := map[string]bool{}
	seenTable := map[string]bool{}
	schemas, tables, columns, privileges := censusColumns()
	for i := range tables {
		if !seenSchema[schemas[i]] {
			seenSchema[schemas[i]] = true
			rows = append(rows, []driver.Value{"schema", schemas[i], true, true, true})
		}
		if !seenTable[tables[i]] {
			seenTable[tables[i]] = true
			rows = append(rows, []driver.Value{"table", tables[i], true, true, true})
		}
		rows = append(rows, []driver.Value{"column", tables[i] + "." + columns[i] + " " + privileges[i], true, true, true})
	}
	for i := 0; i < len(seenTable)*5+len(seenSchema)+9; i++ {
		rows = append(rows, []driver.Value{"excess", "role pg_read_all_data", true, false, true})
	}
	return rows
}

func probeDB(t *testing.T, rows [][]driver.Value, err error) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeConnector{probeRowsDriver{rows: rows, err: err}})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestProbeRefusesNilDB(t *testing.T) {
	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatal("a nil pool must refuse the probe")
	}
}

func TestProbeCompatible(t *testing.T) {
	report, err := Probe(context.Background(), probeDB(t, fullCensusRows(), nil))
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe = (%v, %v), want compatible with nothing missing", report, err)
	}
}

// TestProbeIncompatibleOnMissingPrivilege pins the per-row judge: a
// column granted for SELECT and INSERT but refused for UPDATE
// files exactly the UPDATE triple — the writer census deliberately
// overlaps columns across privileges, so a privilege-blind probe
// would miss it.
func TestProbeIncompatibleOnMissingPrivilege(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "fact_records.payload UPDATE" {
			rows[i] = []driver.Value{"column", "fact_records.payload UPDATE", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"fact_records.payload UPDATE"}) {
		t.Fatalf("Missing = %v, want the one ungranted privilege triple", report.Missing)
	}
}

func TestProbeAbsentOnMissingTable(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "projector_scope_claim_fences" {
			rows[i] = []driver.Value{"table", "projector_scope_claim_fences", false, true, false}
		}
		if row[0] == "column" {
			if name, _ := row[1].(string); strings.HasPrefix(name, "projector_scope_claim_fences.") {
				rows[i] = []driver.Value{"column", name, false, false, false}
			}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictAbsent {
		t.Fatalf("Probe = (%v, %v), want absent", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table projector_scope_claim_fences"}) {
		t.Fatalf("Missing = %v, want only the absent table (per-column rows suppressed)", report.Missing)
	}
}

func TestProbeIncompatibleOnWrongRelkind(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "fact_records" {
			rows[i] = []driver.Value{"table", "fact_records", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a same-named view", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table fact_records"}) {
		t.Fatalf("Missing = %v, want the mis-shaped table named once", report.Missing)
	}
}

// TestProbeIncompatibleOnPayloadWrongType pins the shape leg: every
// fact_records.payload triple (SELECT, INSERT, UPDATE) carries the
// same shaped verdict, so a mis-typed payload files one missing
// row per privilege triple of that column and nothing else.
func TestProbeIncompatibleOnPayloadWrongType(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if name, _ := row[1].(string); strings.HasPrefix(name, "fact_records.payload ") {
			rows[i] = []driver.Value{"column", name, true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a non-jsonb payload", report, err)
	}
	want := []string{"fact_records.payload INSERT", "fact_records.payload SELECT", "fact_records.payload UPDATE"}
	if !slices.Equal(report.Missing, want) {
		t.Fatalf("Missing = %v, want the mis-typed payload triples", report.Missing)
	}
}

// TestProbeQueryPinsPgCatalogJSONB pins the namespace half of the
// payload shape check: the fake driver above cannot evaluate SQL,
// so this test pins the statement text itself. A user domain
// public.jsonb over text shares the typname 'jsonb'; only a
// pg_catalog namespace requirement keeps such a column from
// probing compatible and then failing at request time. The check
// covers every census payload column the transaction writes
// (fact_records, ingestion_scopes, scope_generations, and
// fact_work_items payloads are all pg_catalog.jsonb in the
// migrated schema), not only fact_records.payload.
func TestProbeQueryPinsPgCatalogJSONB(t *testing.T) {
	if !strings.Contains(probeQuery, "t.typnamespace = 'pg_catalog'::regnamespace") {
		t.Fatal("probeQuery judges payload shape by typname alone: a same-named domain outside pg_catalog would probe compatible")
	}
	if !strings.Contains(probeQuery, "CASE WHEN want.column_name <> 'payload' THEN TRUE") {
		t.Fatal("probeQuery must scope the jsonb shape check to every census payload column")
	}
	if strings.Contains(probeQuery, "want.table_name <> 'fact_records'") {
		t.Fatal("probeQuery scopes the jsonb check to fact_records.payload alone: a mis-typed ingestion_scopes, scope_generations, or fact_work_items payload would probe compatible")
	}
}

// TestProbeQueryPinsArbiterIndexes pins the ON CONFLICT arbiter
// half of the table shape check: the fake driver above cannot
// evaluate SQL, so this test pins the statement text itself. A
// schema missing an arbiter index probes compatible on relkind
// alone and 500s at request time, where the Upsert transaction's
// ON CONFLICT clauses need their inference arbiters. The arbiters
// are the exact ON CONFLICT targets the pinned SQL executes:
// scope_id on ingestion_scopes
// (ensureVulnerabilitySuppressionScopeQuery) and on
// projector_scope_claim_fences (the scope-insert trigger),
// work_item_id on fact_work_items (enqueueProjectorWorkQuery), and
// the dual-mode fact_records arbiter (upsertFactBatchClassified):
// the legacy single-column (fact_id) unique or the Stage 2B
// partitioned composite (domain_family, fact_id) unique in that
// order (pinned by TestProbeQueryPinsFactRecordsDualArbiter);
// scope_generations carries no ON CONFLICT on this path and is
// exempted by exact name. Every leg demands a ready, valid,
// non-partial unique (pinned by TestProbeQueryRejectsArbiterImpostors),
// so a partial or invalid arbiter fails closed instead of 500ing.
func TestProbeQueryPinsArbiterIndexes(t *testing.T) {
	for _, want := range []string{
		"pg_catalog.pg_index",
		"i.indisunique",
		"i.indnkeyatts = 1",
		"i.indkey[0]",
		"WHEN 'fact_records' THEN EXISTS (",
		"WHEN 'fact_work_items' THEN 'work_item_id'",
		"ELSE 'scope_id'",
		"WHEN 'scope_generations' THEN TRUE",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Fatalf("probeQuery lacks the arbiter index check %q: a dropped ON CONFLICT arbiter would probe compatible", want)
		}
	}
}

// TestProbeIncompatibleOnMissingArbiter pins the arbiter verdict:
// a table whose arbiter index is gone keeps its relkind but
// loses its shape, so the probe must file incompatible naming
// the table once (per-column rows suppressed, as with any
// mis-shaped table). The dropped-arbiter schema this models is
// proven live: the arbiter leg drops a fence primary key on a
// scratch schema and requires exactly this verdict.
func TestProbeIncompatibleOnMissingArbiter(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "projector_scope_claim_fences" {
			rows[i] = []driver.Value{"table", "projector_scope_claim_fences", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a missing arbiter index", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table projector_scope_claim_fences"}) {
		t.Fatalf("Missing = %v, want the arbiter-less table named once", report.Missing)
	}
}

// TestProbeQueryPerRowPrivilege pins that the probe judges each
// census triple with its own privilege keyword: the
// has_column_privilege call must take want.privilege_name, never a
// literal — a literal 'SELECT' would probe a role missing every
// INSERT and UPDATE row as compatible.
func TestProbeQueryPerRowPrivilege(t *testing.T) {
	if !strings.Contains(probeQuery, "has_column_privilege(rel.relid, a.attnum, want.privilege_name)") {
		t.Fatal("probeQuery must judge each triple with its row's own privilege")
	}
	if strings.Contains(probeQuery, "has_column_privilege(rel.relid, a.attnum, 'SELECT')") {
		t.Fatal("probeQuery judges a literal SELECT: writer INSERT/UPDATE rows would never be probed")
	}
}

// TestProbeQueryResolvesByCatalogOID pins how the probe names
// objects: every census schema, table, and column resolves through
// world-readable pg_catalog joins to an OID, and the privilege
// functions take that OID. On PostgreSQL 18 a schema-qualified text
// name (to_regclass, to_regprocedure, or the text forms of the
// has_*_privilege functions) raises "permission denied for schema"
// when the role lacks USAGE, and the privilege functions raise on an
// absent object, so a name-resolving probe would file a failed probe
// where the Report contract names the missing schema, table, or
// column (eshu-hq/eshu-api#712). The fake driver cannot evaluate SQL,
// so this pins the statement text.
func TestProbeQueryResolvesByCatalogOID(t *testing.T) {
	for _, banned := range []string{"to_regclass(", "to_regprocedure(", "has_schema_privilege(want", "has_column_privilege(want", "has_function_privilege('public"} {
		if strings.Contains(probeQuery, banned) {
			t.Errorf("probeQuery resolves a name with %q: it raises without schema USAGE", banned)
		}
	}
	for _, want := range []string{
		"has_schema_privilege(n.oid, 'USAGE')",
		"has_column_privilege(rel.relid, a.attnum, want.privilege_name)",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Errorf("probeQuery lacks %q", want)
		}
	}
}

func TestProbeShortReadFails(t *testing.T) {
	if _, err := Probe(context.Background(), probeDB(t, fullCensusRows()[:3], nil)); err == nil {
		t.Fatal("a short probe read must fail, never read compatible")
	}
}

func TestProbeQueryErrorPropagates(t *testing.T) {
	boom := errors.New("dial failed")
	if _, err := Probe(context.Background(), probeDB(t, nil, boom)); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the wrapped query failure", err)
	}
}

// TestProbeIncompatibleOnExcessPrivilege pins the #709 verdict
// mapping: one held excess row over an otherwise full census files
// incompatible naming only the excess, while the all-unheld excess
// rows fullCensusRows carries stay compatible (the compatible
// verdict cases above).
func TestProbeIncompatibleOnExcessPrivilege(t *testing.T) {
	rows := fullCensusRows()
	flipped := false
	for i, row := range rows {
		if row[0] == "excess" {
			rows[i] = []driver.Value{"excess", "table fact_records DELETE", true, true, true}
			flipped = true
			break
		}
	}
	if !flipped {
		t.Fatal("fullCensusRows carries no excess rows")
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for held excess privilege", report, err)
	}
	if !slices.Equal(report.Missing, []string{"excess table fact_records DELETE"}) {
		t.Fatalf("Missing = %v, want only the held excess", report.Missing)
	}
}

// TestProbeQueryChecksExcessPrivilege pins the #709 writer variant
// in the statement text: DELETE and TRUNCATE at table level,
// INSERT/UPDATE only on non-census columns, owner membership,
// schema CREATE, and the role rows — never the reader write
// refusal, which would refuse every correctly provisioned writer
// (its census INSERT/UPDATE columns are the lane's purpose). The
// fake driver cannot evaluate SQL, so this pins the text.
func TestProbeQueryChecksExcessPrivilege(t *testing.T) {
	for _, want := range []string{
		"'excess'",
		"has_table_privilege(rel.relid, 'DELETE')",
		"has_table_privilege(rel.relid, 'TRUNCATE')",
		"has_column_privilege(rel.relid, ea.attnum, 'INSERT')",
		"has_column_privilege(rel.relid, ea.attnum, 'UPDATE')",
		"w.privilege_name = 'INSERT'",
		"pg_has_role(rel.relowner, 'MEMBER')",
		"has_schema_privilege(n.oid, 'CREATE')",
		"pg_catalog.pg_roles",
		"pg_has_role('pg_write_all_data', 'MEMBER')",
		"pg_has_role('pg_read_all_data', 'MEMBER')",
		"pg_has_role('pg_write_server_files', 'MEMBER')",
		"pg_has_role('pg_execute_server_program', 'MEMBER')",
		"'role rolsuper'",
		"'role rolcreaterole'",
		"'role rolcreatedb'",
		"'role rolreplication'",
		"'role rolbypassrls'",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Errorf("probeQuery lacks excess check %q", want)
		}
	}
	for _, banned := range []string{"has_table_privilege(rel.relid, 'INSERT')", "has_table_privilege(rel.relid, 'UPDATE')", "has_table_privilege(rel.relid, 'MAINTAIN')"} {
		if strings.Contains(probeQuery, banned) {
			t.Errorf("probeQuery contains %q: excess privileges must be judged one call per privilege with the lane's own predicate", banned)
		}
	}
}
