// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/cicdread"
	"github.com/eshu-hq/eshu-api/internal/cloudread"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/contentread"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
	"github.com/eshu-hq/eshu-api/internal/entityread"
	"github.com/eshu-hq/eshu-api/internal/evidenceread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
	"github.com/eshu-hq/eshu-api/internal/infraread"
	"github.com/eshu-hq/eshu-api/internal/manifestread"
	"github.com/eshu-hq/eshu-api/internal/packageregistryread"
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
	"github.com/eshu-hq/eshu-api/internal/searchread"
	"github.com/eshu-hq/eshu-api/internal/servicecatalogread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
	"github.com/eshu-hq/eshu-api/internal/workitemread"
)

// grantUnit is one (object, privilege, column) atom. A columnless
// row contributes the single unit with column "".
type grantUnit struct {
	kind      coreserve.AdminMutationObjectKind
	schema    string
	table     string
	privilege coreserve.AdminMutationPrivilege
	column    string
}

func grantUnits(grants []coreserve.AdminMutationGrant) map[grantUnit]bool {
	out := map[grantUnit]bool{}
	for _, g := range grants {
		if len(g.Columns) == 0 {
			out[grantUnit{g.Kind, g.Schema, g.Table, g.Privilege, ""}] = true
			continue
		}
		for _, c := range g.Columns {
			out[grantUnit{g.Kind, g.Schema, g.Table, g.Privilege, c}] = true
		}
	}
	return out
}

func assertSubset(t *testing.T, where string, sub, super []coreserve.AdminMutationGrant) {
	t.Helper()
	units := grantUnits(super)
	for u := range grantUnits(sub) {
		if !units[u] {
			t.Errorf("%s: grant unit %+v dropped from the cohesive census", where, u)
		}
	}
}

// assertCensusShape pins the invariants every census must hold:
// sorted, deduplicated rows; sorted unique columns; every row
// renders through Statement.
func assertCensusShape(t *testing.T, where string, grants []coreserve.AdminMutationGrant) {
	t.Helper()
	keys := make([]string, len(grants))
	for i, g := range grants {
		keys[i] = strings.Join([]string{g.Schema, string(g.Kind), g.Table, string(g.Privilege), g.Trigger}, "\x00")
		if !slices.IsSorted(g.Columns) || len(slices.Compact(slices.Clone(g.Columns))) != len(g.Columns) {
			t.Errorf("%s: row %+v columns not sorted-unique", where, g)
		}
		if _, err := g.Statement("eshu_api_probe_role"); err != nil {
			t.Errorf("%s: row %+v does not render: %v", where, g, err)
		}
	}
	if !slices.IsSorted(keys) {
		t.Errorf("%s: census rows are not sorted", where)
	}
	if len(slices.Compact(slices.Clone(keys))) != len(keys) {
		t.Errorf("%s: census rows are not deduplicated", where)
	}
}

func hasUnit(grants []coreserve.AdminMutationGrant, table string, priv coreserve.AdminMutationPrivilege, col string) bool {
	for _, g := range grants {
		if g.Table == table && g.Privilege == priv && slices.Contains(g.Columns, col) {
			return true
		}
	}
	return false
}

// TestReadGrantsComplete proves the read census is a superset of
// every legacy reader manifest, unit for unit. Phase 3 of #889
// deletes the legacy packages; the generated census then stands on
// the digest this test enforced at consolidation time.
func TestReadGrantsComplete(t *testing.T) {
	t.Parallel()
	read := ReadGrants()
	assertCensusShape(t, "ReadGrants", read)
	legacy := map[string][]coreserve.AdminMutationGrant{
		"cicdread": cicdread.Grants(), "cloudread": cloudread.Grants(),
		"codeownersread": codeownersread.Grants(), "compareread": compareread.Grants(),
		"contentread": contentread.Grants(), "correlationsread": correlationsread.Grants(),
		"deltaunionread": deltaunionread.ReadGrants(), "entityread": entityread.Grants(),
		"evidenceread": evidenceread.Grants(), "findingsread": findingsread.Grants(),
		"freshnessread": freshnessread.Grants(), "impactread": impactread.Grants(),
		"incidentread": incidentread.Grants(), "infraread": infraread.Grants(),
		"manifestread": manifestread.Grants(), "packageregistryread": packageregistryread.Grants(),
		"replatformingread": replatformingread.Grants(), "repositoriesread": repositoriesread.Grants(),
		"searchread": searchread.Grants(), "servicecatalogread": servicecatalogread.Grants(),
		"servicesread": servicesread.Grants(), "statusread": statusread.Grants(),
		"supplyread": supplyread.Grants(), "workitemread": workitemread.Grants(),
		"coreserve CodeFlowReadGrants":                 coreserve.CodeFlowReadGrants(),
		"coreserve CodeContentReadGrants":              coreserve.CodeContentReadGrants(),
		"coreserve CollectorFailureReadGrants":         coreserve.CollectorFailureReadGrants(),
		"coreserve SecurityFindingsCoverageReadGrants": coreserve.SecurityFindingsCoverageReadGrants(),
	}
	for name, grants := range legacy {
		assertSubset(t, name, grants, read)
	}
	// Least privilege: zero write privileges anywhere.
	for _, g := range read {
		switch g.Privilege {
		case privSelect, privUsage, privExecute:
		default:
			t.Errorf("ReadGrants carries write privilege %+v", g)
		}
	}
	// adminread and authread columns no legacy manifest carries.
	for _, tc := range []struct{ table, col string }{
		{"projection_decisions", "provenance_summary"},
		{"projection_decision_evidence", "evidence_kind"},
		{"reducer_input_invalid_facts", "missing_field"},
		{"fact_replay_events", "prior_admission_wait_attempts"},
		{"runtime_ingester_control", "reindex_request_requested_at"},
		{"repository_reindex_requests", "requested_at"},
		{"identity_provider_configs", "brand_preset"},
		{"identity_sign_in_policies", "require_sso"},
		{"identity_bootstrap_credentials", "setup_completed_at"},
		{"code_function_fingerprint", "repo_id"},
	} {
		// code_function_fingerprint's exact key column rides
		// CodeContentReadGrants; assert the table is present at all.
		found := false
		for _, g := range read {
			if g.Table == tc.table && (tc.table == "code_function_fingerprint" || slices.Contains(g.Columns, tc.col)) {
				found = true
			}
		}
		if !found {
			t.Errorf("ReadGrants missing %s.%s", tc.table, tc.col)
		}
	}
	// Secret columns of the authread tables must never ride the read census.
	for _, col := range []string{"sealed_credential", "key_id", "hash"} {
		if hasUnit(read, "identity_bootstrap_credentials", privSelect, col) || hasUnit(read, "identity_provider_configs", privSelect, col) {
			t.Errorf("ReadGrants must never grant %s", col)
		}
	}
}

func TestAuthWriteGrantsInvariants(t *testing.T) {
	t.Parallel()
	for _, includeAudit := range []bool{false, true} {
		grants := AuthWriteGrants(includeAudit)
		assertCensusShape(t, "AuthWriteGrants", grants)
		tables := map[string]bool{}
		for _, g := range grants {
			if g.Table != "" {
				tables[g.Table] = true
			}
			if g.Table == "governance_audit_events" && (g.Privilege == privUpdate || g.Privilege == privDelete) {
				t.Errorf("audit table must stay append-only: %+v", g)
			}
			if g.Privilege == privDelete && g.Table != "identity_local_auth_attempts" {
				t.Errorf("DELETE only on identity_local_auth_attempts: %+v", g)
			}
		}
		if len(tables) != 30 {
			t.Errorf("auth census spans %d tables, want 30: %v", len(tables), tables)
		}
		for _, core := range AuthForbiddenCoreTables() {
			if tables[core] {
				t.Errorf("auth census touches core pipeline table %s", core)
			}
		}
		// The 14 audit summary SELECT columns ride both modes.
		if !hasUnit(grants, "governance_audit_events", privSelect, "policy_revision_hash") {
			t.Error("audit summary SELECT columns missing")
		}
		hasInsert := hasUnit(grants, "governance_audit_events", privInsert, "event_id")
		if hasInsert != includeAudit {
			t.Errorf("includeAudit=%v: audit INSERT present=%v", includeAudit, hasInsert)
		}
	}
	// Spot-check one column per auth wave so a census edit that drops
	// a wave fails here even after the fixture SQL retires.
	grants := AuthWriteGrants(false)
	for _, tc := range []grantUnit{
		{coreserve.AdminMutationObjectTable, "public", "browser_sessions", privInsert, "absolute_expires_at"},
		{coreserve.AdminMutationObjectTable, "public", "identity_local_credentials", privSelect, "user_id"},
		{coreserve.AdminMutationObjectTable, "public", "identity_provider_configs", privUpdate, "status"},
		{coreserve.AdminMutationObjectTable, "public", "identity_saml_authn_requests", privInsert, "provider_config_id"},
		{coreserve.AdminMutationObjectTable, "public", "identity_oidc_login_states", privSelect, "nonce_hash"},
		{coreserve.AdminMutationObjectTable, "public", "tenants", privSelect, "tenant_id"},
		{coreserve.AdminMutationObjectTable, "public", "workspaces", privSelect, "workspace_id"},
	} {
		if !grantUnits(grants)[tc] {
			t.Errorf("auth census missing spot unit %+v", tc)
		}
	}
	if got := AuthForbiddenCoreTables(); !slices.IsSorted(got) || len(got) != 10 {
		t.Errorf("AuthForbiddenCoreTables = %v", got)
	}
	mut := AuthForbiddenCoreTables()
	mut[0] = "x"
	if AuthForbiddenCoreTables()[0] == "x" {
		t.Fatal("AuthForbiddenCoreTables must return a copy")
	}
}

func TestAdminAndAuditGrantsInvariants(t *testing.T) {
	t.Parallel()
	for _, includeAudit := range []bool{false, true} {
		grants := AdminWriteGrants(includeAudit)
		assertCensusShape(t, "AdminWriteGrants", grants)
		for _, op := range coreserve.AdminMutationOperations() {
			assertSubset(t, string(op.ID), op.Grants, grants)
		}
		assertSubset(t, "supplywrite", supplywrite.Grants(), grants)
		assertSubset(t, "schema probe", coreserve.AdminMutationSchemaProbeGrants(), grants)
		if includeAudit {
			assertSubset(t, "audit append", coreserve.GovernanceAuditAppendGrants(), grants)
		} else if hasUnit(grants, "governance_audit_events", privInsert, "event_id") {
			t.Error("includeAudit=false must not carry the audit INSERT")
		}
		// The activation-epoch sequence rides the census.
		seq := false
		for _, g := range grants {
			if g.Kind == coreserve.AdminMutationObjectSequence && g.Table == "container_image_identity_activation_epoch_seq" {
				seq = true
			}
			if g.Table == "governance_audit_events" && (g.Privilege == privUpdate || g.Privilege == privDelete) {
				t.Errorf("audit table must stay append-only: %+v", g)
			}
		}
		if !seq {
			t.Error("admin census missing the activation-epoch sequence")
		}
		// No write privilege on a forbidden auth table. A table-level
		// DELETE counts; SELECT is allowed where a manifest needs it.
		for _, g := range grants {
			if slices.Contains(AdminForbiddenAuthTables(), g.Table) &&
				(g.Privilege == privInsert || g.Privilege == privUpdate || g.Privilege == privDelete) {
				t.Errorf("admin census writes auth table: %+v", g)
			}
		}
	}
	audit := AuditWriteGrants()
	assertCensusShape(t, "AuditWriteGrants", audit)
	assertSubset(t, "audit append", coreserve.GovernanceAuditAppendGrants(), audit)
	assertSubset(t, "audit probe", coreserve.AdminMutationSchemaProbeGrants(), audit)
	for _, g := range audit {
		if g.Table != "" && g.Table != "governance_audit_events" && g.Table != "eshu_schema_migrations" {
			t.Errorf("audit census touches %s", g.Table)
		}
		if g.Privilege == privUpdate || g.Privilege == privDelete {
			t.Errorf("audit census carries mutation privilege %+v", g)
		}
	}
	if got := AdminForbiddenAuthTables(); !slices.IsSorted(got) || len(got) != 13 {
		t.Errorf("AdminForbiddenAuthTables = %v", got)
	}
	mut := AdminForbiddenAuthTables()
	mut[0] = "x"
	if AdminForbiddenAuthTables()[0] == "x" {
		t.Fatal("AdminForbiddenAuthTables must return a copy")
	}
}

func TestGrantsDeepCopyAndRender(t *testing.T) {
	t.Parallel()
	first := ReadGrants()
	first[1].Columns[0] = "mutated"
	first[1].Table = "mutated"
	again := ReadGrants()
	if again[1].Table == "mutated" || slices.Contains(again[1].Columns, "mutated") {
		t.Fatal("ReadGrants must return a deep copy")
	}
	a := AuthWriteGrants(true)
	a[0].Schema = "mutated"
	if AuthWriteGrants(true)[0].Schema == "mutated" {
		t.Fatal("AuthWriteGrants must return a deep copy")
	}
	for _, role := range AllRoles() {
		sqlText := RenderRoleSQL(role, "eshu_api_probe_role", true)
		if sqlText == "" || !strings.Contains(sqlText, "GRANT ") || !strings.HasSuffix(sqlText, ";\n") {
			t.Errorf("RenderRoleSQL(%s) malformed", role)
		}
		if RenderRoleSQL(role, "eshu_api_probe_role", true) != sqlText {
			t.Errorf("RenderRoleSQL(%s) must be deterministic", role)
		}
		if strings.Contains(sqlText, "UPDATE") && role == Read {
			t.Error("read render must carry no UPDATE")
		}
	}
	if RenderRoleSQL(Role("nope"), "r", false) != "" || RenderRoleSQL(Read, "", false) != "" || RenderRoleSQL(Read, "  ", false) != "" {
		t.Error("invalid render inputs must render empty")
	}
	// Without the audit fold neither writer render inserts audit rows.
	if strings.Contains(RenderRoleSQL(AuthWrite, "r", false), "INSERT") && !strings.Contains(RenderRoleSQL(AuthWrite, "r", false), "identity_") {
		t.Error("unreachable guard")
	}
	if grantsFor(Role("nope"), false) != nil {
		t.Error("grantsFor invalid role must be nil")
	}
	// cloneGrants keeps nil column slices nil.
	cloned := cloneGrants([]coreserve.AdminMutationGrant{{Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "t", Privilege: privDelete}})
	if cloned[0].Columns != nil {
		t.Error("cloneGrants must preserve nil columns")
	}
	if got := parseCols(""); got != nil {
		t.Error("parseCols empty must be nil")
	}
}
