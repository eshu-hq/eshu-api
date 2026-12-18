// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packageregistryread

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// TestPackageRegistryReadProbeLive proves the package-registry reader
// pool, least-privilege Grants manifest, and Probe SQL against a real
// PostgreSQL 18 server. It runs in the live-postgres CI lane and skips
// cleanly when ESHU_TEST_PG_DSN is unset.
func TestPackageRegistryReadProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: package registry reader live probe needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(admin.Close)

	scratch := fmt.Sprintf("pkgreg_probe_live_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer dropCancel()
		if _, err := admin.Exec(dropCtx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database %s: %v", scratch, err)
		}
	})

	scratchDSN := liveWithDatabase(t, base, scratch)
	scratchPool, err := pgxpool.New(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	t.Cleanup(scratchPool.Close)

	seedLiveProbeSchema(ctx, t, scratchPool)

	manifest := Grants()
	role, pass := createLiveReaderRole(ctx, t, scratchPool, "pkgreg_live_ok", manifest)
	roleDSN := liveWithUser(t, scratchDSN, role, pass)
	readerDB := openLiveReaderPool(t, roleDSN)

	t.Run("least-privilege manifest probes compatible and Open succeeds", func(t *testing.T) {
		var user, searchPath string
		var inRecovery bool
		if err := readerDB.QueryRowContext(ctx, `SELECT current_user, current_setting('search_path'), pg_is_in_recovery()`).Scan(&user, &searchPath, &inRecovery); err != nil {
			t.Fatalf("identity query through Open pool: %v", err)
		}
		if user != role || searchPath != "public" || inRecovery {
			t.Fatalf("session = (user=%q search_path=%q in_recovery=%v), want (%q, public, false)", user, searchPath, inRecovery, role)
		}

		report, err := Probe(ctx, readerDB)
		if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible with nothing missing", report, err)
		}

		for _, denied := range []string{
			`SELECT source_key FROM public.ingestion_scopes`,
			`SELECT stable_fact_key FROM public.fact_records`,
			`SELECT configuration FROM public.collector_instances`,
			`SELECT trigger_kind FROM public.scope_generations`,
			`INSERT INTO public.collector_instances (instance_id, collector_kind, mode, enabled, last_observed_at, created_at, updated_at) VALUES ('x','package_registry','poll',true,now(),now(),now())`,
			`CREATE TABLE public.pkgreg_probe_write_denied (i int)`,
		} {
			var pgErr *pgconn.PgError
			_, err := readerDB.ExecContext(ctx, denied)
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Errorf("ungranted statement %q = %v, want SQLSTATE 42501", denied, err)
			}
		}
	})

	t.Run("column necessity sweep revokes every census column", func(t *testing.T) {
		sweptCols := 0
		for _, g := range manifest {
			if g.Kind != coreserve.AdminMutationObjectTable {
				continue
			}
			for _, col := range g.Columns {
				sweptCols++
				want := g.Table + "." + col
				liveExec(ctx, t, scratchPool, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE public.%q FROM %q`, col, g.Table, role))
				report, err := Probe(ctx, readerDB)
				liveExec(ctx, t, scratchPool, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE public.%q TO %q`, col, g.Table, role))
				if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{want}) {
					t.Errorf("revoked %s: Probe = (%+v, %v), want incompatible missing [%s]", want, report, err, want)
				}
			}
		}
		if sweptCols != 18 {
			t.Fatalf("swept %d census columns, want 18", sweptCols)
		}

		// Explicitly verify the #248 additive columns: a role holding only
		// the pre-#248 vehicle manifest must probe incompatible naming both.
		liveExec(ctx, t, scratchPool, fmt.Sprintf(`REVOKE SELECT ("payload", "scope_kind") ON TABLE public.ingestion_scopes FROM %q`, role))
		report, err := Probe(ctx, readerDB)
		liveExec(ctx, t, scratchPool, fmt.Sprintf(`GRANT SELECT ("payload", "scope_kind") ON TABLE public.ingestion_scopes TO %q`, role))
		wantVehicleMissing := []string{"ingestion_scopes.payload", "ingestion_scopes.scope_kind"}
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, wantVehicleMissing) {
			t.Errorf("pre-#248 manifest: Probe = (%+v, %v), want incompatible missing %v", report, err, wantVehicleMissing)
		}

		// Revoking schema USAGE must also probe incompatible naming schema public.
		liveExec(ctx, t, scratchPool, fmt.Sprintf(`REVOKE USAGE ON SCHEMA public FROM %q`, role))
		report, err = Probe(ctx, readerDB)
		liveExec(ctx, t, scratchPool, fmt.Sprintf(`GRANT USAGE ON SCHEMA public TO %q`, role))
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"schema public"}) {
			t.Errorf("revoked schema USAGE: Probe = (%+v, %v), want incompatible missing [schema public]", report, err)
		}

		report, err = Probe(ctx, readerDB)
		if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("after restoring grants: Probe = (%+v, %v), want compatible", report, err)
		}
	})

	t.Run("superuser and read-only sessions are refused by Open", func(t *testing.T) {
		suDB := openLiveReaderPool(t, scratchDSN)
		_, err := suDB.Conn(ctx)
		if !errors.Is(err, adminwrite.ErrSuperuser) {
			t.Fatalf("superuser connect err = %v, want adminwrite.ErrSuperuser", err)
		}
		var ce *ConnectError
		if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonSuperuser {
			t.Fatalf("superuser ConnectError = %+v, want reason=%s", ce, adminwrite.ReasonSuperuser)
		}

		roRole, roPass := createLiveReaderRole(ctx, t, scratchPool, "pkgreg_live_ro", manifest)
		liveExec(ctx, t, scratchPool, fmt.Sprintf(`ALTER ROLE %q SET default_transaction_read_only = on`, roRole))
		roDB := openLiveReaderPool(t, liveWithUser(t, scratchDSN, roRole, roPass))
		_, err = roDB.Conn(ctx)
		if !errors.Is(err, adminwrite.ErrReadOnly) {
			t.Fatalf("read-only connect err = %v, want adminwrite.ErrReadOnly", err)
		}
		ce = nil
		if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonReadOnly {
			t.Fatalf("read-only ConnectError = %+v, want reason=%s", ce, adminwrite.ReasonReadOnly)
		}
	})

	t.Run("fact_records payload jsonb type check rejects text and public.jsonb domain", func(t *testing.T) {
		liveExec(ctx, t, scratchPool, `ALTER TABLE public.fact_records ALTER COLUMN payload TYPE text USING payload::text`)
		defer liveExec(ctx, t, scratchPool, `ALTER TABLE public.fact_records ALTER COLUMN payload TYPE pg_catalog.jsonb USING payload::pg_catalog.jsonb`)

		report, err := Probe(ctx, readerDB)
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
			t.Fatalf("text payload: Probe = (%+v, %v), want incompatible missing [fact_records.payload]", report, err)
		}

		liveExec(ctx, t, scratchPool, `CREATE DOMAIN public.jsonb AS text`)
		defer liveExec(ctx, t, scratchPool, `DROP DOMAIN public.jsonb`)
		liveExec(ctx, t, scratchPool, `ALTER TABLE public.fact_records ALTER COLUMN payload TYPE public.jsonb USING payload::text`)
		defer liveExec(ctx, t, scratchPool, `ALTER TABLE public.fact_records ALTER COLUMN payload TYPE text USING payload::text`)

		report, err = Probe(ctx, readerDB)
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
			t.Fatalf("public.jsonb domain payload: Probe = (%+v, %v), want incompatible missing [fact_records.payload]", report, err)
		}
	})

	t.Run("same-named view in place of census table probes incompatible", func(t *testing.T) {
		liveExec(ctx, t, scratchPool, `ALTER TABLE public.collector_instances RENAME TO collector_instances_base`)
		liveExec(ctx, t, scratchPool, `CREATE VIEW public.collector_instances AS SELECT * FROM public.collector_instances_base`)
		liveExec(ctx, t, scratchPool, fmt.Sprintf(`GRANT SELECT (collector_kind, deactivated_at, enabled) ON public.collector_instances TO %q`, role))
		defer func() {
			liveExec(ctx, t, scratchPool, `DROP VIEW public.collector_instances`)
			liveExec(ctx, t, scratchPool, `ALTER TABLE public.collector_instances_base RENAME TO collector_instances`)
		}()

		report, err := Probe(ctx, readerDB)
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"table collector_instances"}) {
			t.Fatalf("same-named view: Probe = (%+v, %v), want incompatible missing [table collector_instances]", report, err)
		}
	})

	t.Run("missing census table probes absent", func(t *testing.T) {
		liveExec(ctx, t, scratchPool, `ALTER TABLE public.scope_generations RENAME TO scope_generations_absent`)
		defer liveExec(ctx, t, scratchPool, `ALTER TABLE public.scope_generations_absent RENAME TO scope_generations`)

		report, err := Probe(ctx, readerDB)
		if err != nil || report.Verdict != VerdictAbsent || !slices.Equal(report.Missing, []string{"table scope_generations"}) {
			t.Fatalf("missing table: Probe = (%+v, %v), want absent missing [table scope_generations]", report, err)
		}
	})
}

func seedLiveProbeSchema(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ddl := `
REVOKE ALL ON SCHEMA public FROM PUBLIC;

CREATE TABLE public.ingestion_scopes (
    scope_id TEXT PRIMARY KEY,
    scope_kind TEXT NOT NULL,
    source_key TEXT NOT NULL,
    active_generation_id TEXT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE public.scope_generations (
    generation_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL REFERENCES public.ingestion_scopes(scope_id) ON DELETE CASCADE,
    trigger_kind TEXT NOT NULL,
    status TEXT NOT NULL
);

CREATE TABLE public.fact_records (
    fact_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL REFERENCES public.ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES public.scope_generations(generation_id) ON DELETE CASCADE,
    fact_kind TEXT NOT NULL,
    domain_family TEXT NOT NULL DEFAULT 'reducer_derived',
    stable_fact_key TEXT NOT NULL,
    schema_version TEXT NOT NULL DEFAULT '1.0.0',
    is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE public.collector_instances (
    instance_id TEXT PRIMARY KEY,
    collector_kind TEXT NOT NULL,
    mode TEXT NOT NULL,
    enabled BOOLEAN NOT NULL,
    configuration JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_observed_at TIMESTAMPTZ NOT NULL,
    deactivated_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);`
	liveExec(ctx, t, pool, ddl)
}

func createLiveReaderRole(ctx context.Context, t *testing.T, pool *pgxpool.Pool, prefix string, grantRows []coreserve.AdminMutationGrant) (string, string) {
	t.Helper()
	role := fmt.Sprintf("%s_%d_%d", prefix, os.Getpid(), time.Now().UTC().UnixNano())
	pass := "pkgreg_live_pw"
	liveExec(ctx, t, pool, fmt.Sprintf(`CREATE ROLE %q LOGIN NOSUPERUSER PASSWORD '%s'`, role, pass))
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, stmt := range []string{
			fmt.Sprintf(`REVOKE ALL ON ALL TABLES IN SCHEMA public FROM %q`, role),
			fmt.Sprintf(`REVOKE ALL ON SCHEMA public FROM %q`, role),
			fmt.Sprintf(`DROP ROLE IF EXISTS %q`, role),
		} {
			if _, err := pool.Exec(cleanCtx, stmt); err != nil {
				t.Errorf("role cleanup %s: %v", stmt, err)
			}
		}
	})
	for _, g := range grantRows {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("grant Statement(%+v): %v", g, err)
		}
		liveExec(ctx, t, pool, stmt)
	}
	return role, pass
}

func openLiveReaderPool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(func(key string) string {
		if key == DSNEnv {
			return dsn
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	db, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func liveExec(ctx context.Context, t *testing.T, pool *pgxpool.Pool, query string) {
	t.Helper()
	if _, err := pool.Exec(ctx, query); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func liveWithDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("fixture DSN is not a URL DSN: %v", err)
	}
	u.Path = "/" + database
	return u.String()
}

func liveWithUser(t *testing.T, dsn, user, pass string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	u.User = url.UserPassword(user, pass)
	return u.String()
}
