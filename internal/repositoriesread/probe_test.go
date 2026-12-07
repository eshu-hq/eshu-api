// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repositoriesread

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
// the real census. Display names follow probeQuery: unqualified in
// public, schema-qualified anywhere else.
func fullCensusRows() [][]driver.Value {
	var rows [][]driver.Value
	seenSchema := map[string]bool{}
	seenTable := map[string]bool{}
	schemas, tables, columns := censusColumns()
	display := func(schema, table string) string {
		if schema == "public" {
			return table
		}
		return schema + "." + table
	}
	for i := range tables {
		if !seenSchema[schemas[i]] {
			seenSchema[schemas[i]] = true
			rows = append(rows, []driver.Value{"schema", schemas[i], true, true, true})
		}
		name := display(schemas[i], tables[i])
		if !seenTable[name] {
			seenTable[name] = true
			rows = append(rows, []driver.Value{"table", name, true, true, true})
		}
		rows = append(rows, []driver.Value{"column", name + "." + columns[i], true, true, true})
	}
	for i := 0; i < len(seenTable)*6+len(seenSchema)+9; i++ {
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

func TestProbeIncompatibleOnMissingPrivilege(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "content_files.content" {
			rows[i] = []driver.Value{"column", "content_files.content", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"content_files.content"}) {
		t.Fatalf("Missing = %v, want the one ungranted column", report.Missing)
	}
}

func TestProbeAbsentOnMissingTable(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "fact_records" {
			rows[i] = []driver.Value{"table", "fact_records", false, true, false}
		}
		if row[0] == "column" {
			if name, _ := row[1].(string); strings.HasPrefix(name, "fact_records.") {
				rows[i] = []driver.Value{"column", name, false, false, false}
			}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictAbsent {
		t.Fatalf("Probe = (%v, %v), want absent", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table fact_records"}) {
		t.Fatalf("Missing = %v, want only the absent table (per-column rows suppressed)", report.Missing)
	}
}

func TestProbeIncompatibleOnWrongRelkind(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "ingestion_scopes" {
			rows[i] = []driver.Value{"table", "ingestion_scopes", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a same-named view", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table ingestion_scopes"}) {
		t.Fatalf("Missing = %v, want the mis-shaped table named once", report.Missing)
	}
}

func TestProbeIncompatibleOnMetadataWrongType(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "content_entities.metadata" {
			rows[i] = []driver.Value{"column", "content_entities.metadata", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a non-jsonb metadata", report, err)
	}
	if !slices.Equal(report.Missing, []string{"content_entities.metadata"}) {
		t.Fatalf("Missing = %v, want the mis-typed metadata column", report.Missing)
	}
}

func TestProbeIncompatibleOnPayloadWrongType(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "fact_records.payload" {
			rows[i] = []driver.Value{"column", "fact_records.payload", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a non-jsonb payload", report, err)
	}
	if !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
		t.Fatalf("Missing = %v, want the mis-typed payload column", report.Missing)
	}
}

// TestProbeQueryPinsPgCatalogJSONB pins the namespace half of the
// payload/metadata shape check: the fake driver above cannot evaluate
// SQL, so this test pins the statement text itself. A user domain
// public.jsonb over text shares the typname 'jsonb'; only a
// pg_catalog namespace requirement keeps such a column from probing
// compatible and then failing at request time on the jsonb operators
// the store SQL runs.
func TestProbeQueryPinsPgCatalogJSONB(t *testing.T) {
	if !strings.Contains(probeQuery, "t.typnamespace = 'pg_catalog'::regnamespace") {
		t.Fatal("probeQuery judges payload shape by typname alone: a same-named domain outside pg_catalog would probe compatible")
	}
	if !strings.Contains(probeQuery, "want.column_name NOT IN ('payload', 'metadata')") {
		t.Fatal("probeQuery must shape-check both payload and metadata columns")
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
		"has_column_privilege(rel.relid, a.attnum, 'SELECT')",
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
			rows[i] = []driver.Value{"excess", "table fact_records INSERT", true, true, true}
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
	if !slices.Equal(report.Missing, []string{"excess table fact_records INSERT"}) {
		t.Fatalf("Missing = %v, want only the held excess", report.Missing)
	}
}

// TestProbeQueryChecksExcessPrivilege pins the #709 excess half of
// the statement: per census table the write privileges are judged
// one privilege per has_table_privilege call (INSERT and UPDATE
// also at column level, which a table-level check cannot see), plus
// owner membership, schema CREATE, the pg_roles attributes, and the
// four predefined escalation roles, all as trailing 'excess' rows in
// the same statement. The fake driver cannot evaluate SQL, so this
// pins the text.
func TestProbeQueryChecksExcessPrivilege(t *testing.T) {
	for _, want := range []string{
		"'excess'",
		"has_table_privilege(rel.relid, 'INSERT')",
		"has_table_privilege(rel.relid, 'UPDATE')",
		"has_table_privilege(rel.relid, 'DELETE')",
		"has_table_privilege(rel.relid, 'TRUNCATE')",
		"has_table_privilege(rel.relid, 'MAINTAIN')",
		"has_column_privilege(rel.relid, ea.attnum, 'INSERT')",
		"has_column_privilege(rel.relid, ea.attnum, 'UPDATE')",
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
	for _, banned := range []string{"'INSERT, UPDATE'", "'INSERT,UPDATE'"} {
		if strings.Contains(probeQuery, banned) {
			t.Errorf("probeQuery contains %q: excess privileges must be judged one call per privilege with the lane's own predicate", banned)
		}
	}
}
