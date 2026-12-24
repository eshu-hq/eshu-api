// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"slices"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Privilege spellings used by the grant data files. They alias the
// coreserve vocabulary so the census rows stay one line each.
const (
	privUsage   = coreserve.AdminMutationPrivilegeUsage
	privSelect  = coreserve.AdminMutationPrivilegeSelect
	privInsert  = coreserve.AdminMutationPrivilegeInsert
	privUpdate  = coreserve.AdminMutationPrivilegeUpdate
	privDelete  = coreserve.AdminMutationPrivilegeDelete
	privExecute = coreserve.AdminMutationPrivilegeExecute
)

// parseCols splits a comma-separated column list. An empty csv means
// no columns (a table-level DELETE row).
func parseCols(csv string) []string {
	if csv == "" {
		return nil
	}
	return strings.Split(csv, ",")
}

func schemaGrant(schema string) coreserve.AdminMutationGrant {
	return coreserve.AdminMutationGrant{Kind: coreserve.AdminMutationObjectSchema, Schema: schema, Privilege: privUsage}
}

func tableGrant(schema, table string, priv coreserve.AdminMutationPrivilege, cols string) coreserve.AdminMutationGrant {
	return coreserve.AdminMutationGrant{Kind: coreserve.AdminMutationObjectTable, Schema: schema, Table: table, Privilege: priv, Columns: parseCols(cols)}
}

func funcGrant(schema, fn, args string) coreserve.AdminMutationGrant {
	return coreserve.AdminMutationGrant{Kind: coreserve.AdminMutationObjectFunction, Schema: schema, Table: fn, Privilege: privExecute, Columns: parseCols(args)}
}

// cloneGrants deep-copies grants so a caller cannot mutate the
// census. Columns slices are copied; nil stays nil.
func cloneGrants(in []coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(in))
	for i, g := range in {
		out[i] = g
		out[i].Columns = append([]string(nil), g.Columns...)
		if g.Columns == nil {
			out[i].Columns = nil
		}
	}
	return out
}

// mergeGrants unions grant lists by (kind, schema, table, privilege,
// trigger): columns union and sort, rows sort deterministically.
// Trigger and RetiredBy of the first row for a key are kept; merged
// rows in this package never differ on them for one key.
func mergeGrants(lists ...[]coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	type key struct {
		kind      coreserve.AdminMutationObjectKind
		schema    string
		table     string
		privilege coreserve.AdminMutationPrivilege
		trigger   string
	}
	byKey := map[key]*coreserve.AdminMutationGrant{}
	var order []key
	for _, list := range lists {
		for _, g := range list {
			k := key{g.Kind, g.Schema, g.Table, g.Privilege, g.Trigger}
			row, ok := byKey[k]
			if !ok {
				cp := g
				cp.Columns = append([]string(nil), g.Columns...)
				if g.Columns == nil {
					cp.Columns = nil
				}
				byKey[k] = &cp
				order = append(order, k)
				continue
			}
			for _, c := range g.Columns {
				if !slices.Contains(row.Columns, c) {
					row.Columns = append(row.Columns, c)
				}
			}
		}
	}
	out := make([]coreserve.AdminMutationGrant, 0, len(order))
	for _, k := range order {
		g := *byKey[k]
		slices.Sort(g.Columns)
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b coreserve.AdminMutationGrant) int {
		return slices.Compare([]string{a.Schema, string(a.Kind), a.Table, string(a.Privilege), a.Trigger},
			[]string{b.Schema, string(b.Kind), b.Table, string(b.Privilege), b.Trigger})
	})
	return out
}

// ReadGrants returns the unified SELECT-only read census: the
// deduplicated, sorted union of every former reader manifest (the
// 23 internal reader grant files, delta-union, adminread, authread,
// and the coreserve code-flow, code-content, collector-failure, and
// security-findings manifests). It carries zero write privileges.
// The result is a deep copy.
func ReadGrants() []coreserve.AdminMutationGrant {
	return mergeGrants(readGrantsA, readGrantsB)
}

// AuthWriteGrants returns the unified auth writer census: the 31
// identity/auth tables of the G2-G7 pools plus the governance audit
// SELECT summary columns. When includeAudit is true (no separate
// audit pool), the append-only audit INSERT joins it; the census
// never carries UPDATE or DELETE on governance_audit_events, and
// DELETE appears only on identity_local_auth_attempts. The result
// is a deep copy.
func AuthWriteGrants(includeAudit bool) []coreserve.AdminMutationGrant {
	if includeAudit {
		return mergeGrants(authWriteGrantsBase, coreserve.GovernanceAuditAppendGrants())
	}
	return mergeGrants(authWriteGrantsBase)
}

// AdminWriteGrants returns the unified admin writer census: every
// AdminMutationOperations manifest, the supply-chain suppression
// writer census, and the schema-probe ledger read. When
// includeAudit is true (no separate audit pool), the append-only
// audit INSERT joins it. It never carries UPDATE or DELETE on
// governance_audit_events. The result is a deep copy built from the
// live coreserve manifests, so trigger-scoped rows keep their exact
// shape.
func AdminWriteGrants(includeAudit bool) []coreserve.AdminMutationGrant {
	lists := make([][]coreserve.AdminMutationGrant, 0, 16)
	for _, op := range coreserve.AdminMutationOperations() {
		lists = append(lists, op.Grants)
	}
	lists = append(lists, supplyWriteGrantsData, coreserve.AdminMutationSchemaProbeGrants())
	if includeAudit {
		lists = append(lists, coreserve.GovernanceAuditAppendGrants())
	}
	return mergeGrants(lists...)
}

// AuditWriteGrants returns the optional audit pool census: schema
// USAGE, the append-only governance audit INSERT and event_id
// SELECT, and the schema-probe ledger read. Nothing else. The
// result is a deep copy.
func AuditWriteGrants() []coreserve.AdminMutationGrant {
	return mergeGrants(coreserve.GovernanceAuditAppendGrants(), coreserve.AdminMutationSchemaProbeGrants())
}

// grantsFor returns the census a probe or render judges for role.
// includeAudit folds the audit INSERT into the writer censuses; it
// is ignored for Read and AuditWrite. An invalid role yields nil.
func grantsFor(role Role, includeAudit bool) []coreserve.AdminMutationGrant {
	switch role {
	case Read:
		return ReadGrants()
	case AuthWrite:
		return AuthWriteGrants(includeAudit)
	case AdminWrite:
		return AdminWriteGrants(includeAudit)
	case AuditWrite:
		return AuditWriteGrants()
	default:
		return nil
	}
}

// AuthForbiddenCoreTables lists, sorted, the core pipeline sentinel
// tables the auth writer must hold zero privileges on. ProbeAuthWrite
// files any privilege on one as excess.
func AuthForbiddenCoreTables() []string {
	return append([]string(nil), authForbiddenCoreTables...)
}

var authForbiddenCoreTables = []string{
	"content_entities",
	"content_files",
	"eshu_search_index_documents",
	"fact_records",
	"fact_work_items",
	"ingestion_scopes",
	"repository_retirements",
	"scope_generations",
	"supply_chain_impact_canonical_winners",
	"workflow_work_items",
}

// AdminForbiddenAuthTables lists, sorted, the auth tables the admin
// writer must hold zero write privileges on. ProbeAdminWrite files
// any INSERT, UPDATE, or DELETE on one as excess. SELECT stays
// allowed where a manifest needs it (repository retirements reads
// scope targets for cascade pre-counts).
func AdminForbiddenAuthTables() []string {
	return append([]string(nil), adminForbiddenAuthTables...)
}

var adminForbiddenAuthTables = []string{
	"browser_sessions",
	"identity_bootstrap_credentials",
	"identity_local_credentials",
	"identity_mfa_factors",
	"identity_provider_config_revisions",
	"identity_provider_configs",
	"identity_role_grants",
	"identity_role_repository_targets",
	"identity_role_scope_targets",
	"identity_roles",
	"identity_sign_in_policies",
	"identity_token_metadata",
	"identity_users",
}

// auditForbiddenTables lists the sentinels the audit pool must hold
// zero privileges on: a core pipeline sample and an auth sample.
var auditForbiddenTables = []string{
	"browser_sessions",
	"fact_records",
	"fact_work_items",
	"identity_users",
	"ingestion_scopes",
}
