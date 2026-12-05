// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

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

type stubProbeSpec struct {
	schemaUsage bool
	relExists   map[string]bool
	badRelkind  map[string]bool
	colMissing  map[string]bool
	nonJSONB    map[string]bool
	queryText   *string
}

type stubProbeConnector struct{ spec stubProbeSpec }

func (s stubProbeConnector) Connect(context.Context) (driver.Conn, error) {
	return stubProbeConn(s), nil
}
func (s stubProbeConnector) Driver() driver.Driver { return scriptedDriver{} }

type stubProbeConn struct{ spec stubProbeSpec }

func (stubProbeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (stubProbeConn) Close() error                        { return nil }
func (stubProbeConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (stubProbeConn) CheckNamedValue(*driver.NamedValue) error {
	return nil
}

func (c stubProbeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.spec.queryText != nil {
		*c.spec.queryText = query
	}
	var out [][]driver.Value
	for i := 0; i+3 < len(args); i += 4 {
		schema, _ := args[i].Value.(string)
		table, _ := args[i+1].Value.(string)
		col, _ := args[i+2].Value.(string)
		expectJSONB, _ := args[i+3].Value.(bool)

		relExists := table != "" && !c.spec.relExists[table]
		tableOK := relExists && !c.spec.badRelkind[table]
		colKey := table + "." + col
		colOK := tableOK && col != "" && !c.spec.colMissing[colKey]
		isJSONB := expectJSONB && colOK && !c.spec.nonJSONB[colKey]
		out = append(out, []driver.Value{
			schema,
			table,
			col,
			expectJSONB,
			c.spec.schemaUsage,
			relExists,
			tableOK,
			colOK,
			isJSONB,
		})
	}
	return &stubProbeRows{rows: out}, nil
}

type stubProbeRows struct {
	rows [][]driver.Value
	idx  int
}

func (*stubProbeRows) Columns() []string {
	return []string{"schema_name", "table_name", "column_name", "expect_jsonb", "has_schema_usage", "rel_exists", "table_ok", "col_ok", "is_jsonb"}
}
func (*stubProbeRows) Close() error { return nil }
func (r *stubProbeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func TestProbe_VerdictsAndNoMigrationsTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		spec        stubProbeSpec
		wantVerdict Verdict
		wantMissing []string
	}{
		{
			name:        "compatible",
			spec:        stubProbeSpec{schemaUsage: true},
			wantVerdict: VerdictCompatible,
		},
		{
			name:        "missing schema usage",
			spec:        stubProbeSpec{schemaUsage: false},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"schema public"},
		},
		{
			name:        "absent table suppresses column missing entries",
			spec:        stubProbeSpec{schemaUsage: true, relExists: map[string]bool{"ingestion_scopes": true}},
			wantVerdict: VerdictAbsent,
			wantMissing: []string{"table ingestion_scopes"},
		},
		{
			name:        "wrong relkind yields incompatible without per-column noise",
			spec:        stubProbeSpec{schemaUsage: true, badRelkind: map[string]bool{"scope_generations": true}},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"table scope_generations"},
		},
		{
			name:        "missing fact_records.source_uri rejected explicitly",
			spec:        stubProbeSpec{schemaUsage: true, colMissing: map[string]bool{"fact_records.source_uri": true}},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"fact_records.source_uri"},
		},
		{
			name:        "missing ingestion_scopes.scope_kind rejected explicitly",
			spec:        stubProbeSpec{schemaUsage: true, colMissing: map[string]bool{"ingestion_scopes.scope_kind": true}},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"ingestion_scopes.scope_kind"},
		},
		{
			name:        "non-jsonb fact_records.payload rejected",
			spec:        stubProbeSpec{schemaUsage: true, nonJSONB: map[string]bool{"fact_records.payload": true}},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"fact_records.payload"},
		},
		{
			name:        "non-jsonb ingestion_scopes.payload rejected",
			spec:        stubProbeSpec{schemaUsage: true, nonJSONB: map[string]bool{"ingestion_scopes.payload": true}},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"ingestion_scopes.payload"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var query string
			spec := tc.spec
			spec.queryText = &query
			db := sql.OpenDB(stubProbeConnector{spec: spec})
			defer func() { _ = db.Close() }()

			rep, err := Probe(context.Background(), db)
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if rep.Verdict != tc.wantVerdict {
				t.Fatalf("Verdict = %q, want %q (missing=%v)", rep.Verdict, tc.wantVerdict, rep.Missing)
			}
			if !slices.Equal(rep.Missing, tc.wantMissing) {
				t.Fatalf("Missing = %v, want %v", rep.Missing, tc.wantMissing)
			}
			if strings.Contains(strings.ToLower(query), "eshu_schema_migrations") {
				t.Fatal("probe SQL unexpectedly queries eshu_schema_migrations")
			}
		})
	}
}

func TestEvaluateProbeRows_NonPublicSchemaQualifiesNames(t *testing.T) {
	t.Parallel()

	rep := evaluateProbeRows([]probeRow{
		{schemaName: "custom", hasSchemaUsage: true},
		{schemaName: "custom", tableName: "fact_records", relExists: false, tableOK: false},
		{schemaName: "custom", tableName: "ingestion_scopes", relExists: true, tableOK: true},
		{schemaName: "custom", tableName: "ingestion_scopes", columnName: "scope_kind", colOK: false},
		{schemaName: "public", tableName: "scope_generations", relExists: true, tableOK: true},
		{schemaName: "public", tableName: "scope_generations", columnName: "scope_id", colOK: false},
	})
	if rep.Verdict != VerdictAbsent {
		t.Fatalf("Verdict = %q, want %q", rep.Verdict, VerdictAbsent)
	}
	want := []string{
		"custom.ingestion_scopes.scope_kind",
		"scope_generations.scope_id",
		"table custom.fact_records",
	}
	if !slices.Equal(rep.Missing, want) {
		t.Fatalf("Missing = %v, want %v", rep.Missing, want)
	}
}
