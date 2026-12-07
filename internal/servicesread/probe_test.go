// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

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
		name := tables[i]
		if schemas[i] != "public" {
			name = schemas[i] + "." + tables[i]
		}
		if !seenTable[name] {
			seenTable[name] = true
			rows = append(rows, []driver.Value{"table", name, true, true, true})
		}
		rows = append(rows, []driver.Value{"column", name + "." + columns[i], true, true, true})
	}
	for _, fn := range censusFunctions {
		rows = append(rows, []driver.Value{"function", fn, true, true, true})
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
	t.Parallel()
	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatal("a nil pool must refuse the probe")
	}
}

func TestProbeCompatible(t *testing.T) {
	t.Parallel()
	report, err := Probe(context.Background(), probeDB(t, fullCensusRows(), nil))
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe = (%v, %v), want compatible with nothing missing", report, err)
	}
}

func TestProbeIncompatibleOnMissingPrivilege(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "content_files.content" {
			rows[i] = []driver.Value{"column", "content_files.content", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"content_files.content"}) {
		t.Fatalf("Probe = (%v, %v), want incompatible missing content_files.content", report, err)
	}
}

func TestProbeIncompatibleOnMissingFunctionExecute(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "function" && row[1] == "eshu_require_content_substring_indexes_ready()" {
			rows[i] = []driver.Value{"function", "eshu_require_content_substring_indexes_ready()", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	want := []string{"function eshu_require_content_substring_indexes_ready()"}
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, want) {
		t.Fatalf("Probe = (%v, %v), want incompatible missing %v", report, err, want)
	}
}

func TestProbeIncompatibleOnMissingSchemaUsage(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "schema" {
			rows[i] = []driver.Value{"schema", "public", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"schema public"}) {
		t.Fatalf("Probe = (%v, %v), want incompatible missing schema public", report, err)
	}
}

func TestProbeAbsentSuppressesTableColumns(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "content_files" {
			rows[i] = []driver.Value{"table", "content_files", false, true, false}
		}
		if row[0] == "column" && strings.HasPrefix(row[1].(string), "content_files.") {
			rows[i] = []driver.Value{"column", row[1], false, false, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictAbsent || !slices.Equal(report.Missing, []string{"table content_files"}) {
		t.Fatalf("Probe = (%v, %v), want absent with only table content_files", report, err)
	}
}

func TestProbeMisShapedViewSuppressesColumns(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "container_image_identity_current_supports" {
			rows[i] = []driver.Value{"table", "container_image_identity_current_supports", true, true, false}
		}
		if row[0] == "column" && strings.HasPrefix(row[1].(string), "container_image_identity_current_supports.") {
			rows[i] = []driver.Value{"column", row[1], true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	want := []string{"table container_image_identity_current_supports"}
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, want) {
		t.Fatalf("Probe = (%v, %v), want incompatible with only %v", report, err, want)
	}
}

func TestProbeFailsOnShortReadOrQueryError(t *testing.T) {
	t.Parallel()
	rows := fullCensusRows()
	if _, err := Probe(context.Background(), probeDB(t, rows[:len(rows)-1], nil)); err == nil {
		t.Fatal("short read must fail")
	}
	boom := errors.New("probe boom")
	if _, err := Probe(context.Background(), probeDB(t, nil, boom)); !errors.Is(err, boom) {
		t.Fatalf("query error = %v, want wrapped boom", err)
	}
}

func TestProbeQueryChecksOIDCatalogViewAndFunctions(t *testing.T) {
	t.Parallel()
	if strings.Contains(probeQuery, "eshu_schema_migrations") {
		t.Fatal("probeQuery must not require eshu_schema_migrations")
	}
	for _, forbidden := range []string{"to_regclass(", "to_regprocedure("} {
		if strings.Contains(probeQuery, forbidden) {
			t.Errorf("probeQuery must resolve OIDs through pg_catalog joins, never %s", forbidden)
		}
	}
	for _, required := range []string{
		"pg_catalog.pg_proc",
		"has_schema_privilege(n.oid, 'USAGE')",
		"has_function_privilege(fn.procid, 'EXECUTE')",
		"has_column_privilege(rel.relid, a.attnum, 'SELECT')",
		"security_invoker=true",
		"container_image_identity_current_supports",
		"eshu_content_substring_indexes_valid",
		"eshu_require_content_substring_indexes_ready",
		"t.typname = 'jsonb' AND tn.nspname = 'pg_catalog'",
	} {
		if !strings.Contains(probeQuery, required) {
			t.Errorf("probeQuery missing %q", required)
		}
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
