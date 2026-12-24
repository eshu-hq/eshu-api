// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

func TestGrantStatementRendersQuotedIdentifiers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		grant adminmut.Grant
		role  string
		want  string
	}{
		{
			name:  "schema usage",
			grant: adminmut.Grant{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
			role:  "retire_role",
			want:  `GRANT USAGE ON SCHEMA "public" TO "retire_role"`,
		},
		{
			name: "column select",
			grant: adminmut.Grant{
				Kind: adminmut.ObjectTable, Schema: "public", Table: "workflow_work_items",
				Privilege: adminmut.PrivilegeSelect, Columns: []string{"scope_id", "status"},
			},
			role: "retire_role",
			want: `GRANT SELECT ("scope_id", "status") ON TABLE "public"."workflow_work_items" TO "retire_role"`,
		},
		{
			name: "column update",
			grant: adminmut.Grant{
				Kind: adminmut.ObjectTable, Schema: "public", Table: "t",
				Privilege: adminmut.PrivilegeUpdate, Columns: []string{"a"},
			},
			role: "r",
			want: `GRANT UPDATE ("a") ON TABLE "public"."t" TO "r"`,
		},
		{
			name: "column insert",
			grant: adminmut.Grant{
				Kind: adminmut.ObjectTable, Schema: "public", Table: "t",
				Privilege: adminmut.PrivilegeInsert, Columns: []string{"a", "b"},
			},
			role: "r",
			want: `GRANT INSERT ("a", "b") ON TABLE "public"."t" TO "r"`,
		},
		{
			name:  "table delete names no columns",
			grant: adminmut.Grant{Kind: adminmut.ObjectTable, Schema: "public", Table: "t", Privilege: adminmut.PrivilegeDelete},
			role:  "r",
			want:  `GRANT DELETE ON TABLE "public"."t" TO "r"`,
		},
		{
			name:  "delete quotes identifiers",
			grant: adminmut.Grant{Kind: adminmut.ObjectTable, Schema: `we"ird`, Table: `t"x`, Privilege: adminmut.PrivilegeDelete},
			role:  `r"o`,
			want:  `GRANT DELETE ON TABLE "we""ird"."t""x" TO "r""o"`,
		},
		{
			name: "embedded quote doubled",
			grant: adminmut.Grant{
				Kind: adminmut.ObjectTable, Schema: `we"ird`, Table: `t"x`,
				Privilege: adminmut.PrivilegeSelect, Columns: []string{`c"1`},
			},
			role: `r"o`,
			want: `GRANT SELECT ("c""1") ON TABLE "we""ird"."t""x" TO "r""o"`,
		},
		{
			name: "trigger does not change the statement",
			grant: adminmut.Grant{
				Kind: adminmut.ObjectTable, Schema: "public", Table: "t",
				Privilege: adminmut.PrivilegeSelect, Columns: []string{"a"}, Trigger: "some_trigger",
			},
			role: "r",
			want: `GRANT SELECT ("a") ON TABLE "public"."t" TO "r"`,
		},
		{
			name: "retired by does not change the statement",
			grant: adminmut.Grant{
				Kind: adminmut.ObjectTable, Schema: "public", Table: "t",
				Privilege: adminmut.PrivilegeSelect, Columns: []string{"a"}, Trigger: "some_trigger",
				RetiredBy: "999_some_migration.sql",
			},
			role: "r",
			want: `GRANT SELECT ("a") ON TABLE "public"."t" TO "r"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.grant.Statement(tc.role)
			if err != nil {
				t.Fatalf("Statement(%q) error = %v", tc.role, err)
			}
			if got != tc.want {
				t.Fatalf("Statement(%q) = %q, want %q", tc.role, got, tc.want)
			}
		})
	}
}

func TestGrantStatementRejectsMalformedRows(t *testing.T) {
	t.Parallel()
	valid := adminmut.Grant{
		Kind: adminmut.ObjectTable, Schema: "public", Table: "t",
		Privilege: adminmut.PrivilegeSelect, Columns: []string{"a"},
	}
	if _, err := valid.Statement("r"); err != nil {
		t.Fatalf("base grant must render, got %v", err)
	}
	cases := []struct {
		name  string
		role  string
		grant func(adminmut.Grant) adminmut.Grant
	}{
		{name: "empty role", role: "", grant: func(g adminmut.Grant) adminmut.Grant { return g }},
		{name: "blank role", role: "  ", grant: func(g adminmut.Grant) adminmut.Grant { return g }},
		{name: "empty schema", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Schema = ""; return g }},
		{name: "unknown kind", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Kind = "view"; return g }},
		{name: "unknown privilege", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Privilege = "TRUNCATE"; return g }},
		{name: "usage on table", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Privilege = adminmut.PrivilegeUsage; return g }},
		{name: "table row without table", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Table = ""; return g }},
		{name: "empty column name", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Columns = []string{"a", ""}; return g }},
		{name: "table row without columns", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.Columns = nil; return g }},
		{name: "insert row without columns", role: "r", grant: func(g adminmut.Grant) adminmut.Grant {
			g.Privilege, g.Columns = adminmut.PrivilegeInsert, nil
			return g
		}},
		{name: "update row without columns", role: "r", grant: func(g adminmut.Grant) adminmut.Grant {
			g.Privilege, g.Columns = adminmut.PrivilegeUpdate, nil
			return g
		}},
		{name: "delete row with columns", role: "r", grant: func(g adminmut.Grant) adminmut.Grant {
			g.Privilege = adminmut.PrivilegeDelete
			return g
		}},
		{name: "delete row without table", role: "r", grant: func(g adminmut.Grant) adminmut.Grant {
			g.Privilege, g.Table, g.Columns = adminmut.PrivilegeDelete, "", nil
			return g
		}},
		{name: "delete on schema", role: "r", grant: func(adminmut.Grant) adminmut.Grant {
			return adminmut.Grant{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeDelete}
		}},
		{name: "delete with bad retired by", role: "r", grant: func(g adminmut.Grant) adminmut.Grant {
			g.Privilege, g.Columns, g.RetiredBy = adminmut.PrivilegeDelete, nil, "999_x"
			return g
		}},
		{name: "select on schema", role: "r", grant: func(adminmut.Grant) adminmut.Grant {
			return adminmut.Grant{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeSelect}
		}},
		{name: "schema row naming a table", role: "r", grant: func(adminmut.Grant) adminmut.Grant {
			return adminmut.Grant{Kind: adminmut.ObjectSchema, Schema: "public", Table: "t", Privilege: adminmut.PrivilegeUsage}
		}},
		{name: "schema row with columns", role: "r", grant: func(adminmut.Grant) adminmut.Grant {
			return adminmut.Grant{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage, Columns: []string{"a"}}
		}},
		{name: "retired by a path", role: "r", grant: func(g adminmut.Grant) adminmut.Grant {
			g.RetiredBy = "go/internal/storage/postgres/migrations/999_x.sql"
			return g
		}},
		{name: "retired by a name without .sql", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.RetiredBy = "999_x"; return g }},
		{name: "retired by a bare .sql", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.RetiredBy = ".sql"; return g }},
		{name: "retired by a padded name", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.RetiredBy = " 999_x.sql"; return g }},
		{name: "retired by a blank name", role: "r", grant: func(g adminmut.Grant) adminmut.Grant { g.RetiredBy = "  "; return g }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.grant(valid).Statement(tc.role)
			if err == nil {
				t.Fatalf("Statement(%q) = %q, want an error", tc.role, got)
			}
			if got != "" {
				t.Fatalf("Statement returned text %q alongside error %v", got, err)
			}
		})
	}
}
