// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"os"
	"strings"
	"testing"
)

// TestPostgresRolesDocMatchesRender pins the deployment SQL manifest
// in docs/reference/postgres-roles.md to RenderRoleSQL byte-for-byte.
// The page carries exactly four fenced sql blocks, in role order:
// Read, AuthWrite, AdminWrite, AuditWrite. The writer blocks render
// with includeAudit=true, the default three-role deployment the page
// documents; the page names the exact lines audit isolation omits.
// Any census edit that changes a render must update the page in the
// same commit, so deployment charts never provision stale grants.
func TestPostgresRolesDocMatchesRender(t *testing.T) {
	raw, err := os.ReadFile("../../docs/reference/postgres-roles.md")
	if err != nil {
		t.Fatalf("read postgres-roles.md: %v", err)
	}
	blocks := sqlFences(string(raw))
	want := []struct {
		role Role
		sql  string
	}{
		{Read, RenderRoleSQL(Read, "eshu_api_read", false)},
		{AuthWrite, RenderRoleSQL(AuthWrite, "eshu_api_auth_write", true)},
		{AdminWrite, RenderRoleSQL(AdminWrite, "eshu_api_admin_write", true)},
		{AuditWrite, RenderRoleSQL(AuditWrite, "eshu_api_audit_write", false)},
	}
	if len(blocks) != len(want) {
		t.Fatalf("postgres-roles.md carries %d sql blocks, want %d (one per role, in role order)",
			len(blocks), len(want))
	}
	for i, w := range want {
		if w.sql == "" {
			t.Fatalf("RenderRoleSQL(%s) rendered empty; the census is broken", w.role)
		}
		if blocks[i] != w.sql {
			t.Errorf("postgres-roles.md block %d (%s) drifts from RenderRoleSQL:\n%s",
				i+1, w.role, firstSQLDrift(blocks[i], w.sql))
		}
	}
}

// sqlFences extracts the contents of every fenced sql block in doc,
// in document order. A block's content keeps its trailing newline, so
// it compares byte-for-byte against a render.
func sqlFences(doc string) []string {
	var blocks []string
	rest := doc
	for {
		open := strings.Index(rest, "```sql\n")
		if open < 0 {
			return blocks
		}
		rest = rest[open+len("```sql\n"):]
		end := strings.Index(rest, "```")
		if end < 0 {
			return blocks
		}
		blocks = append(blocks, rest[:end])
		rest = rest[end:]
	}
}

// firstSQLDrift reports the first line where got and want differ, so
// a drift failure names the stale grant instead of dumping two
// censuses.
func firstSQLDrift(got, want string) string {
	gotLines := strings.Split(got, "\n")
	wantLines := strings.Split(want, "\n")
	for i := 0; i < len(gotLines) && i < len(wantLines); i++ {
		if gotLines[i] != wantLines[i] {
			return "first differing line " + strings.TrimSpace(gotLines[i]) +
				" (want " + strings.TrimSpace(wantLines[i]) + ")"
		}
	}
	return "blocks differ only in line count"
}
