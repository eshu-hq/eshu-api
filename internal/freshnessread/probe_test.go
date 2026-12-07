// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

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

type probeRowsDriver struct {
	rows    [][]driver.Value
	err     error
	nextErr error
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
	return &probeRows{rows: c.d.rows, nextErr: c.d.nextErr}, nil
}

type probeRows struct {
	rows    [][]driver.Value
	next    int
	nextErr error
}

func (probeRows) Columns() []string { return []string{"kind", "name", "present", "granted", "shaped"} }
func (probeRows) Close() error      { return nil }

func (r *probeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		if r.nextErr != nil {
			return r.nextErr
		}
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

func fullCensusRows() [][]driver.Value {
	var rows [][]driver.Value
	seenSchema := map[string]bool{}
	seenTable := map[string]bool{}
	schemas, tables, columns := censusColumns()
	for i := range tables {
		if !seenSchema[schemas[i]] {
			seenSchema[schemas[i]] = true
			rows = append(rows, []driver.Value{"schema", schemas[i], true, true, true})
		}
		if !seenTable[tables[i]] {
			seenTable[tables[i]] = true
			rows = append(rows, []driver.Value{"table", tables[i], true, true, true})
		}
		rows = append(rows, []driver.Value{"column", tables[i] + "." + columns[i], true, true, true})
	}
	for i := 0; i < len(seenTable)*6+len(seenSchema)+9; i++ {
		rows = append(rows, []driver.Value{"excess", "role pg_read_all_data", true, false, true})
	}
	return rows
}

func probeDB(t *testing.T, rows [][]driver.Value, err, nextErr error) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeConnector{probeRowsDriver{rows: rows, err: err, nextErr: nextErr}})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestProbeRefusesNilDB(t *testing.T) {
	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatal("a nil pool must refuse the probe")
	}
}

func TestProbeCompatible(t *testing.T) {
	report, err := Probe(context.Background(), probeDB(t, fullCensusRows(), nil, nil))
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe = (%v, %v), want compatible with nothing missing", report, err)
	}
}

func TestProbeIncompatibleOnMissingPrivilege(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "changed_since_links.delta_rows" {
			rows[i] = []driver.Value{"column", "changed_since_links.delta_rows", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"changed_since_links.delta_rows"}) {
		t.Fatalf("Missing = %v, want changed_since_links.delta_rows", report.Missing)
	}
}

func TestProbeIncompatibleOnMissingSchemaUsage(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "schema" && row[1] == "public" {
			rows[i] = []driver.Value{"schema", "public", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"schema public"}) {
		t.Fatalf("Missing = %v, want schema public", report.Missing)
	}
}

func TestProbeAbsentOnMissingTableSuppressesColumns(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "changed_since_scope_cursor" {
			rows[i] = []driver.Value{"table", "changed_since_scope_cursor", false, true, false}
		}
		if row[0] == "column" {
			if name, _ := row[1].(string); strings.HasPrefix(name, "changed_since_scope_cursor.") {
				rows[i] = []driver.Value{"column", name, false, false, false}
			}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil, nil))
	if err != nil || report.Verdict != VerdictAbsent {
		t.Fatalf("Probe = (%v, %v), want absent", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table changed_since_scope_cursor"}) {
		t.Fatalf("Missing = %v, want only table changed_since_scope_cursor", report.Missing)
	}
}

func TestProbeIncompatibleOnWrongRelkind(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "fact_records" {
			rows[i] = []driver.Value{"table", "fact_records", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table fact_records"}) {
		t.Fatalf("Missing = %v, want [table fact_records]", report.Missing)
	}
}

func TestProbeIncompatibleOnJSONBWrongType(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "fact_records.payload" {
			rows[i] = []driver.Value{"column", "fact_records.payload", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("fact_records.payload: Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
		t.Fatalf("Missing = %v, want [fact_records.payload]", report.Missing)
	}
}

func TestProbeQueryPinsCatalogOIDsRelkindAndJSONB(t *testing.T) {
	for _, banned := range []string{
		"to_regclass(",
		"has_schema_privilege(want.",
		"has_column_privilege(want.",
	} {
		if strings.Contains(probeQuery, banned) {
			t.Fatalf("probeQuery contains %q: resolves via name lookup instead of OIDs", banned)
		}
	}
	for _, want := range []string{
		"has_schema_privilege(n.oid, 'USAGE')",
		"has_column_privilege(rel.relid, a.attnum, 'SELECT')",
		"rel.relkind IN ('r', 'p')",
		"t.typname = 'jsonb' AND tn.nspname = 'pg_catalog'",
		"want.table_name = 'fact_records' AND want.column_name = 'payload'",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Fatalf("probeQuery lacks %q", want)
		}
	}
}

func TestProbeErrorPaths(t *testing.T) {
	if _, err := Probe(context.Background(), probeDB(t, fullCensusRows()[:3], nil, nil)); err == nil {
		t.Fatal("a short probe read must fail")
	}
	boom := errors.New("dial failed")
	if _, err := Probe(context.Background(), probeDB(t, nil, boom, nil)); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped query error", err)
	}
	badRows := [][]driver.Value{{"schema", "public", "not-a-bool", true, true}}
	if _, err := Probe(context.Background(), probeDB(t, badRows, nil, nil)); err == nil {
		t.Fatal("Probe must fail when rows.Scan returns an error")
	}
	streamErr := errors.New("stream reset")
	if _, err := Probe(context.Background(), probeDB(t, fullCensusRows(), nil, streamErr)); !errors.Is(err, streamErr) {
		t.Fatalf("Probe err = %v, want %v from rows.Err", err, streamErr)
	}
	missingSchema := fullCensusRows()
	for i, row := range missingSchema {
		if row[0] == "schema" && row[1] == "public" {
			missingSchema[i] = []driver.Value{"schema", "public", false, false, true}
		}
	}
	if rep, err := Probe(context.Background(), probeDB(t, missingSchema, nil, nil)); err != nil || rep.Verdict != VerdictAbsent || !slices.Equal(rep.Missing, []string{"schema public"}) {
		t.Fatalf("missing schema = (%v, %v), want absent [schema public]", rep, err)
	}
	missingCol := fullCensusRows()
	for i, row := range missingCol {
		if row[0] == "column" && row[1] == "fact_work_items.failure_details" {
			missingCol[i] = []driver.Value{"column", "fact_work_items.failure_details", false, false, false}
		}
	}
	if rep, err := Probe(context.Background(), probeDB(t, missingCol, nil, nil)); err != nil || rep.Verdict != VerdictAbsent || !slices.Equal(rep.Missing, []string{"fact_work_items.failure_details"}) {
		t.Fatalf("missing column = (%v, %v), want absent [fact_work_items.failure_details]", rep, err)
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
	report, err := Probe(context.Background(), probeDB(t, rows, nil, nil))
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
