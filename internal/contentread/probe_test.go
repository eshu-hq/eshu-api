// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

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
	for _, fn := range censusFunctions() {
		rows = append(rows, []driver.Value{"function", fn, true, true, true})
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
		if row[1] == "content_entities.source_cache" {
			rows[i] = []driver.Value{"column", "content_entities.source_cache", true, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible", report, err)
	}
	if !slices.Equal(report.Missing, []string{"content_entities.source_cache"}) {
		t.Fatalf("Missing = %v, want the one ungranted column", report.Missing)
	}
}

func TestProbeAbsentOnMissingTable(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "content_entities" {
			rows[i] = []driver.Value{"table", "content_entities", false, true, false}
		}
		if row[0] == "column" {
			if name, _ := row[1].(string); strings.HasPrefix(name, "content_entities.") {
				rows[i] = []driver.Value{"column", name, false, false, false}
			}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictAbsent {
		t.Fatalf("Probe = (%v, %v), want absent", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table content_entities"}) {
		t.Fatalf("Missing = %v, want only the absent table (per-column rows suppressed)", report.Missing)
	}
}

func TestProbeIncompatibleOnWrongRelkind(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "content_files" {
			rows[i] = []driver.Value{"table", "content_files", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a same-named view", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table content_files"}) {
		t.Fatalf("Missing = %v, want the mis-shaped table named once", report.Missing)
	}
}

// TestProbeIncompatibleOnPayloadWrongType pins the payload half of the
// pg_catalog.jsonb shape check: the selector read projects
// ingestion_scopes.payload JSON keys, so a non-jsonb payload probes
// incompatible at boot.
func TestProbeIncompatibleOnPayloadWrongType(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[1] == "ingestion_scopes.payload" {
			rows[i] = []driver.Value{"column", "ingestion_scopes.payload", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a non-jsonb payload", report, err)
	}
	if !slices.Equal(report.Missing, []string{"ingestion_scopes.payload"}) {
		t.Fatalf("Missing = %v, want the mis-typed payload column", report.Missing)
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

// TestProbeQueryGuardsAbsentSchema pins the existence guards around
// the privilege functions: on PostgreSQL 18 has_schema_privilege
// raises when the schema does not exist (and has_column_privilege
// when the column does not), which would file a failed probe instead
// of the closed-vocabulary missing rows the Report contract names.
// The fake driver cannot evaluate SQL, so this pins the statement
// text.
func TestProbeQueryGuardsAbsentSchema(t *testing.T) {
	for _, want := range []string{
		"CASE WHEN EXISTS (\n           SELECT 1\n           FROM pg_catalog.pg_namespace AS n\n           WHERE n.nspname = want.schema_name\n       ) THEN has_schema_privilege(want.schema_name, 'USAGE')\n            ELSE FALSE\n       END",
		"WHEN NOT EXISTS (\n           SELECT 1\n           FROM pg_catalog.pg_attribute AS a",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Fatalf("probeQuery lacks the existence guard %q: an absent schema or column must file missing, never raise", want)
		}
	}
}

// TestProbeIncompatibleOnMissingFunctionExecute pins that a role
// whose EXECUTE on a substring-readiness function was revoked (the
// privilege defaults to PUBLIC, so a REVOKE ... FROM PUBLIC is the
// realistic break) probes incompatible at boot instead of failing
// the first unscoped search at request time with the library's 500.
func TestProbeIncompatibleOnMissingFunctionExecute(t *testing.T) {
	for _, fn := range censusFunctions() {
		rows := fullCensusRows()
		for i, row := range rows {
			if row[0] == "function" && row[1] == fn {
				rows[i] = []driver.Value{"function", fn, true, false, true}
			}
		}
		report, err := Probe(context.Background(), probeDB(t, rows, nil))
		if err != nil || report.Verdict != VerdictIncompatible {
			t.Fatalf("%s: Probe = (%v, %v), want incompatible", fn, report, err)
		}
		if !slices.Equal(report.Missing, []string{"function " + fn}) {
			t.Fatalf("%s: Missing = %v, want only the unexecutable function", fn, report.Missing)
		}
	}
}

// TestProbeIncompatibleOnAbsentFunction pins that a database without
// a readiness function (behind migration 057 or 176 in function terms
// even if the state table answers) probes incompatible, never a failed
// probe: has_function_privilege must sit behind an existence guard.
func TestProbeIncompatibleOnAbsentFunction(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "function" {
			rows[i] = []driver.Value{"function", row[1], false, false, true}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for absent functions", report, err)
	}
	var want []string
	for _, fn := range censusFunctions() {
		want = append(want, "function "+fn)
	}
	slices.Sort(want)
	if !slices.Equal(report.Missing, want) {
		t.Fatalf("Missing = %v, want every absent function", report.Missing)
	}
}

// TestProbeQueryChecksFunctionExecute pins the function half of the
// probe statement: every manifest function is judged by
// has_function_privilege EXECUTE behind a to_regprocedure existence
// guard, both over the same $4 signature list, so an absent function
// files a missing row instead of raising. The fake driver cannot
// evaluate SQL, so this pins the statement text.
func TestProbeQueryChecksFunctionExecute(t *testing.T) {
	for _, want := range []string{
		"FROM unnest($4::text[]) AS fn(signature)",
		"to_regprocedure('public.' || fn.signature) IS NOT NULL",
		"CASE WHEN to_regprocedure('public.' || fn.signature) IS NULL THEN FALSE\n            ELSE has_function_privilege('public.' || fn.signature, 'EXECUTE')",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Fatalf("probeQuery lacks %q", want)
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
