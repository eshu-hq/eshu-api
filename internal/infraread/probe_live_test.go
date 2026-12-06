// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infraread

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
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

const infraProbeSchemaDDL = `
CREATE TABLE public.infra_resource_entities (
	entity_id         TEXT PRIMARY KEY,
	repo_id           TEXT NOT NULL,
	scope_id          TEXT NOT NULL DEFAULT '',
	generation_id     TEXT NOT NULL DEFAULT '',
	relative_path     TEXT NOT NULL,
	label             TEXT NOT NULL,
	entity_name       TEXT NOT NULL,
	kind              TEXT NOT NULL DEFAULT '',
	resource_type     TEXT NOT NULL DEFAULT '',
	data_type         TEXT NOT NULL DEFAULT '',
	provider          TEXT NOT NULL DEFAULT '',
	environment       TEXT NOT NULL DEFAULT '',
	resource_service  TEXT NOT NULL DEFAULT '',
	resource_category TEXT NOT NULL DEFAULT '',
	service_kind      TEXT NOT NULL DEFAULT '',
	updated_at        TIMESTAMPTZ NOT NULL
);
CREATE TABLE public.infra_resource_entity_backfill_markers (
	marker_name  TEXT PRIMARY KEY,
	completed_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE public.infra_resource_entity_dirty_repos (
	repo_id   TEXT PRIMARY KEY,
	marked_at TIMESTAMPTZ NOT NULL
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

// TestInfraReadProbeLive runs the live PostgreSQL 18.7 proof for
// internal/infraread against one bootstrapped disposable scratch database.
func TestInfraReadProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: infraread probe proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	serverPool, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(func() { _ = serverPool.Close() })

	scratchName := fmt.Sprintf("infra_probe_%s", liveHexToken(t, 6))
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
	if _, err := adminPool.ExecContext(ctx, infraProbeSchemaDDL); err != nil {
		t.Fatalf("seed infra probe schema: %v", err)
	}

	role := "infra_probe_role_" + liveHexToken(t, 5)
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

	t.Run("compatible Open, readModelReady query, and write refusal", func(t *testing.T) {
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictCompatible || len(rep.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible", rep, err)
		}
		var sp string
		if err := db.QueryRowContext(ctx, "SHOW search_path").Scan(&sp); err != nil || sp != "public" {
			t.Fatalf("search_path = %q (%v), want public", sp, err)
		}
		var ready bool
		if err := db.QueryRowContext(ctx, `
SELECT EXISTS (
	SELECT 1 FROM infra_resource_entity_backfill_markers WHERE marker_name = $1
) AND NOT EXISTS (
	SELECT 1 FROM infra_resource_entity_dirty_repos
)`, "infra_resource_entities_v2").Scan(&ready); err != nil || ready {
			t.Fatalf("readModelReadySQL = (%v, %v), want (false, nil)", ready, err)
		}
		_, wErr := db.ExecContext(ctx, `INSERT INTO public.infra_resource_entity_dirty_repos (repo_id, marked_at) VALUES ('r1', now())`)
		if wErr == nil {
			t.Fatal("least-privilege reader role must be denied INSERT")
		}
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

		roRole := "infra_ro_" + liveHexToken(t, 5)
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
		if _, err := adminPool.ExecContext(ctx, "DROP TABLE public.infra_resource_entity_dirty_repos"); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictAbsent || len(rep.Missing) != 1 || rep.Missing[0] != "table infra_resource_entity_dirty_repos" {
			t.Fatalf("dropped table: Probe = (%+v, %v), want absent [table infra_resource_entity_dirty_repos]", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, `CREATE VIEW public.infra_resource_entity_dirty_repos AS SELECT ''::text AS repo_id, now() AS marked_at`); err != nil {
			t.Fatal(err)
		}
		if _, err := adminPool.ExecContext(ctx, "GRANT SELECT ON public.infra_resource_entity_dirty_repos TO "+role); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != "table infra_resource_entity_dirty_repos" {
			t.Fatalf("view masquerading as table: Probe = (%+v, %v)", rep, err)
		}
	})
}
