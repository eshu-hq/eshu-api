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
	excess      map[string]bool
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
			"",
			false,
		})
	}
	// Trailing excess rows mirror buildProbeSQL (#709): per distinct
	// census table five write privileges plus owner, per distinct
	// schema CREATE, and the nine role rows, held per spec.excess.
	seenSchemas := map[string]bool{}
	seenTables := map[string]string{}
	var schemaOrder, tableOrder []string
	for i := 0; i+3 < len(args); i += 4 {
		schema, _ := args[i].Value.(string)
		table, _ := args[i+1].Value.(string)
		if !seenSchemas[schema] {
			seenSchemas[schema] = true
			schemaOrder = append(schemaOrder, schema)
		}
		if table != "" {
			key := schema + "." + table
			if _, ok := seenTables[key]; !ok {
				seenTables[key] = schema
				tableOrder = append(tableOrder, key)
			}
		}
	}
	excessRow := func(schema, label string) []driver.Value {
		return []driver.Value{schema, "", "", false, true, true, true, true, false, label, c.spec.excess[label]}
	}
	for _, key := range tableOrder {
		schema := seenTables[key]
		table := strings.TrimPrefix(key, schema+".")
		disp := qualifyTable(schema, table)
		for _, priv := range []string{"INSERT", "UPDATE", "DELETE", "TRUNCATE", "MAINTAIN"} {
			out = append(out, excessRow(schema, "table "+disp+" "+priv))
		}
		out = append(out, excessRow(schema, "owner table "+disp))
	}
	for _, schema := range schemaOrder {
		out = append(out, excessRow(schema, "schema "+schema+" CREATE"))
	}
	for _, role := range []string{"rolsuper", "rolcreaterole", "rolcreatedb", "rolreplication", "rolbypassrls", "pg_write_all_data", "pg_read_all_data", "pg_write_server_files", "pg_execute_server_program"} {
		out = append(out, excessRow("", "role "+role))
	}
	return &stubProbeRows{rows: out}, nil
}

type stubProbeRows struct {
	rows [][]driver.Value
	idx  int
}

func (*stubProbeRows) Columns() []string {
	return []string{"schema_name", "table_name", "column_name", "expect_jsonb", "has_schema_usage", "rel_exists", "table_ok", "col_ok", "is_jsonb", "excess_name", "excess_held"}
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
			name:        "held excess privilege",
			spec:        stubProbeSpec{schemaUsage: true, excess: map[string]bool{"table fact_records INSERT": true}},
			wantVerdict: VerdictIncompatible,
			wantMissing: []string{"excess table fact_records INSERT"},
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

func TestEvaluateProbeRows_ExcessPrivilege(t *testing.T) {
	t.Parallel()

	rep := evaluateProbeRows([]probeRow{
		{schemaName: "public", hasSchemaUsage: true},
		{schemaName: "public", tableName: "fact_records", relExists: true, tableOK: true},
		{excessName: "table fact_records INSERT", excessHeld: true},
		{excessName: "role pg_write_all_data", excessHeld: false},
	})
	if rep.Verdict != VerdictIncompatible {
		t.Fatalf("Verdict = %q, want %q", rep.Verdict, VerdictIncompatible)
	}
	if !slices.Equal(rep.Missing, []string{"excess table fact_records INSERT"}) {
		t.Fatalf("Missing = %v, want only the held excess", rep.Missing)
	}
}

// TestBuildProbeSQLChecksExcessPrivilege pins the #709 excess half of
// the built statement: trailing excess rows judged per privilege
// over catalog OIDs in the same statement as the census rows.
func TestBuildProbeSQLChecksExcessPrivilege(t *testing.T) {
	t.Parallel()

	query, _ := buildProbeSQL(censusSpecsFromManifest())
	for _, want := range []string{
		"has_table_privilege(rel.rel_oid, 'INSERT')",
		"has_table_privilege(rel.rel_oid, 'UPDATE')",
		"has_table_privilege(rel.rel_oid, 'DELETE')",
		"has_table_privilege(rel.rel_oid, 'TRUNCATE')",
		"has_table_privilege(rel.rel_oid, 'MAINTAIN')",
		"has_column_privilege(rel.rel_oid, ea.attnum, 'INSERT')",
		"has_column_privilege(rel.rel_oid, ea.attnum, 'UPDATE')",
		"pg_has_role(rel.relowner, 'MEMBER')",
		"has_schema_privilege(rel.schema_oid, 'CREATE')",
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
		"excess_name",
		"excess_held",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("built probe SQL lacks excess check %q", want)
		}
	}
}
