// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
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

// censusExcessRowCount is the production excess row count over
// the same buildProbeInputs(Grants()) output Probe sends as query
// parameters.
func censusExcessRowCount() int {
	schemas, tableSchemas, tableNames, _ := buildProbeInputs(Grants())
	return excessRowCount(schemas, tableSchemas, tableNames)
}

// TestExcessRowCountMatchesCensusArithmetic pins today's census
// arithmetic independently of excessRowCount's own derivation: 10
// distinct census tables and 1 distinct census schema give
// 6*10 + 1 + 9 = 70 excess rows.
func TestExcessRowCountMatchesCensusArithmetic(t *testing.T) {
	schemas, tableSchemas, tableNames, _ := buildProbeInputs(Grants())
	distinctTables := map[string]bool{}
	for i := range tableNames {
		distinctTables[tableSchemas[i]+"."+tableNames[i]] = true
	}
	if len(distinctTables) != 10 || len(schemas) != 1 {
		t.Fatalf("census shape changed: %d distinct tables, %d schemas; re-derive the pin", len(distinctTables), len(schemas))
	}
	if got := excessRowCount(schemas, tableSchemas, tableNames); got != 70 {
		t.Fatalf("excessRowCount = %d; want 6*10 + 1 + 9 = 70", got)
	}
	// Duplicate table inputs collapse under distinct counting,
	// mirroring excess_rel's DISTINCT.
	dupSchemas := append(append([]string(nil), tableSchemas...), tableSchemas[0])
	dupTables := append(append([]string(nil), tableNames...), tableNames[0])
	if got := excessRowCount(schemas, dupSchemas, dupTables); got != 70 {
		t.Fatalf("excessRowCount with duplicated table input = %d; want 70", got)
	}
}

func unheldExcessDriverRows(n int) []probeDriverRow {
	rows := make([]probeDriverRow, n)
	for i := range rows {
		rows[i] = probeDriverRow{
			kind:       "excess",
			columnName: fmt.Sprintf("table excess%d INSERT", i),
			existsOK:   true,
			privOK:     true,
			typeOK:     true,
		}
	}
	return rows
}

func fullUnheldExcessDriverRows() []probeDriverRow {
	return unheldExcessDriverRows(censusExcessRowCount())
}

func probeWithRows(t *testing.T, rows []probeDriverRow) (Report, error) {
	t.Helper()
	db := sql.OpenDB(fakeProbeConnector{rows: rows})
	defer func() { _ = db.Close() }()
	return Probe(context.Background(), db)
}

func TestClassifyProbeRowsVerdicts(t *testing.T) {
	allOK := []probeDriverRow{
		{kind: "schema", schemaName: "public", existsOK: true, privOK: true, typeOK: true},
		{kind: "table", schemaName: "public", tableName: "eshu_search_index_terms", existsOK: true, privOK: true, typeOK: true},
		{kind: "column", schemaName: "public", tableName: "eshu_search_index_documents", columnName: "document", existsOK: true, privOK: true, typeOK: true},
	}
	allOK = append(allOK, fullUnheldExcessDriverRows()...)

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
		report, err := classifyProbeRows(rows, 0)
		if err != nil {
			t.Fatalf("classifyProbeRows: %v", err)
		}
		if report.Verdict != VerdictAbsent || report.Missing[0] != "alt.other.col" || report.Missing[1] != "table alt.tbl" {
			t.Fatalf("got %+v", report)
		}
		if _, err := classifyProbeRows(nil, 0); err == nil {
			t.Fatalf("empty rows succeeded; want error")
		}
		if _, err := classifyProbeRows([]probeRow{{kind: "bogus"}}, 0); err == nil {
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
			unheldExcessDriverRows(censusExcessRowCount()-1)...)
		rows = append(rows,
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
			unheldExcessDriverRows(censusExcessRowCount()-1)...)
		rows = append(rows,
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

// TestProbeExcessRowCountGuard pins the excess-subset count: the
// excess branches emit a census-determined number of rows in
// every database state, so a short or over-long excess set is a
// probe error before any verdict, while held excess itself stays
// a verdict and absent tables keep filing absent.
func TestProbeExcessRowCountGuard(t *testing.T) {
	want := censusExcessRowCount()
	base := []probeDriverRow{
		{kind: "schema", schemaName: "public", existsOK: true, privOK: true, typeOK: true},
		{kind: "table", schemaName: "public", tableName: "eshu_search_index_terms", existsOK: true, privOK: true, typeOK: true},
		{kind: "column", schemaName: "public", tableName: "eshu_search_index_documents", columnName: "document", existsOK: true, privOK: true, typeOK: true},
	}
	heldRow := probeDriverRow{kind: "excess", columnName: "table eshu_search_index_terms INSERT", existsOK: true, privOK: false, typeOK: true}

	t.Run("one excess row short errors not compatible", func(t *testing.T) {
		rows := append(append([]probeDriverRow(nil), base...), unheldExcessDriverRows(want-1)...)
		report, err := probeWithRows(t, rows)
		wantErr := fmt.Sprintf("searchread: probe read %d excess rows, want %d", want-1, want)
		if err == nil || err.Error() != wantErr {
			t.Fatalf("got (%+v, %v); want error %q", report, err, wantErr)
		}
		if report.Verdict != "" || len(report.Missing) != 0 {
			t.Fatalf("report = %+v; want zero report on count error", report)
		}
	})

	t.Run("one excess row over errors not compatible", func(t *testing.T) {
		rows := append(append([]probeDriverRow(nil), base...), unheldExcessDriverRows(want+1)...)
		report, err := probeWithRows(t, rows)
		wantErr := fmt.Sprintf("searchread: probe read %d excess rows, want %d", want+1, want)
		if err == nil || err.Error() != wantErr {
			t.Fatalf("got (%+v, %v); want error %q", report, err, wantErr)
		}
		if report.Verdict != "" || len(report.Missing) != 0 {
			t.Fatalf("report = %+v; want zero report on count error", report)
		}
	})

	t.Run("held excess with another excess row missing errors not incompatible", func(t *testing.T) {
		rows := append(append([]probeDriverRow(nil), base...), unheldExcessDriverRows(want-2)...)
		rows = append(rows, heldRow)
		report, err := probeWithRows(t, rows)
		wantErr := fmt.Sprintf("searchread: probe read %d excess rows, want %d", want-1, want)
		if err == nil || err.Error() != wantErr {
			t.Fatalf("got (%+v, %v); want error %q", report, err, wantErr)
		}
		if report.Verdict != "" || len(report.Missing) != 0 {
			t.Fatalf("report = %+v; want zero report on count error", report)
		}
	})

	t.Run("absent table omits column rows with full excess stays absent", func(t *testing.T) {
		rows := []probeDriverRow{
			{kind: "schema", schemaName: "public", existsOK: true, privOK: true, typeOK: true},
			{kind: "table", schemaName: "public", tableName: "eshu_search_index_terms", existsOK: false, privOK: true, typeOK: true},
		}
		rows = append(rows, fullUnheldExcessDriverRows()...)
		report, err := probeWithRows(t, rows)
		if err != nil || report.Verdict != VerdictAbsent {
			t.Fatalf("got (%+v, %v); want absent without error", report, err)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table eshu_search_index_terms" {
			t.Fatalf("Missing = %v; want [table eshu_search_index_terms]", report.Missing)
		}
	})

	t.Run("held excess over absent files absent naming excess", func(t *testing.T) {
		rows := []probeDriverRow{
			{kind: "schema", schemaName: "public", existsOK: true, privOK: true, typeOK: true},
			{kind: "table", schemaName: "public", tableName: "eshu_search_index_terms", existsOK: false, privOK: true, typeOK: true},
		}
		rows = append(rows, unheldExcessDriverRows(want-1)...)
		rows = append(rows, heldRow)
		report, err := probeWithRows(t, rows)
		if err != nil || report.Verdict != VerdictAbsent {
			t.Fatalf("got (%+v, %v); want absent without error", report, err)
		}
		wantMissing := []string{"excess table eshu_search_index_terms INSERT", "table eshu_search_index_terms"}
		if len(report.Missing) != 2 || report.Missing[0] != wantMissing[0] || report.Missing[1] != wantMissing[1] {
			t.Fatalf("Missing = %v; want %v", report.Missing, wantMissing)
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
