// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package correlationsread

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

const corrSQLStateDenied = "42501"

type corrLiveDB struct {
	ctx   context.Context
	base  *url.URL
	name  string
	admin *pgxpool.Pool
}

type corrLiveRole struct {
	name, password string
}

func corrLiveHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func newCorrLiveDB(t *testing.T, baseDSN string) *corrLiveDB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	base, err := url.Parse(baseDSN)
	if err != nil || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		t.Fatalf("fixture DSN is not a URL DSN: %v", err)
	}
	server, err := pgx.Connect(ctx, baseDSN)
	if err != nil {
		t.Fatalf("connect fixture: %v", err)
	}
	defer func() { _ = server.Close(ctx) }()
	name := "corr_probe_live_" + corrLiveHex(t, 6)
	if _, err := server.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), baseDSN)
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database: %v", err)
		}
	})
	db := &corrLiveDB{ctx: ctx, base: base, name: name}
	admin, err := pgxpool.New(ctx, db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	t.Cleanup(admin.Close)
	db.admin = admin
	db.exec(t, `REVOKE ALL ON SCHEMA public FROM PUBLIC`)
	db.exec(t, `
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	active_generation_id TEXT NULL
);
CREATE TABLE public.scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	status TEXT NOT NULL
);
CREATE TABLE public.fact_records (
	fact_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	fact_kind TEXT NOT NULL,
	domain_family TEXT NOT NULL DEFAULT 'reducer_derived',
	is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.kubernetes_live_objects_current (
	cluster_id TEXT NOT NULL,
	object_id TEXT NOT NULL,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL DEFAULT '',
	namespace TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT '',
	api_version TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	uid TEXT NOT NULL DEFAULT '',
	service_account TEXT NOT NULL DEFAULT '',
	node_name TEXT NOT NULL DEFAULT '',
	pod_phase TEXT NOT NULL DEFAULT '',
	desired_replicas INTEGER NULL,
	ready_replicas INTEGER NULL,
	labels JSONB NOT NULL DEFAULT '{}'::jsonb,
	image_refs TEXT[] NOT NULL DEFAULT '{}'::text[],
	hostnames TEXT[] NOT NULL DEFAULT '{}'::text[],
	lb_hostnames TEXT[] NOT NULL DEFAULT '{}'::text[],
	argocd_app TEXT NOT NULL DEFAULT '',
	owning_repo_id TEXT NOT NULL DEFAULT '',
	workload_id TEXT NOT NULL DEFAULT '',
	environment TEXT NOT NULL DEFAULT '',
	node_instance_type TEXT NOT NULL DEFAULT '',
	observed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	PRIMARY KEY (cluster_id, object_id)
);
CREATE TABLE public.observability_assets_current (
	scope_id TEXT NOT NULL,
	asset_id TEXT NOT NULL,
	generation_id TEXT NOT NULL DEFAULT '',
	fencing_token BIGINT NOT NULL DEFAULT 0,
	asset_kind TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	source_class TEXT NOT NULL DEFAULT '',
	source_instance_id TEXT NOT NULL DEFAULT '',
	provider_object_uid TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	folder_title TEXT NOT NULL DEFAULT '',
	service_name TEXT NOT NULL DEFAULT '',
	namespace TEXT NOT NULL DEFAULT '',
	environment TEXT NOT NULL DEFAULT '',
	cluster_name TEXT NOT NULL DEFAULT '',
	state TEXT NOT NULL DEFAULT '',
	severity TEXT NOT NULL DEFAULT '',
	sanitized_url TEXT NOT NULL DEFAULT '',
	tags TEXT[] NOT NULL DEFAULT '{}'::text[],
	datasource_uids TEXT[] NOT NULL DEFAULT '{}'::text[],
	referenced_metrics TEXT[] NOT NULL DEFAULT '{}'::text[],
	labels JSONB NOT NULL DEFAULT '{}'::jsonb,
	metadata_summary JSONB NOT NULL DEFAULT '{}'::jsonb,
	observed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	PRIMARY KEY (scope_id, asset_id)
);`)
	return db
}

func (db *corrLiveDB) dsn(user, password string, extra map[string]string) string {
	u := *db.base
	u.Path = "/" + db.name
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	q := u.Query()
	for k, v := range extra {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (db *corrLiveDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := db.admin.Exec(db.ctx, query, args...); err != nil {
		t.Fatalf("exec %.60q: %v", query, err)
	}
}

func (db *corrLiveDB) createRole(t *testing.T, prefix string, grants []coreserve.AdminMutationGrant) corrLiveRole {
	t.Helper()
	r := corrLiveRole{name: prefix + "_" + corrLiveHex(t, 5), password: corrLiveHex(t, 12)}
	db.exec(t, fmt.Sprintf(`CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'`, r.name, r.password))
	t.Cleanup(func() {
		for _, stmt := range []string{"DROP OWNED BY " + r.name, "DROP ROLE IF EXISTS " + r.name} {
			if _, err := db.admin.Exec(context.Background(), stmt); err != nil {
				t.Errorf("cleanup %s: %v", stmt, err)
			}
		}
	})
	for _, g := range grants {
		stmt, err := g.Statement(r.name)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		db.exec(t, stmt)
	}
	return r
}

func (db *corrLiveDB) roleDSN(r corrLiveRole) string {
	return db.dsn(r.name, r.password, map[string]string{"sslmode": "disable"})
}

func (db *corrLiveDB) sqlStateAs(t *testing.T, r corrLiveRole, query string) string {
	t.Helper()
	c, err := pgx.Connect(db.ctx, db.roleDSN(r))
	if err != nil {
		t.Fatalf("connect as %s: %v", r.name, err)
	}
	defer func() { _ = c.Close(db.ctx) }()
	_, err = c.Exec(db.ctx, query)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	if err != nil {
		t.Fatalf("exec as %s: %v", r.name, err)
	}
	return ""
}

func corrOpenRole(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: dsn}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pool, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func corrWithoutGrantRow(all []coreserve.AdminMutationGrant, row coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	return slices.DeleteFunc(slices.Clone(all), func(g coreserve.AdminMutationGrant) bool {
		return g.Kind == row.Kind && g.Schema == row.Schema && g.Table == row.Table && g.Privilege == row.Privilege
	})
}

func corrWithoutColumn(all []coreserve.AdminMutationGrant, table, column string) []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, 0, len(all))
	for _, g := range all {
		if g.Table == table {
			var cols []string
			for _, c := range g.Columns {
				if c != column {
					cols = append(cols, c)
				}
			}
			if len(cols) == 0 {
				continue
			}
			g.Columns = cols
		}
		out = append(out, g)
	}
	return out
}

// TestCorrelationsReadProbeLive proves the least-privilege correlations
// reader role and PostgreSQL 18.7 catalog-OID probe against a real
// scratch database seeded with the three census tables (full upstream
// corebootstrap execution is proved end-to-end by TestCorrelationsLive).
func TestCorrelationsReadProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the correlations probe proof needs a live database")
	}
	db := newCorrLiveDB(t, base)
	allGrants := Grants()
	role := db.createRole(t, "corr_ok", allGrants)

	t.Run("manifest role opens and probes compatible", func(t *testing.T) {
		pool := corrOpenRole(t, db.roleDSN(role))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var user, searchPath string
		var inRecovery bool
		if err := pool.QueryRowContext(ctx, `SELECT current_user, current_setting('search_path'), pg_is_in_recovery()`).Scan(&user, &searchPath, &inRecovery); err != nil {
			t.Fatalf("identity query: %v", err)
		}
		if user != role.name || searchPath != "public" || inRecovery {
			t.Fatalf("session = user %q search_path %q in_recovery %v", user, searchPath, inRecovery)
		}
		report, err := Probe(ctx, pool)
		if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible with nothing missing", report, err)
		}
	})

	t.Run("all 33 columns and schema USAGE necessity sweep", func(t *testing.T) {
		for _, g := range allGrants {
			switch g.Kind {
			case coreserve.AdminMutationObjectSchema:
				short := corrWithoutGrantRow(allGrants, g)
				r := db.createRole(t, "corr_nosch", short)
				if got := db.sqlStateAs(t, r, "SELECT fact_id FROM public.fact_records"); got != corrSQLStateDenied {
					t.Errorf("without schema USAGE: got %q, want %s", got, corrSQLStateDenied)
				}
				pool := corrOpenRole(t, db.roleDSN(r))
				report, err := Probe(db.ctx, pool)
				if err != nil || report.Verdict != VerdictIncompatible || !slices.Contains(report.Missing, "schema public") {
					t.Errorf("without schema USAGE: Probe = (%+v, %v), want incompatible naming schema public", report, err)
				}
			case coreserve.AdminMutationObjectTable:
				for _, col := range g.Columns {
					short := corrWithoutColumn(allGrants, g.Table, col)
					r := db.createRole(t, "corr_nocol", short)
					q := "SELECT " + col + " FROM public." + g.Table
					if got := db.sqlStateAs(t, r, q); got != corrSQLStateDenied {
						t.Errorf("without %s.%s: %s = %q, want %s", g.Table, col, q, got, corrSQLStateDenied)
					}
					pool := corrOpenRole(t, db.roleDSN(r))
					report, err := Probe(db.ctx, pool)
					want := g.Table + "." + col
					if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{want}) {
						t.Errorf("without %s: Probe = (%+v, %v), want incompatible naming only %s", want, report, err, want)
					}
				}
			}
		}
	})

	t.Run("role holds no write privilege", func(t *testing.T) {
		denied := []string{`CREATE TABLE public.corr_probe_denied (i int)`}
		for table, col := range map[string]string{
			"fact_records":                    "payload",
			"ingestion_scopes":                "active_generation_id",
			"scope_generations":               "status",
			"kubernetes_live_objects_current": "name",
			"observability_assets_current":    "title",
		} {
			denied = append(denied,
				`INSERT INTO public.`+table+` DEFAULT VALUES`,
				`UPDATE public.`+table+` SET `+col+` = `+col,
				`DELETE FROM public.`+table,
				`TRUNCATE public.`+table,
			)
		}
		for _, q := range denied {
			if got := db.sqlStateAs(t, role, q); got != corrSQLStateDenied {
				t.Errorf("%s as reader = %q, want %s", q, got, corrSQLStateDenied)
			}
		}
	})

	t.Run("superuser and read-only role are refused at connect", func(t *testing.T) {
		suPool := corrOpenRole(t, db.dsn("", "", map[string]string{"sslmode": "disable"}))
		_, err := Probe(db.ctx, suPool)
		var ce *ConnectError
		if !errors.Is(err, adminwrite.ErrSuperuser) || !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonSuperuser {
			t.Fatalf("superuser probe err = %v, want ErrSuperuser (%s)", err, adminwrite.ReasonSuperuser)
		}
		ro := db.createRole(t, "corr_ro", allGrants)
		db.exec(t, "ALTER ROLE "+ro.name+" SET default_transaction_read_only = on")
		roPool := corrOpenRole(t, db.roleDSN(ro))
		_, err = Probe(db.ctx, roPool)
		ce = nil
		if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonReadOnly {
			t.Fatalf("read-only probe err = %v, want ConnectError reason=%s", err, adminwrite.ReasonReadOnly)
		}
	})

	t.Run("same-named view in place of census table probes incompatible", func(t *testing.T) {
		const table = "scope_generations"
		db.exec(t, "ALTER TABLE public."+table+" RENAME TO "+table+"_live_base")
		db.exec(t, "CREATE VIEW public."+table+" AS SELECT * FROM public."+table+"_live_base")
		defer func() {
			db.exec(t, "DROP VIEW public."+table)
			db.exec(t, "ALTER TABLE public."+table+"_live_base RENAME TO "+table)
		}()
		vRole := db.createRole(t, "corr_view", allGrants)
		pool := corrOpenRole(t, db.roleDSN(vRole))
		report, err := Probe(db.ctx, pool)
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"table " + table}) {
			t.Fatalf("view in place of %s: Probe = (%+v, %v), want incompatible naming only table %s", table, report, err, table)
		}
	})

	// Runs last on the throwaway scratch database: drops a census table
	// to prove VerdictAbsent and per-column suppression.
	t.Run("absent census table probes absent", func(t *testing.T) {
		db.exec(t, "DROP TABLE public.fact_records CASCADE")
		pool := corrOpenRole(t, db.roleDSN(role))
		report, err := Probe(db.ctx, pool)
		if err != nil || report.Verdict != VerdictAbsent || !slices.Equal(report.Missing, []string{"table fact_records"}) {
			t.Fatalf("absent fact_records: Probe = (%+v, %v), want absent naming only table fact_records", report, err)
		}
	})
}
