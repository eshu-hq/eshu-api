// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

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
		if !seenTable[tables[i]] {
			seenTable[tables[i]] = true
			rows = append(rows, []driver.Value{"table", tables[i], true, true, true})
		}
		rows = append(rows, []driver.Value{"column", tables[i] + "." + columns[i], true, true, true})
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
		if row[1] == "scope_generations.status" {
			rows[i] = []driver.Value{"column", "scope_generations.status", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"scope_generations.status"}) {
		t.Fatalf("Missing = %v, want scope_generations.status", report.Missing)
	}
}

func TestProbeIncompatibleOnMissingSchemaUsage(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "schema" && row[1] == "public" {
			rows[i] = []driver.Value{"schema", "public", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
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
		t.Fatalf("Missing = %v, want only table fact_records", report.Missing)
	}
}

func TestProbeIncompatibleOnWrongRelkindOrUnshapedView(t *testing.T) {
	for _, tbl := range []string{"ingestion_scopes", currentSupportsView} {
		rows := fullCensusRows()
		for i, row := range rows {
			if row[0] == "table" && row[1] == tbl {
				rows[i] = []driver.Value{"table", tbl, true, true, false}
			}
		}
		report, err := Probe(context.Background(), probeDB(t, rows, nil))
		if err != nil || report.Verdict != VerdictIncompatible {
			t.Fatalf("%s: Probe = (%v, %v), want incompatible", tbl, report, err)
		}
		if !slices.Equal(report.Missing, []string{"table " + tbl}) {
			t.Fatalf("%s: Missing = %v, want [table %s]", tbl, report.Missing, tbl)
		}
	}
}

func TestProbeIncompatibleOnPayloadOrMetadataWrongType(t *testing.T) {
	for _, col := range []string{"fact_records.payload", "content_entities.metadata"} {
		rows := fullCensusRows()
		for i, row := range rows {
			if row[1] == col {
				rows[i] = []driver.Value{"column", col, true, true, false}
			}
		}
		report, err := Probe(context.Background(), probeDB(t, rows, nil))
		if err != nil || report.Verdict != VerdictIncompatible {
			t.Fatalf("%s: Probe = (%v, %v), want incompatible", col, report, err)
		}
		if !slices.Equal(report.Missing, []string{col}) {
			t.Fatalf("%s: Missing = %v, want [%s]", col, report.Missing, col)
		}
	}
}

func TestProbeQueryPinsPgCatalogJSONB(t *testing.T) {
	if !strings.Contains(probeQuery, "t.typnamespace = 'pg_catalog'::regnamespace") {
		t.Fatal("probeQuery must qualify jsonb with pg_catalog namespace")
	}
	if !strings.Contains(probeQuery, "want.column_name NOT IN ('payload', 'metadata')") {
		t.Fatal("probeQuery must shape-check both payload and metadata columns")
	}
}

func TestProbeQueryPinsRelkindAndViewSecurityInvoker(t *testing.T) {
	const predicate = "rel.relkind IN ('r', 'p')"
	if got := strings.Count(probeQuery, "rel.relkind IN ("); got != 1 {
		t.Fatalf("probeQuery has %d relkind lists, want 1", got)
	}
	if !strings.Contains(probeQuery, predicate) {
		t.Fatalf("probeQuery lacks %q", predicate)
	}
	start := strings.Index(probeQuery, "rel.relkind IN (")
	end := start + strings.Index(probeQuery[start:], ")")
	list := probeQuery[start : end+1]
	for _, kind := range []string{"'v'", "'m'", "'f'"} {
		if strings.Contains(list, kind) {
			t.Fatalf("relkind list %q admits %s", list, kind)
		}
	}
	viewWant := "rel.table_name = '" + currentSupportsView + "'\n                 THEN rel.relkind = 'v'\n                      AND 'security_invoker=true' = ANY(COALESCE(rel.reloptions, '{}'::text[]))"
	if !strings.Contains(probeQuery, viewWant) {
		t.Fatalf("probeQuery lacks strict security_invoker view check %q", viewWant)
	}
}

// TestProbeQueryResolvesByCatalogOID prevents PG 18.7 permission-denied errors
// when the reader role lacks schema USAGE: to_regclass and text-form
// has_*_privilege raise on PG 18 without schema USAGE.
func TestProbeQueryResolvesByCatalogOID(t *testing.T) {
	for _, banned := range []string{
		"to_regclass(",
		"has_schema_privilege(want.",
		"has_column_privilege(want.",
	} {
		if strings.Contains(probeQuery, banned) {
			t.Fatalf("probeQuery contains %q: resolves via search_path/name lookup instead of OIDs", banned)
		}
	}
	for _, want := range []string{
		"has_schema_privilege(n.oid, 'USAGE')",
		"has_column_privilege(rel.relid, a.attnum, 'SELECT')",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Fatalf("probeQuery lacks OID check %q", want)
		}
	}
}

func TestProbeShortReadFails(t *testing.T) {
	if _, err := Probe(context.Background(), probeDB(t, fullCensusRows()[:3], nil)); err == nil {
		t.Fatal("a short probe read must fail")
	}
}

func TestProbeQueryErrorPropagates(t *testing.T) {
	boom := errors.New("dial failed")
	if _, err := Probe(context.Background(), probeDB(t, nil, boom)); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped query error", err)
	}
}
