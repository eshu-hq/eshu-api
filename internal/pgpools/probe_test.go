// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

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

// probeDriver serves one scripted result set of
// (kind, name, present, granted, shaped) rows. err fails the query;
// errAfter fails mid-iteration; scanBad returns a string where a bool
// belongs so Scan refuses.
type probeScript struct {
	rows     [][]driver.Value
	err      error
	errAfter error
	scanBad  bool
}

func (d probeScript) Open(string) (driver.Conn, error) { return probeConn{d: d}, nil }

type probeConnector struct{ d probeScript }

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
	return &probeRows{rows: c.d.rows, errAfter: c.d.errAfter, scanBad: c.d.scanBad}, nil
}

type probeRows struct {
	rows     [][]driver.Value
	next     int
	errAfter error
	scanBad  bool
}

func (probeRows) Columns() []string { return []string{"kind", "name", "present", "granted", "shaped"} }
func (probeRows) Close() error      { return nil }

func (r *probeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		if r.errAfter != nil {
			err := r.errAfter
			r.errAfter = nil
			return err
		}
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	if r.scanBad && r.next == 0 {
		dest[2] = "not-a-bool"
	}
	r.next++
	return nil
}

func probeDB(t *testing.T, script probeScript) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeConnector{d: script})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// specFor returns the probe spec of role exactly as its probe builds it.
func specFor(role Role, includeAudit bool) probeSpec {
	switch role {
	case Read:
		return buildProbeSpec(ReadGrants(), nil, nil)
	case AuthWrite:
		return buildProbeSpec(AuthWriteGrants(includeAudit), forbiddenAny(authForbiddenCoreTables), nil)
	case AdminWrite:
		// Written out independently of adminForbiddenChecks so a
		// dropped forbidden row in the probe shifts the row count.
		forbidden := forbiddenWrites(adminForbiddenAuthTables)
		if !includeAudit {
			forbidden = append(forbidden, forbiddenAny([]string{"governance_audit_events"})...)
		}
		return buildProbeSpec(AdminWriteGrants(includeAudit), forbidden, arbiterTables)
	default:
		return buildProbeSpec(AuditWriteGrants(), forbiddenAny(auditForbiddenTables), nil)
	}
}

// fullRows is the all-present, all-granted answer probeQuery would
// return over spec, with display names mirroring probe_sql.go.
func fullRows(spec probeSpec) [][]driver.Value {
	var rows [][]driver.Value
	seenSchema := map[string]bool{}
	seenTable := map[string]bool{}
	display := func(schema, table string) string {
		if schema == "public" {
			return table
		}
		return schema + "." + table
	}
	addSchema := func(s string) {
		if !seenSchema[s] {
			seenSchema[s] = true
			rows = append(rows, []driver.Value{"schema", s, true, true, true})
		}
	}
	for i := range spec.columns {
		addSchema(spec.schemas[i])
		name := display(spec.schemas[i], spec.tables[i])
		if !seenTable[name] {
			seenTable[name] = true
			rows = append(rows, []driver.Value{"table", name, true, true, true})
		}
		col := name
		if spec.columns[i] != "" {
			col += "." + spec.columns[i]
		}
		rows = append(rows, []driver.Value{"column", col + " " + spec.privileges[i], true, true, true})
	}
	for i := range spec.funcNames {
		addSchema(spec.funcSchemas[i])
		rows = append(rows, []driver.Value{"function", spec.funcNames[i], true, true, true})
	}
	for i := range spec.seqNames {
		addSchema(spec.seqSchemas[i])
		rows = append(rows, []driver.Value{"sequence", spec.seqNames[i], true, true, true})
	}
	for range spec.wantRows() - len(rows) {
		rows = append(rows, []driver.Value{"excess", "role pg_read_all_data", true, false, true})
	}
	return rows
}

func mutateRow(rows [][]driver.Value, kind, name string, present, granted, shaped bool) [][]driver.Value {
	for i, r := range rows {
		if r[0] == kind && r[1] == name {
			rows[i] = []driver.Value{kind, name, present, granted, shaped}
			return rows
		}
	}
	panic("row not found: " + kind + " " + name)
}

func TestProbeCompatibleAllRoles(t *testing.T) {
	t.Parallel()
	for _, role := range AllRoles() {
		for _, includeAudit := range []bool{false, true} {
			spec := specFor(role, includeAudit)
			script := probeScript{rows: fullRows(spec)}
			var report Report
			var err error
			switch role {
			case Read:
				report, err = ProbeRead(context.Background(), probeDB(t, script))
			case AuthWrite:
				report, err = ProbeAuthWrite(context.Background(), probeDB(t, script), includeAudit)
			case AdminWrite:
				report, err = ProbeAdminWrite(context.Background(), probeDB(t, script), includeAudit)
			case AuditWrite:
				report, err = ProbeAuditWrite(context.Background(), probeDB(t, script))
			}
			if err != nil || !report.Compatible() || len(report.Missing) != 0 {
				t.Errorf("%s audit=%v: (%v, %v), want compatible", role, includeAudit, report, err)
			}
			// ProbeRole must agree with the role-specific probe.
			viaRole, err := ProbeRole(context.Background(), probeDB(t, probeScript{rows: fullRows(spec)}), role, includeAudit)
			if err != nil || viaRole.Verdict != VerdictCompatible {
				t.Errorf("%s via ProbeRole: (%v, %v)", role, viaRole, err)
			}
		}
	}
}

// TestProbeAdminWriteAuditIsolatedForbidden pins the 4-role mode:
// with a separate audit pool (includeAudit=false) the admin writer
// must hold zero privileges on governance_audit_events, so any
// excess privilege there files VerdictIncompatible. With
// includeAudit=true the audit INSERT is censused instead and no
// forbidden-any row rides the spec.
func TestProbeAdminWriteAuditIsolatedForbidden(t *testing.T) {
	t.Parallel()
	spec := specFor(AdminWrite, false)
	found := false
	for i, table := range spec.forbTables {
		if table == "governance_audit_events" && spec.forbSchemas[i] == "public" {
			found = true
		}
	}
	if !found {
		t.Fatal("admin spec without audit must forbid governance_audit_events")
	}
	for _, tc := range []struct{ privilege string }{{"INSERT"}, {"UPDATE"}, {"DELETE"}, {"SELECT"}} {
		rows := fullRows(spec)
		rows[len(rows)-1] = []driver.Value{"excess", "forbidden table governance_audit_events " + tc.privilege, true, true, true}
		report, err := ProbeAdminWrite(context.Background(), probeDB(t, probeScript{rows: rows}), false)
		want := "excess forbidden table governance_audit_events " + tc.privilege
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Contains(report.Missing, want) {
			t.Errorf("%s excess = (%v, %v), want incompatible naming %q", tc.privilege, report, err, want)
		}
	}
	// includeAudit=true carries no governance_audit_events forbidden row.
	for _, table := range specFor(AdminWrite, true).forbTables {
		if table == "governance_audit_events" {
			t.Error("admin spec with audit must not forbid governance_audit_events")
		}
	}
}

func TestProbeVerdicts(t *testing.T) {
	t.Parallel()
	spec := specFor(Read, false)
	cases := []struct {
		name    string
		mutate  func([][]driver.Value) [][]driver.Value
		verdict Verdict
		missing []string
	}{
		{"missing privilege", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "column", "fact_records.payload SELECT", true, false, true)
		}, VerdictIncompatible, []string{"fact_records.payload SELECT"}},
		{"absent column", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "column", "fact_records.payload SELECT", false, false, true)
		}, VerdictIncompatible, []string{"fact_records.payload SELECT"}},
		{"payload wrong type", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "column", "fact_records.payload SELECT", true, true, false)
		}, VerdictIncompatible, []string{"fact_records.payload SELECT"}},
		{"schema usage missing", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "schema", "eshu_security", true, false, true)
		}, VerdictIncompatible, []string{"schema eshu_security"}},
		{"qualified column missing", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "column", "eshu_security.role_policy_state.active SELECT", true, false, true)
		}, VerdictIncompatible, []string{"eshu_security.role_policy_state.active SELECT"}},
		{"absent table suppresses columns", func(r [][]driver.Value) [][]driver.Value {
			r = mutateRow(r, "table", "fact_records", false, true, false)
			return mutateRow(r, "column", "fact_records.payload SELECT", false, false, false)
		}, VerdictAbsent, []string{"table fact_records"}},
		{"mis-shaped table suppresses columns", func(r [][]driver.Value) [][]driver.Value {
			r = mutateRow(r, "table", "fact_records", true, true, false)
			return mutateRow(r, "column", "fact_records.payload SELECT", true, false, true)
		}, VerdictIncompatible, []string{"table fact_records"}},
		{"excess write privilege", func(r [][]driver.Value) [][]driver.Value {
			r[len(r)-1] = []driver.Value{"excess", "table fact_records INSERT", true, true, true}
			return r
		}, VerdictIncompatible, []string{"excess table fact_records INSERT"}},
		{"absent function", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "function", "eshu_content_substring_indexes_valid", false, false, true)
		}, VerdictAbsent, []string{"function eshu_content_substring_indexes_valid"}},
		{"function not executable", func(r [][]driver.Value) [][]driver.Value {
			return mutateRow(r, "function", "eshu_content_substring_indexes_valid", true, false, true)
		}, VerdictIncompatible, []string{"function eshu_content_substring_indexes_valid"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			report, err := ProbeRead(context.Background(), probeDB(t, probeScript{rows: tc.mutate(fullRows(spec))}))
			if err != nil || report.Verdict != tc.verdict || !slices.Equal(report.Missing, tc.missing) {
				t.Fatalf("ProbeRead = (%v, %v), want %s %v", report, err, tc.verdict, tc.missing)
			}
		})
	}
	// Sequence legs ride the admin census.
	adminSpec := specFor(AdminWrite, false)
	rows := mutateRow(fullRows(adminSpec), "sequence", "container_image_identity_activation_epoch_seq", false, false, false)
	report, err := ProbeAdminWrite(context.Background(), probeDB(t, probeScript{rows: rows}), false)
	if err != nil || report.Verdict != VerdictAbsent || !slices.Equal(report.Missing, []string{"sequence container_image_identity_activation_epoch_seq"}) {
		t.Fatalf("absent sequence = (%v, %v)", report, err)
	}
	rows = mutateRow(fullRows(adminSpec), "sequence", "container_image_identity_activation_epoch_seq", true, false, true)
	report, err = ProbeAdminWrite(context.Background(), probeDB(t, probeScript{rows: rows}), false)
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("unusable sequence = (%v, %v)", report, err)
	}
	// A table-level DELETE column row names only the table.
	rows = mutateRow(fullRows(adminSpec), "column", "fact_work_items DELETE", true, false, true)
	report, err = ProbeAdminWrite(context.Background(), probeDB(t, probeScript{rows: rows}), false)
	if err != nil || !slices.Equal(report.Missing, []string{"fact_work_items DELETE"}) {
		t.Fatalf("table-level row = (%v, %v)", report, err)
	}
}

func TestProbeRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := ProbeRead(ctx, nil); err == nil {
		t.Fatal("nil db must refuse")
	}
	if _, err := ProbeAuthWrite(ctx, nil, false); err == nil {
		t.Fatal("nil db must refuse")
	}
	if _, err := ProbeAdminWrite(ctx, nil, true); err == nil {
		t.Fatal("nil db must refuse")
	}
	if _, err := ProbeAuditWrite(ctx, nil); err == nil {
		t.Fatal("nil db must refuse")
	}
	if _, err := ProbeRole(ctx, nil, Role("nope"), false); err == nil {
		t.Fatal("invalid role must refuse before SQL")
	}
	spec := specFor(Read, false)
	if _, err := ProbeRead(ctx, probeDB(t, probeScript{err: errors.New("boom")})); err == nil || !strings.Contains(err.Error(), "probe query") {
		t.Fatalf("query error = %v", err)
	}
	if _, err := ProbeRead(ctx, probeDB(t, probeScript{rows: fullRows(spec), errAfter: errors.New("mid")})); err == nil || !strings.Contains(err.Error(), "probe rows") {
		t.Fatalf("rows error = %v", err)
	}
	if _, err := ProbeRead(ctx, probeDB(t, probeScript{rows: fullRows(spec), scanBad: true})); err == nil || !strings.Contains(err.Error(), "probe scan") {
		t.Fatalf("scan error = %v", err)
	}
	short := fullRows(spec)[:3]
	if _, err := ProbeRead(ctx, probeDB(t, probeScript{rows: short})); err == nil || !strings.Contains(err.Error(), "want") {
		t.Fatalf("short read = %v", err)
	}
}

func TestProbeHelpers(t *testing.T) {
	t.Parallel()
	if got := textArray(nil); got != "{}" {
		t.Errorf("textArray(nil) = %q", got)
	}
	if got := textArray([]string{"a", "b"}); got != "{a,b}" {
		t.Errorf("textArray = %q", got)
	}
	if got := textArray([]string{""}); got != `{""}` {
		t.Errorf("textArray single empty = %q, want one quoted empty element", got)
	}
	if got := textArray([]string{"a,b", `c"d`, `e\f`, "g h"}); got != `{"a,b","c\"d","e\\f","g h"}` {
		t.Errorf("textArray quoting = %q", got)
	}
	if got := tableLevelName("fact_records.payload SELECT"); got != "fact_records.payload" {
		t.Errorf("tableLevelName = %q", got)
	}
	if got := tableLevelName("nospaces"); got != "nospaces" {
		t.Errorf("tableLevelName bare = %q", got)
	}
	if got := columnTable("eshu_security.role_policy_state.active SELECT"); got != "eshu_security.role_policy_state" {
		t.Errorf("columnTable qualified = %q", got)
	}
	if got := columnTable("fact_records DELETE"); got != "fact_records" {
		t.Errorf("columnTable table-level = %q", got)
	}
	if (Report{Verdict: VerdictCompatible}).Compatible() != true || (Report{Verdict: VerdictAbsent}).Compatible() {
		t.Error("Compatible must match the compatible verdict only")
	}
	if VerdictCompatible != "compatible" || VerdictIncompatible != "incompatible" || VerdictAbsent != "absent" {
		t.Error("verdict literals drifted")
	}
	// The arbiter census is exactly the suppression four.
	if !slices.Equal(arbiterTables, []string{"fact_records", "fact_work_items", "ingestion_scopes", "projector_scope_claim_fences"}) {
		t.Errorf("arbiterTables = %v", arbiterTables)
	}
	// Forbidden builders fan out per privilege.
	if got := forbiddenAny([]string{"t"}); len(got) != 4 {
		t.Errorf("forbiddenAny = %v", got)
	}
	if got := forbiddenWrites([]string{"t"}); len(got) != 3 {
		t.Errorf("forbiddenWrites = %v", got)
	}
	// foldProbeRows sorts and deduplicates.
	report := foldProbeRows([]probeRow{
		{kind: "excess", name: "role rolsuper", present: true, granted: true, shaped: true},
		{kind: "excess", name: "role rolsuper", present: true, granted: true, shaped: true},
	})
	if report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"excess role rolsuper"}) {
		t.Errorf("fold duplicate excess = %v", report)
	}
}

// TestProbeSQLPins pins the statement text the fake driver cannot
// evaluate: the named view exception, the arbiter indexes, the
// pg_catalog.jsonb namespace check, NOINHERIT membership, and the
// role escalation rows. The live proof in Phase 3 judge semantics
// against a real catalog.
func TestProbeSQLPins(t *testing.T) {
	t.Parallel()
	for _, want := range []string{
		"rel.table_name = 'container_image_identity_current_supports'",
		"rel.relkind = 'v'",
		"'security_invoker=true' = ANY(COALESCE(rel.reloptions, '{}'::text[]))",
		"rel.relkind IN ('r', 'p')",
		"t.typnamespace = 'pg_catalog'::regnamespace",
		"'payload', 'winning_row', 'labels'",
		"want.table_name <> 'kubernetes_live_objects_current'",
		"i.indnkeyatts = 2",
		"i.indnkeyatts = 1",
		"a.attname = 'domain_family'",
		"WHEN 'fact_work_items' THEN 'work_item_id'",
		"has_sequence_privilege(c.oid, 'USAGE')",
		"has_function_privilege(p.oid, 'EXECUTE')",
		"pg_get_function_identity_arguments(p.oid) = f.func_args",
		"pg_has_role(mr.oid,'MEMBER')",
		"pg_has_role(rel.relowner, 'MEMBER')",
		"role pg_write_all_data",
		"role pg_execute_server_program",
		"role rolsuper",
		"role rolbypassrls",
		"forbidden table ",
		"$13::text[]",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Errorf("probeQuery lacks %q", want)
		}
	}
}
