// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestProbeRejectsNilDBAndNeverTouchesSchemaMigrations(t *testing.T) {
	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatalf("Probe(nil) succeeded; want error")
	}
	if strings.Contains(probeQuery, "eshu_schema_migrations") {
		t.Fatalf("probeQuery must never query eshu_schema_migrations")
	}
}

type probeDriverRow struct {
	kind       string
	schemaName string
	tableName  string
	columnName string
	existsOK   bool
	privOK     bool
	typeOK     bool
}

type fakeProbeConnector struct {
	rows []probeDriverRow
	err  error
}

func (c fakeProbeConnector) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c fakeProbeConnector) Driver() driver.Driver                        { return nil }
func (c fakeProbeConnector) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("unused") }
func (c fakeProbeConnector) Close() error                                 { return nil }
func (c fakeProbeConnector) Begin() (driver.Tx, error)                    { return nil, errors.New("unused") }
func (c fakeProbeConnector) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.err != nil {
		return nil, c.err
	}
	return &fakeProbeRows{rows: c.rows}, nil
}

type fakeProbeRows struct {
	rows []probeDriverRow
	idx  int
}

func (r *fakeProbeRows) Columns() []string {
	return []string{"kind", "schema_name", "table_name", "column_name", "exists_ok", "priv_ok", "type_ok"}
}

func (r *fakeProbeRows) Close() error { return nil }

func (r *fakeProbeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	row := r.rows[r.idx]
	r.idx++
	dest[0] = row.kind
	dest[1] = row.schemaName
	dest[2] = row.tableName
	dest[3] = row.columnName
	dest[4] = row.existsOK
	dest[5] = row.privOK
	dest[6] = row.typeOK
	return nil
}

func TestClassifyProbeRowsVerdicts(t *testing.T) {
	allOK := []probeDriverRow{
		{kind: "schema", schemaName: "public", existsOK: true, privOK: true, typeOK: true},
		{kind: "table", schemaName: "public", tableName: "eshu_search_index_terms", existsOK: true, privOK: true, typeOK: true},
		{kind: "column", schemaName: "public", tableName: "eshu_search_index_documents", columnName: "document", existsOK: true, privOK: true, typeOK: true},
	}

	t.Run("compatible", func(t *testing.T) {
		db := sql.OpenDB(fakeProbeConnector{rows: allOK})
		defer func() { _ = db.Close() }()
		report, err := Probe(context.Background(), db)
		if err != nil {
			t.Fatalf("Probe: %v", err)
		}
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("got %+v; want compatible with no missing", report)
		}
	})

	t.Run("absent table", func(t *testing.T) {
		rows := append([]probeDriverRow(nil), allOK...)
		rows[1].existsOK = false
		db := sql.OpenDB(fakeProbeConnector{rows: rows})
		defer func() { _ = db.Close() }()
		report, err := Probe(context.Background(), db)
		if err != nil {
			t.Fatalf("Probe: %v", err)
		}
		if report.Verdict != VerdictAbsent {
			t.Fatalf("Verdict = %q; want absent", report.Verdict)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table eshu_search_index_terms" {
			t.Fatalf("Missing = %v; want [table eshu_search_index_terms]", report.Missing)
		}
	})

	t.Run("missing schema usage and non jsonb document", func(t *testing.T) {
		rows := append([]probeDriverRow(nil), allOK...)
		rows[0].privOK = false
		rows[2].typeOK = false
		db := sql.OpenDB(fakeProbeConnector{rows: rows})
		defer func() { _ = db.Close() }()
		report, err := Probe(context.Background(), db)
		if err != nil {
			t.Fatalf("Probe: %v", err)
		}
		if report.Verdict != VerdictIncompatible {
			t.Fatalf("Verdict = %q; want incompatible", report.Verdict)
		}
		want := []string{"eshu_search_index_documents.document", "schema public"}
		if len(report.Missing) != 2 || report.Missing[0] != want[0] || report.Missing[1] != want[1] {
			t.Fatalf("Missing = %v; want %v", report.Missing, want)
		}
	})

	t.Run("non public qualification and error propagation", func(t *testing.T) {
		rows := []probeRow{
			{kind: "table", schemaName: "alt", tableName: "tbl", existsOK: false},
			{kind: "column", schemaName: "alt", tableName: "other", columnName: "col", existsOK: true, privOK: false, typeOK: true},
		}
		report, err := classifyProbeRows(rows)
		if err != nil {
			t.Fatalf("classifyProbeRows: %v", err)
		}
		if report.Verdict != VerdictAbsent || report.Missing[0] != "alt.other.col" || report.Missing[1] != "table alt.tbl" {
			t.Fatalf("got %+v", report)
		}
		if _, err := classifyProbeRows(nil); err == nil {
			t.Fatalf("empty rows succeeded; want error")
		}
		if _, err := classifyProbeRows([]probeRow{{kind: "bogus"}}); err == nil {
			t.Fatalf("unknown row kind succeeded; want error")
		}
		wantErr := errors.New("driver failure")
		errDB := sql.OpenDB(fakeProbeConnector{err: wantErr})
		defer func() { _ = errDB.Close() }()
		if _, err := Probe(context.Background(), errDB); !errors.Is(err, wantErr) {
			t.Fatalf("Probe err = %v; want wrapped %v", err, wantErr)
		}
	})
}

func TestClassifyProbeRowsExcess(t *testing.T) {
	base := []probeDriverRow{
		{kind: "schema", schemaName: "public", existsOK: true, privOK: true, typeOK: true},
		{kind: "table", schemaName: "public", tableName: "eshu_search_index_terms", existsOK: true, privOK: true, typeOK: true},
		{kind: "column", schemaName: "public", tableName: "eshu_search_index_documents", columnName: "document", existsOK: true, privOK: true, typeOK: true},
	}

	t.Run("unheld excess stays compatible", func(t *testing.T) {
		rows := append(append([]probeDriverRow(nil), base...),
			probeDriverRow{kind: "excess", columnName: "table eshu_search_index_terms INSERT", existsOK: true, privOK: true, typeOK: true})
		db := sql.OpenDB(fakeProbeConnector{rows: rows})
		defer func() { _ = db.Close() }()
		report, err := Probe(context.Background(), db)
		if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("got (%+v, %v); want compatible", report, err)
		}
	})

	t.Run("held excess files incompatible naming it", func(t *testing.T) {
		rows := append(append([]probeDriverRow(nil), base...),
			probeDriverRow{kind: "excess", columnName: "table eshu_search_index_terms INSERT", existsOK: true, privOK: false, typeOK: true})
		db := sql.OpenDB(fakeProbeConnector{rows: rows})
		defer func() { _ = db.Close() }()
		report, err := Probe(context.Background(), db)
		if err != nil || report.Verdict != VerdictIncompatible {
			t.Fatalf("got (%+v, %v); want incompatible", report, err)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "excess table eshu_search_index_terms INSERT" {
			t.Fatalf("Missing = %v; want only the held excess", report.Missing)
		}
	})
}

// TestProbeQueryChecksExcessPrivilege pins the #709 excess half of
// the statement in this lane's 7-column shape: 'excess' rows carry
// priv_ok = NOT excess, judged per privilege over catalog OIDs.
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
}
