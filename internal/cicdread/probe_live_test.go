// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cicdread

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

const cicdProbeSchemaDDL = `
CREATE TABLE public.collector_instances (
	instance_id TEXT PRIMARY KEY,
	collector_kind TEXT NOT NULL,
	mode TEXT NOT NULL DEFAULT 'daemon',
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	configuration JSONB NOT NULL DEFAULT '{}'::jsonb,
	deactivated_at TIMESTAMPTZ NULL
);
CREATE TABLE public.content_files (
	repo_id TEXT NOT NULL,
	relative_path TEXT NOT NULL,
	commit_sha TEXT NULL,
	content TEXT NOT NULL,
	content_lower TEXT NULL,
	content_hash TEXT NOT NULL,
	line_count INTEGER NOT NULL,
	language TEXT NULL,
	artifact_type TEXT NULL,
	PRIMARY KEY (repo_id, relative_path)
);
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	scope_kind TEXT NOT NULL,
	source_key TEXT NOT NULL,
	active_generation_id TEXT NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	status TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE public.fact_records (
	fact_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	fact_kind TEXT NOT NULL,
	domain_family TEXT NOT NULL DEFAULT 'reducer_derived',
	schema_version TEXT NOT NULL DEFAULT '0.0.0',
	collector_kind TEXT NOT NULL DEFAULT 'ci_cd_run',
	observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.workflow_work_items (
	scope_id TEXT PRIMARY KEY,
	status TEXT NOT NULL
);
`

func liveHexToken(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(b)
}

func withLiveDBAndUser(t *testing.T, base, dbName, user, pass string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse base dsn: %v", err)
	}
	if dbName != "" {
		u.Path = "/" + dbName
	}
	if user != "" {
		u.User = url.UserPassword(user, pass)
	}
	q := u.Query()
	if q.Get("sslmode") == "" {
		q.Set("sslmode", "disable")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func assertSQLState42501(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: succeeded, want SQLSTATE 42501", label)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("%s: err = %v, want *pgconn.PgError code 42501", label, err)
	}
}

// TestCICDReadLive runs the live PostgreSQL 18 proof for
// internal/cicdread against one bootstrapped disposable scratch database.
func TestCICDReadLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: cicdread probe proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	serverPool, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(func() { _ = serverPool.Close() })

	scratchName := fmt.Sprintf("cicd_probe_%s", liveHexToken(t, 6))
	if _, err := serverPool.ExecContext(ctx, "CREATE DATABASE "+scratchName); err != nil {
		t.Fatalf("create scratch db: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer dropCancel()
		if _, err := serverPool.ExecContext(dropCtx, "DROP DATABASE IF EXISTS "+scratchName+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch db %s: %v", scratchName, err)
		}
	})

	scratchDSN := withLiveDBAndUser(t, base, scratchName, "", "")
	adminPool, err := sql.Open("pgx", scratchDSN)
	if err != nil {
		t.Fatalf("open scratch admin pool: %v", err)
	}
	t.Cleanup(func() { _ = adminPool.Close() })
	if _, err := adminPool.ExecContext(ctx, cicdProbeSchemaDDL); err != nil {
		t.Fatalf("seed cicd probe schema: %v", err)
	}
	if _, err := adminPool.ExecContext(ctx, cicdProbeReadModelDDL); err != nil {
		t.Fatalf("seed cicd read-model schema: %v", err)
	}

	role := "cicd_probe_role_" + liveHexToken(t, 5)
	pass := liveHexToken(t, 12)
	if _, err := adminPool.ExecContext(ctx, fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'", role, pass)); err != nil {
		t.Fatalf("create role: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dropCancel()
		for _, stmt := range []string{"DROP OWNED BY " + role, "DROP ROLE IF EXISTS " + role} {
			if _, err := adminPool.ExecContext(dropCtx, stmt); err != nil {
				t.Errorf("cleanup %s: %v", stmt, err)
			}
		}
	})
	for _, g := range Grants() {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("grant statement %+v: %v", g, err)
		}
		if _, err := adminPool.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}

	roleDSN := withLiveDBAndUser(t, scratchDSN, "", role, pass)
	cfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return roleDSN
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

	t.Run("compatible Open and least-privilege 42501 denials", func(t *testing.T) {
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictCompatible || len(rep.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible", rep, err)
		}
		var sp string
		if err := db.QueryRowContext(ctx, "SHOW search_path").Scan(&sp); err != nil || sp != "public" {
			t.Fatalf("search_path = %q (%v), want public", sp, err)
		}
		var dummy string
		assertSQLState42501(t, "content_files.content_lower", db.QueryRowContext(ctx, "SELECT content_lower FROM public.content_files LIMIT 1").Scan(&dummy))
		assertSQLState42501(t, "collector_instances.configuration", db.QueryRowContext(ctx, "SELECT configuration::text FROM public.collector_instances LIMIT 1").Scan(&dummy))
		assertSQLState42501(t, "fact_records.schema_version", db.QueryRowContext(ctx, "SELECT schema_version FROM public.fact_records LIMIT 1").Scan(&dummy))
		assertSQLState42501(t, "ingestion_scopes.source_key", db.QueryRowContext(ctx, "SELECT source_key FROM public.ingestion_scopes LIMIT 1").Scan(&dummy))
		assertSQLState42501(t, "scope_generations.created_at", db.QueryRowContext(ctx, "SELECT created_at::text FROM public.scope_generations LIMIT 1").Scan(&dummy))
		assertSQLState42501(t, "ungranted workflow_work_items", db.QueryRowContext(ctx, "SELECT status FROM public.workflow_work_items LIMIT 1").Scan(&dummy))
		// Migration 497 read models: the projected columns serve, and the
		// write-side bookkeeping columns stay refused.
		var n int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM public.cicd_runs_current WHERE repository_id <> '' AND run_id <> ''").Scan(&n); err != nil {
			t.Fatalf("SELECT granted cicd_runs_current columns: %v", err)
		}
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM public.cicd_deployments_current WHERE repository_id <> '' AND deployment_id <> ''").Scan(&n); err != nil {
			t.Fatalf("SELECT granted cicd_deployments_current columns: %v", err)
		}
		for _, table := range []string{"cicd_runs_current", "cicd_deployments_current"} {
			for _, col := range []string{"generation_id", "fencing_token", "updated_at"} {
				assertSQLState42501(t, table+"."+col, db.QueryRowContext(ctx, "SELECT "+col+"::text FROM public."+table+" LIMIT 1").Scan(&dummy))
			}
		}
		_, wErr := db.ExecContext(ctx, `INSERT INTO public.ingestion_scopes (scope_id, scope_kind, source_key) VALUES ('s','repository','k')`)
		assertSQLState42501(t, "INSERT ingestion_scopes", wErr)
	})

	t.Run("superuser and read-only refusals", func(t *testing.T) {
		suCfg, err := LoadConfig(func(k string) string {
			if k == DSNEnv {
				return scratchDSN
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		suDB, err := Open(suCfg, OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = suDB.Close() }()
		if err := suDB.PingContext(ctx); err == nil {
			t.Fatal("Open must refuse superuser connection")
		} else {
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonSuperuser {
				t.Fatalf("superuser err = %v, want ReasonSuperuser", err)
			}
		}

		roRole := "cicd_ro_" + liveHexToken(t, 5)
		roPass := liveHexToken(t, 12)
		if _, err := adminPool.ExecContext(ctx, fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'", roRole, roPass)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer dropCancel()
			if _, err := adminPool.ExecContext(dropCtx, "DROP ROLE IF EXISTS "+roRole); err != nil {
				t.Errorf("cleanup DROP ROLE %s: %v", roRole, err)
			}
		})
		if _, err := adminPool.ExecContext(ctx, fmt.Sprintf("ALTER ROLE %s SET default_transaction_read_only = on", roRole)); err != nil {
			t.Fatal(err)
		}
		roDSN := withLiveDBAndUser(t, scratchDSN, "", roRole, roPass)
		roCfg, _ := LoadConfig(func(k string) string {
			if k == DSNEnv {
				return roDSN
			}
			return ""
		})
		roDB, err := Open(roCfg, OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = roDB.Close() }()
		if err := roDB.PingContext(ctx); err == nil {
			t.Fatal("Open must refuse read-only session")
		} else {
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonReadOnly {
				t.Fatalf("read-only err = %v, want ReasonReadOnly", err)
			}
		}
	})

	t.Run("column necessity sweep on Probe", func(t *testing.T) {
		for _, g := range Grants() {
			if g.Table == "" {
				continue
			}
			for _, col := range g.Columns {
				revokeSQL := fmt.Sprintf(`REVOKE SELECT (%s) ON %s.%s FROM %s`, pgx.Identifier{col}.Sanitize(), pgx.Identifier{g.Schema}.Sanitize(), pgx.Identifier{g.Table}.Sanitize(), role)
				if _, err := adminPool.ExecContext(ctx, revokeSQL); err != nil {
					t.Fatalf("revoke %s.%s: %v", g.Table, col, err)
				}
				rep, err := Probe(ctx, db)
				if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != g.Table+"."+col {
					t.Fatalf("revoked %s.%s: Probe = (%+v, %v), want incompatible [%s.%s]", g.Table, col, rep, err, g.Table, col)
				}
				grantSQL := fmt.Sprintf(`GRANT SELECT (%s) ON %s.%s TO %s`, pgx.Identifier{col}.Sanitize(), pgx.Identifier{g.Schema}.Sanitize(), pgx.Identifier{g.Table}.Sanitize(), role)
				if _, err := adminPool.ExecContext(ctx, grantSQL); err != nil {
					t.Fatalf("re-grant %s.%s: %v", g.Table, col, err)
				}
			}
		}
	})

	t.Run("wrong jsonb payload type returns incompatible", func(t *testing.T) {
		if _, err := adminPool.ExecContext(ctx, `ALTER TABLE public.fact_records ALTER COLUMN payload DROP DEFAULT, ALTER COLUMN payload TYPE TEXT USING payload::text`); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != "fact_records.payload" {
			t.Fatalf("non-jsonb payload: Probe = (%+v, %v), want incompatible [fact_records.payload]", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, `ALTER TABLE public.fact_records ALTER COLUMN payload TYPE JSONB USING payload::jsonb, ALTER COLUMN payload SET DEFAULT '{}'::jsonb`); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("schema USAGE revoked returns closed incompatible without PG error", func(t *testing.T) {
		if _, err := adminPool.ExecContext(ctx, "REVOKE USAGE ON SCHEMA public FROM PUBLIC"); err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = adminPool.ExecContext(context.Background(), "GRANT USAGE ON SCHEMA public TO PUBLIC") }()
		if _, err := adminPool.ExecContext(ctx, "REVOKE USAGE ON SCHEMA public FROM "+role); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) == 0 || rep.Missing[0] != "schema public" {
			t.Fatalf("revoked USAGE: Probe = (%+v, %v), want incompatible starting with schema public", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, "GRANT USAGE ON SCHEMA public TO "+role); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("absent table and view masquerading as table", func(t *testing.T) {
		if _, err := adminPool.ExecContext(ctx, "DROP TABLE public.collector_instances"); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictAbsent || len(rep.Missing) != 1 || rep.Missing[0] != "table collector_instances" {
			t.Fatalf("dropped table: Probe = (%+v, %v), want absent [table collector_instances]", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, `CREATE VIEW public.collector_instances AS SELECT ''::text AS collector_kind, TRUE AS enabled, NULL::timestamptz AS deactivated_at`); err != nil {
			t.Fatal(err)
		}
		if _, err := adminPool.ExecContext(ctx, "GRANT SELECT ON public.collector_instances TO "+role); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != "table collector_instances" {
			t.Fatalf("view masquerading as table: Probe = (%+v, %v)", rep, err)
		}
	})
}
