// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

// TestSupplywriteProbeLive is the PG18 live proof of the dest-owned
// boot probe (eshu-hq/eshu#11944 Stage 2B): on one bootstrapped
// disposable scratch database, a role holding exactly Grants probes
// compatible, and every hardened arbiter shape (a legacy single-column
// (fact_id) unique index, an invalid index, a partial unique index, a
// DEFERRABLE unique constraint, and a missing arbiter) plus the
// domain_family grant legs (missing INSERT, missing SELECT, and excess
// UPDATE probe incompatible) name only the offending piece, while a
// reversed-order (fact_id, domain_family) unique index stays
// compatible. The DDL below is a faithful minimal stand-in for the
// migrated schema at the pinned parent: the five census tables with
// the Upsert's ON CONFLICT arbiters — the composite (domain_family,
// fact_id) primary key on fact_records and single-column primary keys
// on the other arbiter tables — and every census payload column
// pg_catalog.jsonb. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the database and the role are dropped on cleanup,
// so the proof leaks nothing.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const supplyProbeLiveDDL = `
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	scope_kind TEXT NOT NULL DEFAULT '',
	source_key TEXT NOT NULL DEFAULT '',
	source_system TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'active',
	active_generation_id TEXT NULL,
	parent_scope_id TEXT NULL,
	partition_key TEXT NOT NULL DEFAULT '',
	collector_kind TEXT NOT NULL DEFAULT 'unknown',
	observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	freshness_hint TEXT NOT NULL DEFAULT '',
	is_delta BOOLEAN NOT NULL DEFAULT FALSE,
	trigger_kind TEXT NOT NULL DEFAULT '',
	source_commit_sha TEXT NULL,
	activated_at TIMESTAMPTZ NULL,
	superseded_at TIMESTAMPTZ NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.fact_records (
	fact_id TEXT NOT NULL,
	scope_id TEXT NOT NULL DEFAULT '',
	generation_id TEXT NOT NULL DEFAULT '',
	fact_kind TEXT NOT NULL DEFAULT '',
	stable_fact_key TEXT NOT NULL DEFAULT '',
	schema_version TEXT NOT NULL DEFAULT '0.0.0',
	collector_kind TEXT NOT NULL DEFAULT 'unknown',
	domain_family TEXT NOT NULL DEFAULT 'supply_chain',
	fencing_token BIGINT NOT NULL DEFAULT 0,
	source_confidence TEXT NOT NULL DEFAULT 'unknown',
	source_system TEXT NOT NULL DEFAULT '',
	source_fact_key TEXT NOT NULL DEFAULT '',
	source_uri TEXT NULL,
	source_record_id TEXT NULL,
	observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	PRIMARY KEY (domain_family, fact_id)
);
CREATE TABLE public.fact_work_items (
	work_item_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL DEFAULT '',
	generation_id TEXT NOT NULL DEFAULT '',
	stage TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	domain TEXT NOT NULL DEFAULT '',
	failure_class TEXT NULL,
	failure_message TEXT NULL,
	failure_details JSONB NOT NULL DEFAULT '{}'::jsonb,
	attempt_count BIGINT NOT NULL DEFAULT 0,
	lease_owner TEXT NULL,
	claim_until TIMESTAMPTZ NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	visible_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	last_attempt_at TIMESTAMPTZ NULL,
	next_attempt_at TIMESTAMPTZ NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.projector_scope_claim_fences (
	scope_id TEXT PRIMARY KEY,
	fence BIGINT NOT NULL DEFAULT 0
);
`

// supplyProbeLiveDB is one bootstrapped scratch database with the
// census DDL applied and PUBLIC's schema privileges revoked, so
// every grant the probe role holds comes from the manifest.
type supplyProbeLiveDB struct {
	ctx   context.Context
	admin *sql.DB
	dsn   string
}

func supplyProbeHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(b)
}

func newSupplyProbeLiveDB(t *testing.T, base string) *supplyProbeLiveDB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse fixture DSN: %v", err)
	}
	server, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open fixture pool: %v", err)
	}
	defer func() { _ = server.Close() }()
	name := "supply_probe_" + supplyProbeHex(t, 6)
	if _, err := server.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer dropCancel()
		cleanup, err := sql.Open("pgx", base)
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer func() { _ = cleanup.Close() }()
		if _, err := cleanup.ExecContext(dropCtx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database %s: %v", name, err)
		}
	})
	u.Path = "/" + name
	admin, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open scratch admin pool: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	db := &supplyProbeLiveDB{ctx: ctx, admin: admin, dsn: u.String()}
	if _, err := admin.ExecContext(ctx, supplyProbeLiveDDL); err != nil {
		t.Fatalf("apply census DDL: %v", err)
	}
	if _, err := admin.ExecContext(ctx, `REVOKE ALL ON SCHEMA public FROM PUBLIC`); err != nil {
		t.Fatalf("revoke PUBLIC schema privileges: %v", err)
	}
	return db
}

// supplyProbeLiveRole creates a LOGIN NOSUPERUSER role holding exactly
// the rendered grant rows, dropped on cleanup.
func (db *supplyProbeLiveDB) supplyProbeLiveRole(t *testing.T, prefix string, grants ...string) (name, dsn string) {
	t.Helper()
	name = prefix + "_" + supplyProbeHex(t, 5)
	pass := supplyProbeHex(t, 12)
	if _, err := db.admin.ExecContext(db.ctx, fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'", name, pass)); err != nil {
		t.Fatalf("create role: %v", err)
	}
	t.Cleanup(func() {
		for _, stmt := range []string{"DROP OWNED BY " + name, "DROP ROLE IF EXISTS " + name} {
			if _, err := db.admin.ExecContext(context.Background(), stmt); err != nil {
				t.Errorf("cleanup %s: %v", stmt, err)
			}
		}
	})
	for _, stmt := range grants {
		if _, err := db.admin.ExecContext(db.ctx, stmt); err != nil {
			t.Fatalf("exec %.60q: %v", stmt, err)
		}
	}
	u, err := url.Parse(db.dsn)
	if err != nil {
		t.Fatalf("parse scratch DSN: %v", err)
	}
	u.User = url.UserPassword(name, pass)
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return name, u.String()
}

func (db *supplyProbeLiveDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := db.admin.ExecContext(db.ctx, query, args...); err != nil {
		t.Fatalf("exec %.60q: %v", query, err)
	}
}

// supplyProbeRender renders one single-column manifest row for the
// named role, for the revoke/re-grant legs.
func supplyProbeRender(t *testing.T, role, table string, priv coreserve.AdminMutationPrivilege, column string) string {
	t.Helper()
	stmt, err := coreserve.AdminMutationGrant{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    "public",
		Table:     table,
		Privilege: priv,
		Columns:   []string{column},
	}.Statement(role)
	if err != nil {
		t.Fatalf("render grant: %v", err)
	}
	return stmt
}

func TestSupplywriteProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supplywrite probe proof needs a live database")
	}
	db := newSupplyProbeLiveDB(t, base)
	role, roleDSN := db.supplyProbeLiveRole(t, "supw")
	for _, g := range Grants() {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		db.exec(t, stmt)
	}
	roleDB, err := sql.Open("pgx", roleDSN)
	if err != nil {
		t.Fatalf("open probe role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })

	probe := func() Report {
		t.Helper()
		report, err := Probe(context.Background(), roleDB)
		if err != nil {
			t.Fatalf("Probe error: %v", err)
		}
		return report
	}
	wantMissing := func(report Report, want ...string) {
		t.Helper()
		slices.Sort(want)
		if report.Verdict == VerdictCompatible || !slices.Equal(report.Missing, want) {
			t.Fatalf("Probe = (%s, %v), want incompatible naming %v", report.Verdict, report.Missing, want)
		}
	}

	t.Run("compatible", func(t *testing.T) {
		report := probe()
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%s, %v), want compatible with nothing missing", report.Verdict, report.Missing)
		}
	})

	// restoreFactRecordsArbiter drops any experimental arbiter object a
	// leg built and re-adds the fact_records primary key when it is
	// missing. Every statement is a no-op when there is nothing to
	// restore, so registering it with t.Cleanup before the leg
	// mutates keeps a failed leg from cascading into later legs.
	restoreFactRecordsArbiter := func(t *testing.T) {
		t.Helper()
		t.Cleanup(func() {
			db.exec(t, `DROP INDEX IF EXISTS public.fact_records_composite_key`)
			db.exec(t, `DROP INDEX IF EXISTS public.fact_records_legacy_fact_id_key`)
			db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT IF EXISTS fact_records_composite_deferrable`)
			db.exec(t, `DO $$ BEGIN
				IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint WHERE conname = 'fact_records_pkey' AND conrelid = 'public.fact_records'::regclass) THEN
					ALTER TABLE public.fact_records ADD PRIMARY KEY (domain_family, fact_id);
				END IF;
			END $$`)
		})
	}

	t.Run("missing INSERT domain_family", func(t *testing.T) {
		db.exec(t, `REVOKE INSERT (domain_family) ON TABLE "public"."fact_records" FROM "`+role+`"`)
		t.Cleanup(func() {
			db.exec(t, supplyProbeRender(t, role, "fact_records", coreserve.AdminMutationPrivilegeInsert, "domain_family"))
		})
		wantMissing(probe(), "fact_records.domain_family INSERT")
	})

	// Stage 2B PR4c (eshu-hq/eshu#11944, #12927): ON CONFLICT
	// (domain_family, fact_id) demands SELECT (domain_family), so
	// revoking it must fail closed with fact_records.domain_family SELECT.
	t.Run("missing SELECT domain_family", func(t *testing.T) {
		db.exec(t, `REVOKE SELECT (domain_family) ON TABLE "public"."fact_records" FROM "`+role+`"`)
		t.Cleanup(func() {
			db.exec(t, supplyProbeRender(t, role, "fact_records", coreserve.AdminMutationPrivilegeSelect, "domain_family"))
		})
		wantMissing(probe(), "fact_records.domain_family SELECT")
	})

	t.Run("excess UPDATE domain_family", func(t *testing.T) {
		db.exec(t, `GRANT UPDATE (domain_family) ON TABLE "public"."fact_records" TO "`+role+`"`)
		t.Cleanup(func() {
			db.exec(t, `REVOKE UPDATE (domain_family) ON TABLE "public"."fact_records" FROM "`+role+`"`)
		})
		wantMissing(probe(), "excess table fact_records UPDATE")
	})

	t.Run("legacy single-column arbiter rejected", func(t *testing.T) {
		restoreFactRecordsArbiter(t)
		db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`)
		db.exec(t, `CREATE UNIQUE INDEX fact_records_legacy_fact_id_key ON public.fact_records (fact_id)`)
		wantMissing(probe(), "table fact_records")
	})

	t.Run("reversed composite arbiter accepted", func(t *testing.T) {
		restoreFactRecordsArbiter(t)
		t.Cleanup(func() {
			db.exec(t, `DELETE FROM public.fact_records WHERE fact_id = 'rev-arbiter-probe'`)
		})
		db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`)
		db.exec(t, `CREATE UNIQUE INDEX fact_records_composite_key ON public.fact_records (fact_id, domain_family)`)
		report := probe()
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("reversed composite arbiter Probe = (%s, %v), want compatible", report.Verdict, report.Missing)
		}
		// Prove live against PG18 that ON CONFLICT (domain_family, fact_id)
		// arbiter inference accepts the reversed-order unique index without 42P10.
		const upsertStmt = `INSERT INTO public.fact_records (domain_family, fact_id) VALUES ('supply_chain', 'rev-arbiter-probe') ON CONFLICT (domain_family, fact_id) DO NOTHING`
		for attempt := range 2 {
			if _, err := roleDB.ExecContext(context.Background(), upsertStmt); err != nil {
				t.Fatalf("attempt %d ON CONFLICT (domain_family, fact_id) against reversed (fact_id, domain_family) index failed: %v", attempt+1, err)
			}
		}
	})

	t.Run("invalid arbiter index", func(t *testing.T) {
		restoreFactRecordsArbiter(t)
		db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`)
		db.exec(t, `CREATE UNIQUE INDEX fact_records_composite_key ON public.fact_records (domain_family, fact_id)`)
		// A failed CONCURRENTLY build leaves exactly this behind;
		// only a superuser may flip the catalog flag, and this
		// fixture's admin pool is one.
		db.exec(t, `UPDATE pg_catalog.pg_index SET indisvalid = false WHERE indexrelid = 'public.fact_records_composite_key'::regclass`)
		wantMissing(probe(), "table fact_records")
	})

	t.Run("partial arbiter index", func(t *testing.T) {
		restoreFactRecordsArbiter(t)
		db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`)
		db.exec(t, `CREATE UNIQUE INDEX fact_records_composite_key ON public.fact_records (domain_family, fact_id) WHERE is_tombstone = FALSE`)
		wantMissing(probe(), "table fact_records")
	})

	t.Run("deferrable arbiter constraint", func(t *testing.T) {
		restoreFactRecordsArbiter(t)
		db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`)
		db.exec(t, `ALTER TABLE public.fact_records ADD CONSTRAINT fact_records_composite_deferrable UNIQUE (domain_family, fact_id) DEFERRABLE INITIALLY DEFERRED`)
		wantMissing(probe(), "table fact_records")
	})

	t.Run("missing arbiter", func(t *testing.T) {
		restoreFactRecordsArbiter(t)
		db.exec(t, `ALTER TABLE public.fact_records DROP CONSTRAINT fact_records_pkey`)
		wantMissing(probe(), "table fact_records")
	})

	t.Run("whole after sweep", func(t *testing.T) {
		report := probe()
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("after the sweep Probe = (%s, %v), want compatible (a grant or the arbiter was not restored)", report.Verdict, report.Missing)
		}
	})
}
