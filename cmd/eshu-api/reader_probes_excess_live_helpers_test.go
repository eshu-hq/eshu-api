// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// createGroupRole creates a NOLOGIN group role dropped with the test.
func createGroupRole(t *testing.T, db *retireLiveDB) string {
	t.Helper()
	name := "grp_" + liveHex(t, 5)
	db.exec(t, "CREATE ROLE "+name+" NOLOGIN NOSUPERUSER")
	t.Cleanup(func() {
		for _, s := range []string{"DROP OWNED BY " + name, "DROP ROLE IF EXISTS " + name} {
			if _, err := db.admin.Exec(context.Background(), s); err != nil {
				t.Errorf("cleanup %s: %v", s, err)
			}
		}
	})
	return name
}

// grantAllTo renders every grant row onto role the way createLoginRole does.
func grantAllTo(t *testing.T, db *retireLiveDB, role string, grants []coreserve.AdminMutationGrant) {
	t.Helper()
	for _, g := range grants {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		db.exec(t, stmt)
	}
}

// groupExcessRole builds a documented-grants login role holding group
// WITH INHERIT FALSE; extra statements (with {{group}}, {{qtable}},
// {{column}}, {{schema}} substituted) grant to the group, so every extra
// privilege is membership-reachable but never session-effective.
func groupExcessRole(t *testing.T, db *retireLiveDB, prefix string, grants []coreserve.AdminMutationGrant, schema, table, column string, extra ...string) (liveRole, string) {
	t.Helper()
	group := createGroupRole(t, db)
	for _, stmt := range extra {
		db.exec(t, strings.NewReplacer("{{group}}", group, "{{qtable}}", schema+"."+table, "{{column}}", column, "{{schema}}", schema).Replace(stmt))
	}
	r := db.createLoginRole(t, prefix, grants)
	db.exec(t, "GRANT "+group+" TO "+r.name+" WITH INHERIT FALSE")
	return r, group
}

// assertCompatible probes lane as r and requires compatible with no Missing.
func assertCompatible(t *testing.T, db *retireLiveDB, lane readerProbeLane, r liveRole) {
	t.Helper()
	verdict, missing, err := probeAsRole(t, db, lane, r)
	if err != nil || verdict != "compatible" || len(missing) != 0 {
		t.Fatalf("%s: probe = (%q, %v, %v), want compatible with nothing missing", lane.name, verdict, missing, err)
	}
}
