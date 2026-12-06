// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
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
	for _, fn := range censusFunctions() {
		rows = append(rows, []driver.Value{"function", fn, true, true, true})
	}
	return rows
}

func TestProbeVerdictCases(t *testing.T) {
	t.Parallel()
	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatal("Probe(nil) succeeded, want error")
	}

	dbErr := sql.OpenDB(probeConnector{d: probeRowsDriver{err: errors.New("boom")}})
	t.Cleanup(func() { _ = dbErr.Close() })
	if _, err := Probe(context.Background(), dbErr); err == nil {
		t.Fatal("Probe(query error) succeeded, want error")
	}

	dbScanErr := sql.OpenDB(probeConnector{d: probeRowsDriver{rows: [][]driver.Value{{"schema", nil, true, true, true}}}})
	t.Cleanup(func() { _ = dbScanErr.Close() })
	if _, err := Probe(context.Background(), dbScanErr); err == nil {
		t.Fatal("Probe(scan error) succeeded, want error")
	}

	dbRowsErr := sql.OpenDB(probeConnector{d: probeRowsDriver{rows: fullCensusRows(), nextErr: errors.New("stream")}})
	t.Cleanup(func() { _ = dbRowsErr.Close() })
	if _, err := Probe(context.Background(), dbRowsErr); err == nil {
		t.Fatal("Probe(rows error) succeeded, want error")
	}

	dbShort := sql.OpenDB(probeConnector{d: probeRowsDriver{rows: fullCensusRows()[:3]}})
	t.Cleanup(func() { _ = dbShort.Close() })
	if _, err := Probe(context.Background(), dbShort); err == nil {
		t.Fatal("Probe(short read) succeeded, want error")
	}

	cases := []struct {
		name        string
		mutate      func([][]driver.Value)
		wantVerdict Verdict
		wantMissing []string
	}{
		{
			name:        "compatible",
			mutate:      func([][]driver.Value) {},
			wantVerdict: VerdictCompatible,
		},
		{
			name: "missing schema usage",
			mutate: func(rows [][]driver.Value) {
				for _, r := range rows {
					if r[0] == "schema" {
						r[3] = false
					}
				}
			},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"schema public"},
		},
		{
			name: "ungranted function",
			mutate: func(rows [][]driver.Value) {
				for _, r := range rows {
					if r[0] == "function" && r[1] == "eshu_require_content_substring_indexes_ready()" {
						r[3] = false
					}
				}
			},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"function eshu_require_content_substring_indexes_ready()"},
		},
		{
			name: "missing column and non-jsonb payload",
			mutate: func(rows [][]driver.Value) {
				for _, r := range rows {
					if r[0] == "column" && r[1] == "content_entities.entity_name" {
						r[2] = false
					}
					if r[0] == "column" && r[1] == "ingestion_scopes.payload" {
						r[4] = false
					}
				}
			},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"content_entities.entity_name", "ingestion_scopes.payload"},
		},
		{
			name: "absent table suppresses its columns",
			mutate: func(rows [][]driver.Value) {
				for _, r := range rows {
					if r[0] == "table" && r[1] == "content_files" {
						r[2] = false
					}
					if r[0] == "column" && (r[1] == "content_files.repo_id" || r[1] == "content_files.relative_path") {
						r[2] = false
					}
				}
			},
			wantVerdict: VerdictAbsent,
			wantMissing: []string{"table content_files"},
		},
		{
			name: "misshaped table suppresses its columns",
			mutate: func(rows [][]driver.Value) {
				for _, r := range rows {
					if r[0] == "table" && r[1] == "ingestion_scopes" {
						r[4] = false
					}
					if r[0] == "column" && r[1] == "ingestion_scopes.payload" {
						r[4] = false
					}
				}
			},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"table ingestion_scopes"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rows := fullCensusRows()
			tc.mutate(rows)
			db := sql.OpenDB(probeConnector{d: probeRowsDriver{rows: rows}})
			defer func() { _ = db.Close() }()
			rep, err := Probe(context.Background(), db)
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if rep.Verdict != tc.wantVerdict || !slices.Equal(rep.Missing, tc.wantMissing) {
				t.Fatalf("got (%s, %v), want (%s, %v)", rep.Verdict, rep.Missing, tc.wantVerdict, tc.wantMissing)
			}
		})
	}
}
