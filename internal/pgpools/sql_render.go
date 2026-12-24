// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"strings"
)

// RenderRoleSQL renders the deterministic GRANT statements that
// provision roleName for role, one per line, each terminated with a
// semicolon, in census order. Rendering goes through
// coreserve.AdminMutationGrant.Statement, so no GRANT text is
// authored here. includeAudit folds the audit INSERT into the
// writer roles exactly as AuthWriteGrants and AdminWriteGrants do.
//
// An invalid role or an empty role name renders the empty string: a
// caller that cannot name the role must not receive SQL that looks
// provisionable. A grant row Statement refuses is skipped; the unit
// tests prove every census row renders, so a skip can only follow a
// census edit that also breaks those tests.
func RenderRoleSQL(role Role, roleName string, includeAudit bool) string {
	if !role.Valid() || strings.TrimSpace(roleName) == "" {
		return ""
	}
	var b strings.Builder
	for _, g := range grantsFor(role, includeAudit) {
		stmt, err := g.Statement(roleName)
		if err != nil {
			continue
		}
		b.WriteString(stmt)
		b.WriteString(";\n")
	}
	return b.String()
}
