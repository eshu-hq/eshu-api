// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifestread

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

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// TestManifestReadProbeLive verifies Open and Probe against a real
// PostgreSQL 18.7 server: compatible with exactly Grants, full column-
// necessity sweep (31 columns), schema USAGE withholding via pg_catalog
// OID joins, view rejection (relkind IN ('r','p')), fact_records.payload
// pg_catalog.jsonb enforcement (including user domain public.jsonb),
// absent table verdict, and superuser + read-only primary refusals.
func TestManifestReadProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: manifestread live probe needs PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	db := newLiveProbeDB(t, ctx, base)
	allGrants := Grants()
	fullRole := db.createRole(t, ctx, "mrl", allGrants)

	t.Run("compatible role opens and probes cleanly", func(t *testing.T) {
		pool := openLivePool(t, db.roleDSN(fullRole))
		report, err := Probe(ctx, pool)
		if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible", report, err)
		}
		var user, sp string
		var recovering bool
		if err := pool.QueryRowContext(ctx, `SELECT current_user, current_setting('search_path'), pg_is_in_recovery()`).Scan(&user, &sp, &recovering); err != nil {
			t.Fatalf("session identity: %v", err)
		}
		if user != fullRole.name || sp != "public" || recovering {
			t.Fatalf("session = user=%q search_path=%q in_recovery=%v", user, sp, recovering)
		}
	})

	t.Run("withholding each census column or schema USAGE probes incompatible", func(t *testing.T) {
		for _, g := range allGrants {
			switch g.Kind {
			case coreserve.AdminMutationObjectSchema:
				short := dropGrantKind(allGrants, coreserve.AdminMutationObjectSchema)
				r := db.createRole(t, ctx, "mrs", short)
				report, err := Probe(ctx, openLivePool(t, db.roleDSN(r)))
				if err != nil || report.Verdict != VerdictIncompatible || !slices.Contains(report.Missing, "schema public") {
					t.Errorf("without schema USAGE: Probe = (%+v, %v), want incompatible naming schema public", report, err)
				}
			case coreserve.AdminMutationObjectTable:
				for _, col := range g.Columns {
					short := dropGrantColumn(allGrants, g.Table, col)
					r := db.createRole(t, ctx, "mrc", short)
					report, err := Probe(ctx, openLivePool(t, db.roleDSN(r)))
					want := g.Table + "." + col
					if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{want}) {
						t.Errorf("without %s: Probe = (%+v, %v), want incompatible naming only %s", want, report, err, want)
					}
				}
			}
		}
	})

	t.Run("superuser and read-only primary are refused at connect", func(t *testing.T) {
		suPool := openLivePool(t, db.dsn("", ""))
		if _, err := Probe(ctx, suPool); !errors.Is(err, adminwrite.ErrSuperuser) {
			t.Fatalf("superuser Probe err = %v, want ErrSuperuser", err)
		}
		roRole := db.createRole(t, ctx, "mro", allGrants)
		db.exec(t, ctx, "ALTER ROLE "+roRole.name+" SET default_transaction_read_only = on")
		roPool := openLivePool(t, db.roleDSN(roRole))
		_, err := Probe(ctx, roPool)
		var ce *ConnectError
		if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonReadOnly {
			t.Fatalf("read-only Probe err = %v, want ConnectError reason=%s", err, adminwrite.ReasonReadOnly)
		}
	})

	t.Run("view in place of census table probes incompatible", func(t *testing.T) {
		const tbl = "generation_retention_events"
		db.exec(t, ctx, "ALTER TABLE public."+tbl+" RENAME TO "+tbl+"_real")
		db.exec(t, ctx, "CREATE VIEW public."+tbl+" AS SELECT * FROM public."+tbl+"_real")
		defer func() {
			db.exec(t, ctx, "DROP VIEW public."+tbl)
			db.exec(t, ctx, "ALTER TABLE public."+tbl+"_real RENAME TO "+tbl)
		}()
		vr := db.createRole(t, ctx, "mrv", allGrants)
		report, err := Probe(ctx, openLivePool(t, db.roleDSN(vr)))
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"table " + tbl}) {
			t.Fatalf("view Probe = (%+v, %v), want incompatible naming only table %s", report, err, tbl)
		}
	})

	t.Run("non-pg_catalog.jsonb payload column probes incompatible", func(t *testing.T) {
		db.exec(t, ctx, "CREATE DOMAIN public.jsonb AS TEXT")
		db.exec(t, ctx, "ALTER TABLE public.fact_records ALTER COLUMN payload DROP DEFAULT")
		db.exec(t, ctx, "ALTER TABLE public.fact_records ALTER COLUMN payload TYPE public.jsonb USING payload::text")
		defer func() {
			db.exec(t, ctx, "ALTER TABLE public.fact_records ALTER COLUMN payload TYPE pg_catalog.jsonb USING payload::pg_catalog.jsonb")
			db.exec(t, ctx, "ALTER TABLE public.fact_records ALTER COLUMN payload SET DEFAULT '{}'::pg_catalog.jsonb")
			db.exec(t, ctx, "DROP DOMAIN public.jsonb")
		}()
		report, err := Probe(ctx, openLivePool(t, db.roleDSN(fullRole)))
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
			t.Fatalf("domain payload Probe = (%+v, %v), want incompatible naming fact_records.payload", report, err)
		}
	})

	t.Run("absent census table probes absent", func(t *testing.T) {
		db.exec(t, ctx, "DROP TABLE public.generation_retention_events")
		report, err := Probe(ctx, openLivePool(t, db.roleDSN(fullRole)))
		if err != nil || report.Verdict != VerdictAbsent || !slices.Equal(report.Missing, []string{"table generation_retention_events"}) {
			t.Fatalf("absent table Probe = (%+v, %v), want absent naming only table generation_retention_events", report, err)
		}
	})
}

type liveProbeDB struct {
	base  *url.URL
	name  string
	admin *pgx.Conn
}

type liveProbeRole struct{ name, password string }

func liveRandHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func newLiveProbeDB(t *testing.T, ctx context.Context, baseDSN string) *liveProbeDB {
	t.Helper()
	base, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	srv, err := pgx.Connect(ctx, baseDSN)
	if err != nil {
		t.Fatalf("connect superuser: %v", err)
	}
	name := "manifest_probe_" + liveRandHex(t, 6)
	if _, err := srv.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		_ = srv.Close(ctx)
		t.Fatalf("create scratch db: %v", err)
	}
	_ = srv.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), baseDSN)
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("cleanup DROP DATABASE %s: %v", name, err)
		}
	})
	d := &liveProbeDB{base: base, name: name}
	admin, err := pgx.Connect(ctx, d.dsn("", ""))
	if err != nil {
		t.Fatalf("connect scratch db: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	d.admin = admin
	d.exec(t, ctx, `REVOKE ALL ON SCHEMA public FROM PUBLIC`)
	d.exec(t, ctx, `
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	active_generation_id TEXT NULL
);
CREATE TABLE public.scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	source_commit_sha TEXT NULL,
	is_delta BOOLEAN NOT NULL DEFAULT FALSE,
	observed_at TIMESTAMPTZ NOT NULL,
	ingested_at TIMESTAMPTZ NOT NULL,
	status TEXT NOT NULL,
	activated_at TIMESTAMPTZ NULL,
	delta_baseline_commit_sha TEXT NULL,
	delta_union_base_commit_sha TEXT NULL
);
CREATE TABLE public.fact_records (
	fact_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	fact_kind TEXT NOT NULL,
	domain_family TEXT NOT NULL DEFAULT 'code',
	stable_fact_key TEXT NOT NULL,
	schema_version TEXT NOT NULL DEFAULT '0.0.0',
	collector_kind TEXT NOT NULL DEFAULT 'unknown',
	fencing_token BIGINT NOT NULL DEFAULT 0,
	source_confidence TEXT NOT NULL DEFAULT 'unknown',
	source_system TEXT NOT NULL,
	source_fact_key TEXT NOT NULL,
	source_uri TEXT NULL,
	source_record_id TEXT NULL,
	observed_at TIMESTAMPTZ NOT NULL,
	is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.generation_retention_events (
	event_id TEXT PRIMARY KEY,
	scope_id_hash TEXT NOT NULL,
	generation_id_hash TEXT NOT NULL
);`)
	return d
}

func (d *liveProbeDB) exec(t *testing.T, ctx context.Context, q string) {
	t.Helper()
	if _, err := d.admin.Exec(ctx, q); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func (d *liveProbeDB) dsn(user, password string) string {
	u := *d.base
	u.Path = "/" + d.name
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func (d *liveProbeDB) roleDSN(r liveProbeRole) string { return d.dsn(r.name, r.password) }

func (d *liveProbeDB) createRole(t *testing.T, ctx context.Context, prefix string, grants []coreserve.AdminMutationGrant) liveProbeRole {
	t.Helper()
	r := liveProbeRole{name: prefix + "_" + liveRandHex(t, 5), password: liveRandHex(t, 12)}
	d.exec(t, ctx, fmt.Sprintf(`CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'`, r.name, r.password))
	t.Cleanup(func() {
		for _, stmt := range []string{"DROP OWNED BY " + r.name, "DROP ROLE IF EXISTS " + r.name} {
			if _, err := d.admin.Exec(context.Background(), stmt); err != nil {
				t.Errorf("cleanup %s: %v", stmt, err)
			}
		}
	})
	for _, g := range grants {
		stmt, err := g.Statement(r.name)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		d.exec(t, ctx, stmt)
	}
	return r
}

func openLivePool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: dsn}))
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

func dropGrantKind(grants []coreserve.AdminMutationGrant, kind coreserve.AdminMutationObjectKind) []coreserve.AdminMutationGrant {
	var out []coreserve.AdminMutationGrant
	for _, g := range grants {
		if g.Kind == kind {
			continue
		}
		g.Columns = slices.Clone(g.Columns)
		out = append(out, g)
	}
	return out
}

func dropGrantColumn(grants []coreserve.AdminMutationGrant, table, col string) []coreserve.AdminMutationGrant {
	var out []coreserve.AdminMutationGrant
	for _, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		if g.Kind == coreserve.AdminMutationObjectTable && g.Table == table {
			g.Columns = slices.DeleteFunc(g.Columns, func(c string) bool { return c == col })
			if len(g.Columns) == 0 {
				continue
			}
		}
		out = append(out, g)
	}
	return out
}
