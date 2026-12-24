// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// allProbeLanes are the cohesive pgpools probes (#889): the unified
// read census and the admin writer census (the writer variant).
func allProbeLanes() []readerProbeLane {
	return convertedProbeLanes()
}

// probeLaneByName returns the lane with the given package name.
func probeLaneByName(t *testing.T, name string) readerProbeLane {
	t.Helper()
	for _, lane := range allProbeLanes() {
		if lane.name == name {
			return lane
		}
	}
	t.Fatalf("no probe lane %q", name)
	return readerProbeLane{}
}

// firstCensusTable returns the first ordinary census table of grants
// (skipping the security-invoker view) with its first census column:
// the object the excess grants below are aimed at.
func firstCensusTable(t *testing.T, grants []coreserve.AdminMutationGrant) (schema, table, column string) {
	t.Helper()
	for _, g := range grants {
		if g.Kind != coreserve.AdminMutationObjectTable || len(g.Columns) == 0 {
			continue
		}
		if g.Table == "container_image_identity_current_supports" {
			continue
		}
		return g.Schema, g.Table, g.Columns[0]
	}
	t.Fatal("grants carry no census table")
	return "", "", ""
}

// tableDisplay renders a census table the way the standard probes
// name it in Missing: unqualified in public, qualified elsewhere.
// supplywrite names its tables bare in every schema, but its census
// lives only in public, so the same rendering applies.
func tableDisplay(schema, table string) string {
	if schema == "public" {
		return table
	}
	return schema + "." + table
}

// excessRole builds a login role holding exactly grants plus the
// extra statements (with {role}, {qtable}, {column}, and
// {schema} substituted), and returns it.
func excessRole(t *testing.T, db *retireLiveDB, prefix string, grants []coreserve.AdminMutationGrant, schema, table, column string, extra ...string) liveRole {
	t.Helper()
	r := db.createLoginRole(t, prefix, grants)
	for _, stmt := range extra {
		stmt = strings.NewReplacer(
			"{{role}}", r.name,
			"{{qtable}}", schema+"."+table,
			"{{column}}", column,
			"{{schema}}", schema,
		).Replace(stmt)
		db.exec(t, stmt)
	}
	return r
}

// assertExcess probes lane as r and requires an incompatible verdict
// naming want, never a probe error and never absent.
func assertExcess(t *testing.T, db *retireLiveDB, lane readerProbeLane, r liveRole, want string) {
	t.Helper()
	verdict, missing, err := probeAsRole(t, db, lane, r)
	if err != nil {
		t.Fatalf("%s: probe error = %v, want incompatible naming %q", lane.name, err, want)
	}
	if verdict != "incompatible" || !slices.Contains(missing, want) {
		t.Fatalf("%s: probe = (%q, %v), want incompatible naming %q", lane.name, verdict, missing, want)
	}
}

// TestReaderProbesExcessLive is the #709 live proof on PostgreSQL 18.
// Every adopted lane first proves the documented-grants-only role
// compatible (the excess check files no false positives on the exact
// provisioning) and two representative excesses incompatible; the
// full matrix runs on contentread and impactread, and the writer
// variant matrix on supplywrite. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres CI job selects
// it and fails on a skip.
func TestReaderProbesExcessLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the reader probe excess proof needs a live database")
	}
	db := newRetireLiveDB(t, base)

	t.Run("every lane: documented compatible, representative excess incompatible", func(t *testing.T) {
		for _, lane := range allProbeLanes() {
			t.Run(lane.name, func(t *testing.T) {
				grants := lane.grants()
				schema, table, column := firstCensusTable(t, grants)
				disp := tableDisplay(schema, table)

				full := db.createLoginRole(t, lane.prefix, grants)
				verdict, missing, err := probeAsRole(t, db, lane, full)
				if err != nil || verdict != "compatible" || len(missing) != 0 {
					t.Fatalf("documented grants: probe = (%q, %v, %v), want compatible (excess check must not false-positive)", verdict, missing, err)
				}

				del := excessRole(t, db, lane.prefix+"d", grants, schema, table, column, "GRANT DELETE ON {{qtable}} TO {{role}}")
				assertExcess(t, db, lane, del, "excess table "+disp+" DELETE")

				wad := excessRole(t, db, lane.prefix+"w", grants, schema, table, column, "GRANT pg_write_all_data TO {{role}}")
				assertExcess(t, db, lane, wad, "excess role pg_write_all_data")
			})
		}
	})

	matrix := []struct {
		name  string
		extra string
		want  string
	}{
		{"table INSERT", "GRANT INSERT ON {{qtable}} TO {{role}}", "excess table {disp} INSERT"},
		{"table UPDATE", "GRANT UPDATE ON {{qtable}} TO {{role}}", "excess table {disp} UPDATE"},
		{"table DELETE", "GRANT DELETE ON {{qtable}} TO {{role}}", "excess table {disp} DELETE"},
		{"table TRUNCATE", "GRANT TRUNCATE ON {{qtable}} TO {{role}}", "excess table {disp} TRUNCATE"},
		{"table MAINTAIN", "GRANT MAINTAIN ON {{qtable}} TO {{role}}", "excess table {disp} MAINTAIN"},
		{"column UPDATE", "GRANT UPDATE ({{column}}) ON {{qtable}} TO {{role}}", "excess table {disp} UPDATE"},
		{"column INSERT", "GRANT INSERT ({{column}}) ON {{qtable}} TO {{role}}", "excess table {disp} INSERT"},
		{"pg_write_all_data", "GRANT pg_write_all_data TO {{role}}", "excess role pg_write_all_data"},
		{"pg_read_all_data", "GRANT pg_read_all_data TO {{role}}", "excess role pg_read_all_data"},
		{"pg_write_server_files", "GRANT pg_write_server_files TO {{role}}", "excess role pg_write_server_files"},
		{"schema CREATE", "GRANT CREATE ON SCHEMA {{schema}} TO {{role}}", "excess schema {schema} CREATE"},
		{"CREATEDB", "ALTER ROLE {{role}} CREATEDB", "excess role rolcreatedb"},
		{"CREATEROLE", "ALTER ROLE {{role}} CREATEROLE", "excess role rolcreaterole"},
		{"BYPASSRLS", "ALTER ROLE {{role}} BYPASSRLS", "excess role rolbypassrls"},
	}
	for _, laneName := range []string{"pgpools_read"} {
		t.Run("full matrix "+laneName, func(t *testing.T) {
			lane := probeLaneByName(t, laneName)
			grants := lane.grants()
			schema, table, column := firstCensusTable(t, grants)
			disp := tableDisplay(schema, table)
			for _, tc := range matrix {
				t.Run(tc.name, func(t *testing.T) {
					r := excessRole(t, db, lane.prefix+"m", grants, schema, table, column, tc.extra)
					want := strings.NewReplacer("{disp}", disp, "{schema}", schema).Replace(tc.want)
					assertExcess(t, db, lane, r, want)
				})
			}
			t.Run("table owner membership", func(t *testing.T) {
				assertOwnerExcess(t, db, lane, schema, table, disp)
			})
			t.Run("superuser through a raw pool", func(t *testing.T) {
				pool, err := sql.Open("pgx", db.dsn("", "", map[string]string{"sslmode": "disable"}))
				if err != nil {
					t.Fatalf("open superuser pool: %v", err)
				}
				defer func() { _ = pool.Close() }()
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				verdict, missing, err := lane.probe(ctx, pool)
				if err != nil || verdict != "incompatible" || !slices.Contains(missing, "excess role rolsuper") {
					t.Fatalf("superuser probe = (%q, %v, %v), want incompatible naming excess role rolsuper", verdict, missing, err)
				}
			})
			t.Run("the excess write itself is really held", func(t *testing.T) {
				r := excessRole(t, db, lane.prefix+"x", grants, schema, table, column, "GRANT DELETE ON {{qtable}} TO {{role}}")
				if got := db.sqlStateAs(t, r, "DELETE FROM "+schema+"."+table); got == sqlStateDenied || got != "" {
					t.Fatalf("DELETE as the excess role = %q, want success: the pre-#709 repro write must really be held", got)
				}
				assertExcess(t, db, lane, r, "excess table "+disp+" DELETE")
			})
		})
	}

	for _, laneName := range []string{"pgpools_read"} {
		t.Run("NOINHERIT membership "+laneName, func(t *testing.T) {
			lane := probeLaneByName(t, laneName)
			grants := lane.grants()
			schema, table, column := firstCensusTable(t, grants)
			disp := tableDisplay(schema, table)
			cases := []struct{ name, extra, want string }{
				{"group DELETE", "GRANT DELETE ON {{qtable}} TO {{group}}", "excess table " + disp + " DELETE"},
				{"group column UPDATE", "GRANT UPDATE ({{column}}) ON {{qtable}} TO {{group}}", "excess table " + disp + " UPDATE"},
				{"group schema CREATE", "GRANT CREATE ON SCHEMA {{schema}} TO {{group}}", "excess schema " + schema + " CREATE"},
				{"group CREATEDB", "ALTER ROLE {{group}} CREATEDB", "excess role rolcreatedb"},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					r, _ := groupExcessRole(t, db, lane.prefix+"g", grants, schema, table, column, tc.extra)
					assertExcess(t, db, lane, r, tc.want)
				})
			}
			t.Run("group DELETE is real via SET ROLE", func(t *testing.T) {
				r, group := groupExcessRole(t, db, lane.prefix+"s", grants, schema, table, column, "GRANT USAGE ON SCHEMA {{schema}} TO {{group}}", "GRANT DELETE ON {{qtable}} TO {{group}}")
				if got := db.sqlStateAs(t, r, "DELETE FROM "+schema+"."+table); got != sqlStateDenied {
					t.Fatalf("direct DELETE as NOINHERIT member = %q, want %q (not session-effective)", got, sqlStateDenied)
				}
				pool, err := sql.Open("pgx", db.roleDSN(r, "auto"))
				if err != nil {
					t.Fatalf("open role pool: %v", err)
				}
				defer func() { _ = pool.Close() }()
				pool.SetMaxOpenConns(1)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				conn, err := pool.Conn(ctx)
				if err != nil {
					t.Fatalf("role conn: %v", err)
				}
				defer func() { _ = conn.Close() }()
				if _, err := conn.ExecContext(ctx, "SET ROLE "+group); err != nil {
					t.Fatalf("SET ROLE %s: %v", group, err)
				}
				if _, err := conn.ExecContext(ctx, "DELETE FROM "+schema+"."+table); err != nil {
					t.Fatalf("DELETE after SET ROLE %s: %v, want success (membership-reachable write is real)", group, err)
				}
				assertExcess(t, db, lane, r, "excess table "+disp+" DELETE")
			})
			t.Run("transitive group DELETE", func(t *testing.T) {
				gWrite := createGroupRole(t, db)
				db.exec(t, "GRANT DELETE ON "+schema+"."+table+" TO "+gWrite)
				gMid := createGroupRole(t, db)
				db.exec(t, "GRANT "+gWrite+" TO "+gMid+" WITH INHERIT FALSE")
				r := db.createLoginRole(t, lane.prefix+"t", grants)
				db.exec(t, "GRANT "+gMid+" TO "+r.name+" WITH INHERIT FALSE")
				assertExcess(t, db, lane, r, "excess table "+disp+" DELETE")
			})
			t.Run("read-only group compatible", func(t *testing.T) {
				r, _ := groupExcessRole(t, db, lane.prefix+"r", grants, schema, table, column, "GRANT USAGE ON SCHEMA {{schema}} TO {{group}}", "GRANT SELECT ({{column}}) ON {{qtable}} TO {{group}}")
				assertCompatible(t, db, lane, r)
			})
			t.Run("group-delivered documented grants compatible", func(t *testing.T) {
				group := createGroupRole(t, db)
				grantAllTo(t, db, group, grants)
				r := db.createLoginRole(t, lane.prefix+"d", nil)
				db.exec(t, "GRANT "+group+" TO "+r.name+" WITH INHERIT TRUE")
				assertCompatible(t, db, lane, r)
			})
		})
	}

	t.Run("writer variant pgpools_admin_write", func(t *testing.T) {
		lane := probeLaneByName(t, "pgpools_admin_write")
		grants := lane.grants()
		schema, table, nonCensus := tableWithNonCensusColumn(t, db, grants)
		disp := tableDisplay(schema, table)

		cases := []struct {
			name  string
			extra string
			want  string
		}{
			{"DELETE", "GRANT DELETE ON {{qtable}} TO {{role}}", "excess table " + disp + " DELETE"},
			{"TRUNCATE", "GRANT TRUNCATE ON {{qtable}} TO {{role}}", "excess table " + disp + " TRUNCATE"},
			{"non-census column INSERT", "GRANT INSERT (" + nonCensus + ") ON {{qtable}} TO {{role}}", "excess table " + disp + " INSERT"},
			{"non-census column UPDATE", "GRANT UPDATE (" + nonCensus + ") ON {{qtable}} TO {{role}}", "excess table " + disp + " UPDATE"},
			{"table-level INSERT", "GRANT INSERT ON {{qtable}} TO {{role}}", "excess table " + disp + " INSERT"},
			{"schema CREATE", "GRANT CREATE ON SCHEMA {{schema}} TO {{role}}", "excess schema " + schema + " CREATE"},
			{"CREATEDB", "ALTER ROLE {{role}} CREATEDB", "excess role rolcreatedb"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := excessRole(t, db, lane.prefix+"v", grants, schema, table, nonCensus, tc.extra)
				assertExcess(t, db, lane, r, tc.want)
			})
		}
		t.Run("table owner membership", func(t *testing.T) {
			assertOwnerExcess(t, db, lane, schema, table, disp)
		})
		t.Run("NOINHERIT group DELETE", func(t *testing.T) {
			r, _ := groupExcessRole(t, db, lane.prefix+"g", grants, schema, table, nonCensus, "GRANT DELETE ON {{qtable}} TO {{group}}")
			assertExcess(t, db, lane, r, "excess table "+disp+" DELETE")
		})
		t.Run("NOINHERIT group non-census UPDATE", func(t *testing.T) {
			r, _ := groupExcessRole(t, db, lane.prefix+"u", grants, schema, table, nonCensus, "GRANT UPDATE ({{column}}) ON {{qtable}} TO {{group}}")
			assertExcess(t, db, lane, r, "excess table "+disp+" UPDATE")
		})
		t.Run("census-only group compatible", func(t *testing.T) {
			group := createGroupRole(t, db)
			grantAllTo(t, db, group, grants)
			r := db.createLoginRole(t, lane.prefix+"c", grants)
			db.exec(t, "GRANT "+group+" TO "+r.name+" WITH INHERIT FALSE")
			assertCompatible(t, db, lane, r)
		})
	})
}

// assertOwnerExcess moves the census table to a fresh group role,
// grants that group to a documented-grants role, requires the owner
// excess, and restores the original owner.
func assertOwnerExcess(t *testing.T, db *retireLiveDB, lane readerProbeLane, schema, table, disp string) {
	t.Helper()
	grants := lane.grants()
	r := db.createLoginRole(t, lane.prefix+"o", grants)
	group := "own_" + liveHex(t, 5)
	var origOwner string
	if err := db.admin.QueryRow(db.ctx, `SELECT pg_get_userbyid(c.relowner) FROM pg_catalog.pg_class AS c JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND c.relname = $2`, schema, table).Scan(&origOwner); err != nil {
		t.Fatalf("read table owner: %v", err)
	}
	db.exec(t, "CREATE ROLE "+group+" NOLOGIN")
	defer func() {
		db.exec(t, "ALTER TABLE "+schema+"."+table+" OWNER TO "+origOwner)
		db.exec(t, "DROP ROLE IF EXISTS "+group)
	}()
	db.exec(t, "ALTER TABLE "+schema+"."+table+" OWNER TO "+group)
	db.exec(t, "GRANT "+group+" TO "+r.name)
	assertExcess(t, db, lane, r, "excess owner table "+disp)
}

// tableWithNonCensusColumn returns the first census table carrying
// a column no census INSERT or UPDATE row names, read from the live
// catalog: the writer-variant excess target. fact_records is fully
// censused for writes, so the search cannot assume the first table.
func tableWithNonCensusColumn(t *testing.T, db *retireLiveDB, grants []coreserve.AdminMutationGrant) (schema, table, column string) {
	t.Helper()
	seen := map[string]bool{}
	deleteCensus := map[string]bool{}
	for _, g := range grants {
		if g.Privilege == coreserve.AdminMutationPrivilegeDelete {
			deleteCensus[g.Schema+"."+g.Table] = true
		}
	}
	for _, g := range grants {
		if g.Kind != coreserve.AdminMutationObjectTable || seen[g.Schema+"."+g.Table] || deleteCensus[g.Schema+"."+g.Table] {
			continue
		}
		seen[g.Schema+"."+g.Table] = true
		censused := map[string]bool{}
		for _, cg := range grants {
			if cg.Kind == coreserve.AdminMutationObjectTable && cg.Schema == g.Schema && cg.Table == g.Table &&
				(cg.Privilege == coreserve.AdminMutationPrivilegeInsert || cg.Privilege == coreserve.AdminMutationPrivilegeUpdate) {
				for _, c := range cg.Columns {
					censused[c] = true
				}
			}
		}
		rows, err := db.admin.Query(db.ctx, `SELECT a.attname FROM pg_catalog.pg_attribute AS a JOIN pg_catalog.pg_class AS c ON c.oid = a.attrelid JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, g.Schema, g.Table)
		if err != nil {
			t.Fatalf("list columns: %v", err)
		}
		found := ""
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				t.Fatalf("scan column: %v", err)
			}
			if found == "" && !censused[name] {
				found = name
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatalf("list columns rows: %v", err)
		}
		if found != "" {
			return g.Schema, g.Table, found
		}
	}
	t.Fatal("no census table carries a non-census write column")
	return "", "", ""
}
