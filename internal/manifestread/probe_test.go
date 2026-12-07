// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifestread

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

func probeDB(t *testing.T, d probeRowsDriver) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeConnector{d})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestProbeRefusesNilDB(t *testing.T) {
	t.Parallel()
	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatal("a nil pool must refuse the probe")
	}
}

func TestProbeCompatible(t *testing.T) {
	t.Parallel()
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: fullCensusRows()}))
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe = (%v, %v), want compatible with nothing missing", report, err)
	}
}

func TestProbeIncompatibleOnMissingSchemaUsage(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "schema" && row[1] == "public" {
			rows[i] = []driver.Value{"schema", "public", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: rows}))
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"schema public"}) {
		t.Fatalf("Probe = (%v, %v), want incompatible missing schema public", report, err)
	}
}

func TestProbeIncompatibleOnMissingPrivilege(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "fact_records.payload" {
			rows[i] = []driver.Value{"column", "fact_records.payload", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: rows}))
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
		t.Fatalf("Probe = (%v, %v), want incompatible missing fact_records.payload", report, err)
	}
}

func TestProbeAbsentOnMissingTable(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "generation_retention_events" {
			rows[i] = []driver.Value{"table", "generation_retention_events", false, true, false}
		}
		if row[0] == "column" {
			if name, _ := row[1].(string); strings.HasPrefix(name, "generation_retention_events.") {
				rows[i] = []driver.Value{"column", name, false, false, false}
			}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: rows}))
	if err != nil || report.Verdict != VerdictAbsent || !slices.Equal(report.Missing, []string{"table generation_retention_events"}) {
		t.Fatalf("Probe = (%v, %v), want absent naming only table generation_retention_events", report, err)
	}
}

func TestProbeIncompatibleOnWrongRelkind(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "ingestion_scopes" {
			rows[i] = []driver.Value{"table", "ingestion_scopes", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: rows}))
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"table ingestion_scopes"}) {
		t.Fatalf("Probe = (%v, %v), want incompatible for same-named view", report, err)
	}
}

func TestProbeIncompatibleOnPayloadWrongType(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "fact_records.payload" {
			rows[i] = []driver.Value{"column", "fact_records.payload", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: rows}))
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
		t.Fatalf("Probe = (%v, %v), want incompatible for non-jsonb payload", report, err)
	}
}

func TestProbeQueryPinsPgCatalogOIDsAndJSONB(t *testing.T) {
	t.Parallel()
	for _, banned := range []string{"to_regclass(", "to_regprocedure(", "has_schema_privilege(want.", "has_column_privilege(want."} {
		if strings.Contains(probeQuery, banned) {
			t.Errorf("probeQuery uses banned text-resolving call %q", banned)
		}
	}
	for _, want := range []string{
		"has_schema_privilege(n.oid, 'USAGE')",
		"has_column_privilege(rel.relid, a.attnum, 'SELECT')",
		"rel.relkind IN ('r', 'p')",
		"t.typname = 'jsonb' AND t.typnamespace = 'pg_catalog'::regnamespace",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Errorf("probeQuery lacks %q", want)
		}
	}
}

func TestProbeErrorPaths(t *testing.T) {
	t.Parallel()
	if _, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: fullCensusRows()[:3]})); err == nil {
		t.Fatal("a short probe read must fail")
	}
	boom := errors.New("dial failed")
	if _, err := Probe(context.Background(), probeDB(t, probeRowsDriver{err: boom})); !errors.Is(err, boom) {
		t.Fatalf("query err = %v, want wrapped %v", err, boom)
	}
	badRow := [][]driver.Value{{"schema", "public", "not-a-bool", true, true}}
	if _, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: badRow})); err == nil {
		t.Fatal("scan failure must fail probe")
	}
	rowBoom := errors.New("cursor broken")
	if _, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: fullCensusRows(), nextErr: rowBoom})); !errors.Is(err, rowBoom) {
		t.Fatalf("rows.Err = %v, want wrapped %v", err, rowBoom)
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
	report, err := Probe(context.Background(), probeDB(t, probeRowsDriver{rows: rows}))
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
