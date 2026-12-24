// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Verdict is the closed boot-probe outcome vocabulary.
type Verdict string

const (
	// VerdictCompatible means every census object exists and the
	// session role holds exactly the census privileges.
	VerdictCompatible Verdict = "compatible"
	// VerdictIncompatible means the census objects exist but a
	// privilege is missing or held in excess.
	VerdictIncompatible Verdict = "incompatible"
	// VerdictAbsent means a census object does not exist: the schema
	// is not present (behind the pinned migrations or the wrong
	// database).
	VerdictAbsent Verdict = "absent"
)

// Report is one probe outcome. Missing names only census objects,
// forbidden sentinels, and excess privileges, never driver text, a
// role name, or DSN text, so the boot may log and surface it.
type Report struct {
	// Verdict is the closed outcome.
	Verdict Verdict
	// Missing lists, sorted and deduplicated: "schema <name>",
	// "table <name>", "sequence <name>", "function <name>",
	// "<table>.<column> <PRIVILEGE>" (schema-qualified outside
	// public), "<table> <PRIVILEGE>" for a table-level row, and
	// "excess ..." rows for privilege held beyond the census, on a
	// forbidden sentinel, as table ownership, as schema CREATE, or
	// as a role attribute or predefined escalation membership.
	// Per-column rows of an absent or mis-shaped table are suppressed.
	Missing []string
}

// Compatible reports whether the probe found the role exactly
// provisioned.
func (r Report) Compatible() bool { return r.Verdict == VerdictCompatible }

// arbiterTables are the tables whose ON CONFLICT arbiter unique
// indexes ProbeAdminWrite requires (the supplywrite census).
var arbiterTables = []string{
	"fact_records", "fact_work_items", "ingestion_scopes", "projector_scope_claim_fences",
}

// probeSpec is the flattened census one probe statement judges.
type probeSpec struct {
	schemas, tables, columns, privileges []string
	funcSchemas, funcNames, funcArgs     []string
	seqSchemas, seqNames                 []string
	forbSchemas, forbTables, forbPrivs   []string
	arbiters                             []string
	schemaCount, tableCount              int
}

// buildProbeSpec flattens grants into census quadruples, function
// rows, and sequence rows, and appends the forbidden checks. A
// table grant with no columns becomes one table-level quadruple
// (column "") judged with has_table_privilege.
func buildProbeSpec(grants []coreserve.AdminMutationGrant, forbidden []forbiddenCheck, arbiters []string) probeSpec {
	var s probeSpec
	schemas := map[string]bool{}
	tables := map[string]bool{}
	for _, g := range grants {
		switch g.Kind {
		case coreserve.AdminMutationObjectTable:
			schemas[g.Schema] = true
			tables[g.Schema+"\x00"+g.Table] = true
			if len(g.Columns) == 0 {
				s.schemas = append(s.schemas, g.Schema)
				s.tables = append(s.tables, g.Table)
				s.columns = append(s.columns, "")
				s.privileges = append(s.privileges, string(g.Privilege))
			}
			for _, c := range g.Columns {
				s.schemas = append(s.schemas, g.Schema)
				s.tables = append(s.tables, g.Table)
				s.columns = append(s.columns, c)
				s.privileges = append(s.privileges, string(g.Privilege))
			}
		case coreserve.AdminMutationObjectFunction:
			schemas[g.Schema] = true
			s.funcSchemas = append(s.funcSchemas, g.Schema)
			s.funcNames = append(s.funcNames, g.Table)
			s.funcArgs = append(s.funcArgs, strings.Join(g.Columns, ", "))
		case coreserve.AdminMutationObjectSequence:
			schemas[g.Schema] = true
			s.seqSchemas = append(s.seqSchemas, g.Schema)
			s.seqNames = append(s.seqNames, g.Table)
		case coreserve.AdminMutationObjectSchema:
		}
	}
	for _, f := range forbidden {
		s.forbSchemas = append(s.forbSchemas, f.schema)
		s.forbTables = append(s.forbTables, f.table)
		s.forbPrivs = append(s.forbPrivs, f.privilege)
	}
	s.arbiters = append([]string(nil), arbiters...)
	s.schemaCount = len(schemas)
	s.tableCount = len(tables)
	return s
}

// forbiddenCheck is one privilege that must not be held on one
// sentinel table.
type forbiddenCheck struct {
	schema, table, privilege string
}

func forbiddenAny(tables []string) []forbiddenCheck {
	var out []forbiddenCheck
	for _, t := range tables {
		for _, p := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			out = append(out, forbiddenCheck{"public", t, p})
		}
	}
	return out
}

func forbiddenWrites(tables []string) []forbiddenCheck {
	var out []forbiddenCheck
	for _, t := range tables {
		for _, p := range []string{"INSERT", "UPDATE", "DELETE"} {
			out = append(out, forbiddenCheck{"public", t, p})
		}
	}
	return out
}

// wantRows is the exact row count probeQuery returns for the spec:
// one per schema, table, census quadruple, function, and sequence,
// plus the excess block (7 per census table, 1 CREATE per schema, 9
// role rows, and 1 per forbidden check). A short or long read fails
// the probe instead of filing a verdict.
func (s probeSpec) wantRows() int {
	return s.schemaCount + s.tableCount + len(s.columns) + len(s.funcNames) + len(s.seqNames) +
		s.tableCount*7 + s.schemaCount + 9 + len(s.forbTables)
}

// ProbeRead judges db's role against ReadGrants in one statement.
// The container_image_identity_current_supports security-invoker
// view exception is preserved. A nil db is refused.
func ProbeRead(ctx context.Context, db *sql.DB) (Report, error) {
	return probe(ctx, db, Read, buildProbeSpec(ReadGrants(), nil, nil))
}

// ProbeAuthWrite judges db's role against AuthWriteGrants and files
// any privilege on a core pipeline sentinel as excess.
func ProbeAuthWrite(ctx context.Context, db *sql.DB, includeAudit bool) (Report, error) {
	return probe(ctx, db, AuthWrite, buildProbeSpec(AuthWriteGrants(includeAudit), forbiddenAny(authForbiddenCoreTables), nil))
}

// adminForbiddenChecks returns the admin writer's forbidden
// sentinels: any write on an auth sentinel, plus — when a separate
// audit pool owns the audit INSERT (includeAudit false) — any
// privilege at all on governance_audit_events, so a stale admin
// grant there cannot survive the move to audit isolation.
func adminForbiddenChecks(includeAudit bool) []forbiddenCheck {
	forbidden := forbiddenWrites(adminForbiddenAuthTables)
	if !includeAudit {
		forbidden = append(forbidden, forbiddenAny([]string{"governance_audit_events"})...)
	}
	return forbidden
}

// ProbeAdminWrite judges db's role against AdminWriteGrants, the
// ON CONFLICT arbiter indexes, and the activation-epoch sequence,
// and files any write privilege on an auth sentinel as excess.
// Without the audit census it also files any privilege on
// governance_audit_events as excess.
func ProbeAdminWrite(ctx context.Context, db *sql.DB, includeAudit bool) (Report, error) {
	return probe(ctx, db, AdminWrite, buildProbeSpec(AdminWriteGrants(includeAudit), adminForbiddenChecks(includeAudit), arbiterTables))
}

// ProbeAuditWrite judges db's role against AuditWriteGrants and
// files any privilege on an auth or pipeline sentinel as excess.
func ProbeAuditWrite(ctx context.Context, db *sql.DB) (Report, error) {
	return probe(ctx, db, AuditWrite, buildProbeSpec(AuditWriteGrants(), forbiddenAny(auditForbiddenTables), nil))
}

// ProbeRole judges db's role against the census of role. It exists
// so the boot can probe every configured role in one loop. An
// invalid role is refused before any SQL.
func ProbeRole(ctx context.Context, db *sql.DB, role Role, includeAudit bool) (Report, error) {
	switch role {
	case Read:
		return ProbeRead(ctx, db)
	case AuthWrite:
		return ProbeAuthWrite(ctx, db, includeAudit)
	case AdminWrite:
		return ProbeAdminWrite(ctx, db, includeAudit)
	case AuditWrite:
		return ProbeAuditWrite(ctx, db)
	default:
		return Report{}, fmt.Errorf("pgpools: unknown role %q", string(role))
	}
}

type probeRow struct {
	kind, name               string
	present, granted, shaped bool
}

func probe(ctx context.Context, db *sql.DB, role Role, spec probeSpec) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("pgpools: %s probe needs a pool", role)
	}
	rows, err := db.QueryContext(ctx, probeQuery,
		textArray(spec.schemas), textArray(spec.tables), textArray(spec.columns), textArray(spec.privileges),
		textArray(spec.funcSchemas), textArray(spec.funcNames), textArray(spec.funcArgs),
		textArray(spec.seqSchemas), textArray(spec.seqNames),
		textArray(spec.forbSchemas), textArray(spec.forbTables), textArray(spec.forbPrivs),
		textArray(spec.arbiters))
	if err != nil {
		return Report{}, fmt.Errorf("pgpools: %s probe query: %w", role, err)
	}
	defer func() { _ = rows.Close() }()
	var found []probeRow
	for rows.Next() {
		var row probeRow
		if err := rows.Scan(&row.kind, &row.name, &row.present, &row.granted, &row.shaped); err != nil {
			return Report{}, fmt.Errorf("pgpools: %s probe scan: %w", role, err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, fmt.Errorf("pgpools: %s probe rows: %w", role, err)
	}
	if want := spec.wantRows(); len(found) != want {
		return Report{}, fmt.Errorf("pgpools: %s probe read %d rows, want %d", role, len(found), want)
	}
	return foldProbeRows(found), nil
}

// foldProbeRows maps probe rows to a verdict. Tables are judged
// first regardless of row order: an absent or mis-shaped table files
// one row and suppresses its per-column rows.
func foldProbeRows(found []probeRow) Report {
	report := Report{Verdict: VerdictCompatible}
	suppressed := map[string]bool{}
	for _, row := range found {
		switch {
		case row.kind == "schema" && !row.granted:
			report.Missing = append(report.Missing, "schema "+row.name)
		case row.kind == "excess" && row.granted:
			report.Missing = append(report.Missing, "excess "+row.name)
		case row.kind == "table" && !row.present:
			report.Missing = append(report.Missing, "table "+row.name)
			suppressed[row.name] = true
			report.Verdict = VerdictAbsent
		case row.kind == "table" && !row.shaped:
			report.Missing = append(report.Missing, "table "+row.name)
			suppressed[row.name] = true
		case (row.kind == "function" || row.kind == "sequence") && !row.present:
			report.Missing = append(report.Missing, row.kind+" "+row.name)
			report.Verdict = VerdictAbsent
		case (row.kind == "function" || row.kind == "sequence") && (!row.granted || !row.shaped):
			report.Missing = append(report.Missing, row.kind+" "+row.name)
		}
	}
	for _, row := range found {
		if row.kind != "column" || suppressed[columnTable(row.name)] || suppressed[tableLevelName(row.name)] {
			continue
		}
		if !row.present || !row.granted || !row.shaped {
			report.Missing = append(report.Missing, row.name)
		}
	}
	if report.Verdict != VerdictAbsent && len(report.Missing) > 0 {
		report.Verdict = VerdictIncompatible
	}
	slices.Sort(report.Missing)
	report.Missing = slices.Compact(report.Missing)
	return report
}

// tableLevelName strips the trailing privilege from a column-row
// display name: "fact_records DELETE" becomes "fact_records", and
// "fact_records.payload SELECT" becomes "fact_records.payload".
func tableLevelName(name string) string {
	if i := strings.LastIndex(name, " "); i >= 0 {
		return name[:i]
	}
	return name
}

// columnTable strips privilege then the final column segment:
// "eshu_security.role_policy_state.active SELECT" becomes
// "eshu_security.role_policy_state".
func columnTable(name string) string {
	base := tableLevelName(name)
	if i := strings.LastIndex(base, "."); i >= 0 {
		return base[:i]
	}
	return base
}

// textArray renders values as a one-dimensional text[] literal for
// the pgx stdlib driver. The values are census constants, never
// caller input. An empty value renders quoted ("") so a table-level
// census row survives the array literal as an empty string instead
// of collapsing to NULL and shifting the parallel arrays; values
// carrying array punctuation are quoted the same way.
func textArray(values []string) string {
	var b strings.Builder
	b.WriteString("{")
	for i, v := range values {
		if i > 0 {
			b.WriteString(",")
		}
		if v == "" || strings.ContainsAny(v, ",{}\"\\ \t") {
			b.WriteByte('"')
			b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v))
			b.WriteByte('"')
			continue
		}
		b.WriteString(v)
	}
	b.WriteString("}")
	return b.String()
}
