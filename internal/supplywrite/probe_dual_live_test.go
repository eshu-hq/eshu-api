// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// The Stage 2B dual-mode live proof: Probe runs its real query
// against a disposable PostgreSQL 18 cluster carrying a minimal
// census schema (the five census tables with exactly their census
// columns, payload as pg_catalog.jsonb, the four ON CONFLICT
// arbiters) and a role holding exactly Grants. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway database and
// skips without one, exactly like the lane's live proof in
// cmd/eshu-api. Table and column names are census constants, never
// caller input; the role password is test-only.

// dualLivePassword is a test-only password for the scratch role on
// the throwaway database. It never leaves this test.
const dualLivePassword = "dual-probe-live-pw"

// dualLiveTables carries the five census tables with exactly their
// census columns (payload as pg_catalog.jsonb, everything else
// TEXT; foreign keys omitted so creation order never matters) and
// the four ON CONFLICT arbiters as primary keys.
const dualLiveTables = `
CREATE TABLE public.fact_records (
    collector_kind TEXT, fact_id TEXT PRIMARY KEY, fact_kind TEXT,
    fencing_token TEXT, generation_id TEXT, ingested_at TEXT,
    is_tombstone TEXT, observed_at TEXT, payload JSONB NOT NULL,
    schema_version TEXT, scope_id TEXT, source_confidence TEXT,
    source_fact_key TEXT, source_record_id TEXT, source_system TEXT,
    source_uri TEXT, stable_fact_key TEXT
);
CREATE TABLE public.fact_work_items (
    attempt_count TEXT, claim_until TEXT, created_at TEXT, domain TEXT,
    failure_class TEXT, failure_details TEXT, failure_message TEXT,
    generation_id TEXT, last_attempt_at TEXT, lease_owner TEXT,
    next_attempt_at TEXT, payload JSONB NOT NULL, scope_id TEXT,
    stage TEXT, status TEXT, updated_at TEXT, visible_at TEXT,
    work_item_id TEXT PRIMARY KEY
);
CREATE TABLE public.ingestion_scopes (
    active_generation_id TEXT, collector_kind TEXT, ingested_at TEXT,
    observed_at TEXT, parent_scope_id TEXT, partition_key TEXT,
    payload JSONB NOT NULL, scope_id TEXT PRIMARY KEY, scope_kind TEXT,
    source_key TEXT, source_system TEXT, status TEXT
);
CREATE TABLE public.projector_scope_claim_fences (
    fence TEXT, scope_id TEXT PRIMARY KEY
);
CREATE TABLE public.scope_generations (
    activated_at TEXT, freshness_hint TEXT, generation_id TEXT PRIMARY KEY,
    ingested_at TEXT, is_delta TEXT, observed_at TEXT,
    payload JSONB NOT NULL, scope_id TEXT, source_commit_sha TEXT,
    status TEXT, superseded_at TEXT, trigger_kind TEXT
);
`

// dualPartitionedFactRecords rebuilds fact_records as a
// 507-style PARTITION BY LIST (domain_family) parent with the
// composite PRIMARY KEY (domain_family, fact_id) and eight leaf
// partitions. Grants are re-issued after the rebuild, exactly as a
// migration-then-provisioning would.
const dualPartitionedFactRecords = `
CREATE TABLE public.fact_records (
    collector_kind TEXT, domain_family TEXT NOT NULL, fact_id TEXT NOT NULL,
    fact_kind TEXT, fencing_token TEXT, generation_id TEXT, ingested_at TEXT,
    is_tombstone TEXT, observed_at TEXT, payload JSONB NOT NULL,
    schema_version TEXT, scope_id TEXT, source_confidence TEXT,
    source_fact_key TEXT, source_record_id TEXT, source_system TEXT,
    source_uri TEXT, stable_fact_key TEXT,
    PRIMARY KEY (domain_family, fact_id)
) PARTITION BY LIST (domain_family);
CREATE TABLE public.fact_records_p0 PARTITION OF public.fact_records FOR VALUES IN ('d0');
CREATE TABLE public.fact_records_p1 PARTITION OF public.fact_records FOR VALUES IN ('d1');
CREATE TABLE public.fact_records_p2 PARTITION OF public.fact_records FOR VALUES IN ('d2');
CREATE TABLE public.fact_records_p3 PARTITION OF public.fact_records FOR VALUES IN ('d3');
CREATE TABLE public.fact_records_p4 PARTITION OF public.fact_records FOR VALUES IN ('d4');
CREATE TABLE public.fact_records_p5 PARTITION OF public.fact_records FOR VALUES IN ('d5');
CREATE TABLE public.fact_records_p6 PARTITION OF public.fact_records FOR VALUES IN ('d6');
CREATE TABLE public.fact_records_p7 PARTITION OF public.fact_records FOR VALUES IN ('d7');
`

func dualLiveExec(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, stmt := range stmts {
		for _, q := range strings.Split(stmt, ";") {
			if strings.TrimSpace(q) == "" {
				continue
			}
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("exec %q: %v", strings.TrimSpace(q), err)
			}
		}
	}
}

// dualLiveGrant issues exactly Grants to role: USAGE on the census
// schema and each column triple with its own privilege keyword.
// Nothing else is granted, so DELETE, TRUNCATE, non-census writes,
// schema CREATE, and predefined roles stay unheld and the proof
// starts from a compatible verdict.
func dualLiveGrant(t *testing.T, owner *sql.DB, role string) {
	t.Helper()
	for _, g := range Grants() {
		var stmt string
		if g.Table == "" {
			stmt = fmt.Sprintf("GRANT %s ON SCHEMA %s TO %s", g.Privilege, g.Schema, role)
		} else {
			quoted := make([]string, 0, len(g.Columns))
			for _, c := range g.Columns {
				quoted = append(quoted, `"`+c+`"`)
			}
			stmt = fmt.Sprintf("GRANT %s (%s) ON %s.%s TO %s", g.Privilege, strings.Join(quoted, ", "), g.Schema, g.Table, role)
		}
		if _, err := owner.Exec(stmt); err != nil {
			t.Fatalf("grant %q: %v", stmt, err)
		}
	}
}

// dualLiveDB creates an isolated scratch database and unique
// least-privilege role on the throwaway cluster, returning the
// scratch owner pool, the role pool, and the role name. LIFO
// t.Cleanup drops the scratch database WITH (FORCE) and the role so
// the shared fixture database is never mutated and nothing leaks.
func dualLiveDB(t *testing.T, admin *sql.DB, base string) (*sql.DB, *sql.DB, string) {
	t.Helper()
	suffix := fmt.Sprintf("%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	dbName := "supplywrite_dual_" + suffix
	roleName := "supplywrite_dual_role_" + suffix
	dualLiveExec(t, admin,
		`CREATE DATABASE `+dbName,
		`CREATE ROLE `+roleName+` LOGIN PASSWORD '`+dualLivePassword+`'`,
		`GRANT CONNECT ON DATABASE `+dbName+` TO `+roleName,
	)
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP DATABASE IF EXISTS ` + dbName + ` WITH (FORCE)`)
		_, _ = admin.Exec(`DROP ROLE IF EXISTS ` + roleName)
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse live DSN: %v", err)
	}
	u.Path = "/" + dbName
	scratchOwner, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open scratch owner pool: %v", err)
	}
	t.Cleanup(func() { _ = scratchOwner.Close() })

	dualLiveExec(t, scratchOwner,
		`GRANT USAGE ON SCHEMA public TO `+roleName,
		dualLiveTables,
	)
	dualLiveGrant(t, scratchOwner, roleName)

	uRole := *u
	uRole.User = url.UserPassword(roleName, dualLivePassword)
	roleDB, err := sql.Open("pgx", uRole.String())
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	return scratchOwner, roleDB, roleName
}

func dualLiveProbe(t *testing.T, roleDB *sql.DB) Report {
	t.Helper()
	report, err := Probe(context.Background(), roleDB)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	return report
}

// TestProbeDualModeLive is the Stage 2B live proof for the
// dual-mode fact_records arbiter on PostgreSQL 18: the legacy
// single-column (fact_id) table, the 506-style table carrying both
// PRIMARY KEY (fact_id) and UNIQUE (domain_family, fact_id), and
// the 507-style PARTITION BY LIST (domain_family) parent all probe
// compatible, while a reversed (fact_id, domain_family) arbiter, a
// partial composite index, and a dropped arbiter all probe
// incompatible naming table fact_records.
func TestProbeDualModeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the dual-mode arbiter proof needs a live PostgreSQL 18 database")
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var versionNum int
	if err := admin.QueryRow(`SELECT current_setting('server_version_num')::int`).Scan(&versionNum); err != nil {
		t.Fatalf("server version: %v", err)
	}
	if versionNum < 180000 {
		t.Skipf("server_version_num = %d: the dual-mode proof needs PostgreSQL 18+", versionNum)
	}
	owner, roleDB, roleName := dualLiveDB(t, admin, base)

	t.Run("legacy single-column arbiter probes compatible", func(t *testing.T) {
		report := dualLiveProbe(t, roleDB)
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%v, %v), want compatible with nothing missing", report.Verdict, report.Missing)
		}
	})

	t.Run("506-style composite alongside legacy probes compatible", func(t *testing.T) {
		dualLiveExec(t, owner,
			`ALTER TABLE public.fact_records ADD COLUMN domain_family TEXT`,
			`ALTER TABLE public.fact_records ADD CONSTRAINT fact_records_domain_family_fact_id_key UNIQUE (domain_family, fact_id)`,
		)
		report := dualLiveProbe(t, roleDB)
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%v, %v), want compatible with the composite alongside the legacy arbiter", report.Verdict, report.Missing)
		}
	})

	t.Run("507-style partitioned parent probes compatible", func(t *testing.T) {
		dualLiveExec(t, owner,
			`DROP TABLE public.fact_records`,
			dualPartitionedFactRecords,
		)
		dualLiveGrant(t, owner, roleName)
		var relkind string
		if err := owner.QueryRow(`SELECT relkind FROM pg_catalog.pg_class WHERE relnamespace = 'public'::regnamespace AND relname = 'fact_records'`).Scan(&relkind); err != nil {
			t.Fatalf("fact_records relkind: %v", err)
		}
		if relkind != "p" {
			t.Fatalf("relkind = %q, want the partitioned parent 'p'", relkind)
		}
		var indrelid string
		if err := owner.QueryRow(`SELECT c.relname FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid = i.indrelid WHERE i.indisunique AND i.indnkeyatts = 2 AND c.relnamespace = 'public'::regnamespace AND c.relname = 'fact_records'`).Scan(&indrelid); err != nil {
			t.Fatalf("composite arbiter on the parent: %v", err)
		}
		report := dualLiveProbe(t, roleDB)
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%v, %v), want compatible on the partitioned parent", report.Verdict, report.Missing)
		}
	})

	t.Run("reversed arbiter order probes incompatible", func(t *testing.T) {
		dualLiveExec(t, owner,
			`ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`,
			`ALTER TABLE public.fact_records ADD CONSTRAINT fact_records_reversed_key UNIQUE (fact_id, domain_family)`,
		)
		report := dualLiveProbe(t, roleDB)
		if report.Verdict != VerdictIncompatible {
			t.Fatalf("Probe = (%v, %v), want incompatible for the reversed arbiter", report.Verdict, report.Missing)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table fact_records" {
			t.Fatalf("Missing = %v, want only the mis-shaped table named once", report.Missing)
		}
	})

	t.Run("partial composite index probes incompatible", func(t *testing.T) {
		dualLiveExec(t, owner,
			`ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_reversed_key`,
			`CREATE UNIQUE INDEX fact_records_partial_arbiter ON public.fact_records (domain_family, fact_id) WHERE fact_id <> ''`,
		)
		report := dualLiveProbe(t, roleDB)
		if report.Verdict != VerdictIncompatible {
			t.Fatalf("Probe = (%v, %v), want incompatible for the partial arbiter", report.Verdict, report.Missing)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table fact_records" {
			t.Fatalf("Missing = %v, want only the mis-shaped table named once", report.Missing)
		}
	})

	t.Run("dropped arbiter probes incompatible", func(t *testing.T) {
		dualLiveExec(t, owner, `DROP INDEX public.fact_records_partial_arbiter`)
		report := dualLiveProbe(t, roleDB)
		if report.Verdict != VerdictIncompatible {
			t.Fatalf("Probe = (%v, %v), want incompatible for the missing arbiter", report.Verdict, report.Missing)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table fact_records" {
			t.Fatalf("Missing = %v, want only the arbiter-less table named once", report.Missing)
		}
	})
}
