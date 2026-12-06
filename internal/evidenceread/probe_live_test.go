// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidenceread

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

const evidenceProbeSchemaDDL = `
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	scope_kind TEXT NOT NULL,
	source_key TEXT NOT NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.admission_decisions (
	decision_id TEXT PRIMARY KEY,
	domain TEXT NOT NULL,
	state TEXT NOT NULL,
	domain_state TEXT NOT NULL,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	anchor_kind TEXT NOT NULL,
	anchor_id TEXT NOT NULL,
	candidate_kind TEXT NOT NULL,
	candidate_id TEXT NOT NULL,
	confidence_score DOUBLE PRECISION NOT NULL,
	confidence_bucket TEXT NOT NULL,
	confidence_basis TEXT NOT NULL,
	freshness_state TEXT NOT NULL,
	freshness_observed_at TIMESTAMPTZ NULL,
	freshness_cause TEXT NOT NULL,
	source_handles JSONB NOT NULL DEFAULT '[]'::jsonb,
	redaction_state TEXT NOT NULL,
	redaction_reason TEXT NOT NULL,
	canonical_write JSONB NOT NULL DEFAULT '{}'::jsonb,
	recommended_action JSONB NOT NULL DEFAULT '{}'::jsonb,
	payload_version TEXT NOT NULL,
	decided_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE public.admission_decision_evidence (
	evidence_id TEXT PRIMARY KEY,
	decision_id TEXT NOT NULL,
	source_handle TEXT NOT NULL,
	evidence_kind TEXT NOT NULL,
	detail JSONB NOT NULL DEFAULT '{}'::jsonb,
	created_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE public.content_files (
	repo_id TEXT NOT NULL,
	relative_path TEXT NOT NULL,
	commit_sha TEXT NULL,
	content TEXT NOT NULL,
	content_hash TEXT NOT NULL,
	line_count INTEGER NOT NULL,
	language TEXT NULL,
	artifact_type TEXT NULL,
	PRIMARY KEY (repo_id, relative_path)
);
CREATE TABLE public.content_entities (
	entity_id TEXT PRIMARY KEY,
	repo_id TEXT NOT NULL,
	relative_path TEXT NOT NULL,
	entity_type TEXT NOT NULL,
	entity_name TEXT NOT NULL,
	start_line INTEGER NOT NULL,
	end_line INTEGER NOT NULL,
	language TEXT NULL,
	source_cache TEXT NOT NULL,
	metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.relationship_generations (
	generation_id TEXT PRIMARY KEY,
	scope TEXT NOT NULL,
	run_id TEXT NULL,
	status TEXT NOT NULL
);
CREATE TABLE public.resolved_relationships (
	resolved_id TEXT PRIMARY KEY,
	generation_id TEXT NOT NULL,
	source_repo_id TEXT NULL,
	target_repo_id TEXT NULL,
	source_entity_id TEXT NULL,
	target_entity_id TEXT NULL,
	relationship_type TEXT NOT NULL,
	confidence DOUBLE PRECISION NOT NULL,
	evidence_count INTEGER NOT NULL,
	rationale TEXT NOT NULL,
	resolution_source TEXT NOT NULL,
	details JSONB NOT NULL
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

// TestEvidenceReadProbeLive runs the live PostgreSQL 18.7 proof for
// internal/evidenceread against one bootstrapped disposable scratch database.
func TestEvidenceReadProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: evidenceread probe proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	serverPool, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(func() { _ = serverPool.Close() })

	scratchName := fmt.Sprintf("ev_probe_%s", liveHexToken(t, 6))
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
	if _, err := adminPool.ExecContext(ctx, evidenceProbeSchemaDDL); err != nil {
		t.Fatalf("seed evidence probe schema: %v", err)
	}

	role := "ev_probe_role_" + liveHexToken(t, 5)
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

	t.Run("compatible Open and write refusal", func(t *testing.T) {
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictCompatible || len(rep.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible", rep, err)
		}
		var sp string
		if err := db.QueryRowContext(ctx, "SHOW search_path").Scan(&sp); err != nil || sp != "public" {
			t.Fatalf("search_path = %q (%v), want public", sp, err)
		}
		_, wErr := db.ExecContext(ctx, `INSERT INTO public.ingestion_scopes (scope_id, scope_kind, source_key) VALUES ('s','repository','k')`)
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

		roRole := "ev_ro_" + liveHexToken(t, 5)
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
		if _, err := adminPool.ExecContext(ctx, "DROP TABLE public.relationship_generations"); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictAbsent || len(rep.Missing) != 1 || rep.Missing[0] != "table relationship_generations" {
			t.Fatalf("dropped table: Probe = (%+v, %v), want absent [table relationship_generations]", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, `CREATE VIEW public.relationship_generations AS SELECT ''::text AS generation_id, ''::text AS run_id, ''::text AS scope, ''::text AS status`); err != nil {
			t.Fatal(err)
		}
		if _, err := adminPool.ExecContext(ctx, "GRANT SELECT ON public.relationship_generations TO "+role); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != "table relationship_generations" {
			t.Fatalf("view masquerading as table: Probe = (%+v, %v)", rep, err)
		}
	})
}
