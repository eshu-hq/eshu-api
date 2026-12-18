// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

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

const incidentProbeSchemaDDL = `
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	active_generation_id TEXT NULL,
	scope_kind TEXT,
	source_system TEXT,
	source_key TEXT,
	collector_kind TEXT,
	partition_key TEXT,
	observed_at TIMESTAMPTZ,
	ingested_at TIMESTAMPTZ,
	status TEXT
);
CREATE TABLE public.scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	status TEXT NOT NULL
);
CREATE TABLE public.fact_records (
	collector_kind TEXT,
	domain_family TEXT NOT NULL DEFAULT 'operations',
	fact_id TEXT PRIMARY KEY,
	fact_kind TEXT,
	fencing_token BIGINT,
	generation_id TEXT,
	ingested_at TIMESTAMPTZ,
	is_tombstone BOOLEAN,
	observed_at TIMESTAMPTZ,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	schema_version TEXT,
	scope_id TEXT,
	source_confidence TEXT,
	source_fact_key TEXT,
	source_record_id TEXT,
	source_system TEXT,
	source_uri TEXT
);
CREATE TABLE public.cicd_runs_current (
	scope_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	run_id TEXT NOT NULL,
	run_attempt TEXT NOT NULL,
	fact_id TEXT NOT NULL,
	repository_id TEXT NOT NULL DEFAULT '',
	workflow_name TEXT NOT NULL DEFAULT '',
	workflow_path TEXT NOT NULL DEFAULT '',
	event TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	result TEXT NOT NULL DEFAULT '',
	branch TEXT NOT NULL DEFAULT '',
	commit_sha TEXT NOT NULL DEFAULT '',
	environment TEXT NOT NULL DEFAULT '',
	url TEXT NOT NULL DEFAULT '',
	started_at TIMESTAMPTZ NULL,
	PRIMARY KEY (scope_id, provider, run_id, run_attempt)
);
CREATE TABLE public.content_entities (
	end_line INT,
	entity_id TEXT PRIMARY KEY,
	entity_name TEXT,
	entity_type TEXT,
	metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
	relative_path TEXT,
	repo_id TEXT,
	start_line INT
);
CREATE TABLE public.webhook_refresh_triggers (
	decision TEXT,
	event_kind TEXT,
	provider TEXT,
	pull_request_number INT,
	pull_request_title TEXT,
	pull_request_url TEXT,
	received_at TIMESTAMPTZ,
	repository_full_name TEXT,
	target_sha TEXT,
	trigger_id TEXT PRIMARY KEY
);
CREATE TABLE public.container_image_identity_scope_state (
	activation_epoch BIGINT,
	active_generation_id TEXT,
	active_set_id TEXT,
	cause TEXT,
	collector_kind TEXT,
	fencing_token BIGINT,
	ingested_at TIMESTAMPTZ,
	observed_at TIMESTAMPTZ,
	published_claim_epoch BIGINT,
	scope_id TEXT PRIMARY KEY,
	source_confidence TEXT,
	source_fact_key TEXT,
	source_system TEXT
);
CREATE TABLE public.container_image_identity_supports (
	base_image_for_repository_ids JSONB,
	build_provenance_repository_ids JSONB,
	canonical_writes JSONB,
	digest TEXT,
	evidence_fact_ids JSONB,
	identity_strength TEXT,
	image_ref TEXT,
	missing_evidence JSONB,
	outcome TEXT,
	reason TEXT,
	repository_id TEXT,
	service_ids JSONB,
	set_id TEXT,
	source_layers JSONB,
	source_repository_ids JSONB,
	source_revision TEXT,
	source_revision_provenance TEXT,
	support_id TEXT PRIMARY KEY,
	workload_ids JSONB
);
CREATE VIEW public.container_image_identity_current_supports
WITH (security_invoker = true) AS
SELECT
	st.activation_epoch,
	sp.base_image_for_repository_ids,
	sp.build_provenance_repository_ids,
	sp.support_id AS canonical_id,
	sp.canonical_writes,
	st.cause,
	st.collector_kind,
	sp.digest,
	sp.evidence_fact_ids,
	st.fencing_token,
	st.active_generation_id AS generation_id,
	sp.support_id AS identity_id,
	sp.identity_strength,
	sp.image_ref,
	st.ingested_at,
	sp.missing_evidence,
	st.observed_at,
	sp.outcome,
	st.published_claim_epoch,
	sp.reason,
	sp.repository_id,
	st.scope_id,
	sp.service_ids,
	sp.set_id,
	st.source_confidence,
	st.source_fact_key,
	sp.source_layers,
	sp.source_repository_ids,
	sp.source_revision,
	sp.source_revision_provenance,
	st.source_system,
	sp.support_id,
	sp.workload_ids
FROM public.container_image_identity_scope_state st
JOIN public.container_image_identity_supports sp ON sp.set_id = st.active_set_id
UNION ALL
SELECT
	0::bigint,
	'[]'::jsonb,
	'[]'::jsonb,
	fr.fact_id,
	'[]'::jsonb,
	'',
	fr.collector_kind,
	'',
	'[]'::jsonb,
	fr.fencing_token,
	fr.generation_id,
	fr.fact_id,
	'',
	'',
	fr.ingested_at,
	'[]'::jsonb,
	fr.observed_at,
	'',
	0::bigint,
	'',
	'',
	fr.scope_id,
	'[]'::jsonb,
	'',
	fr.source_confidence,
	fr.source_fact_key,
	'[]'::jsonb,
	'[]'::jsonb,
	'',
	'',
	fr.source_system,
	fr.fact_id,
	'[]'::jsonb
FROM public.fact_records fr;
` + liveFleetSchemaDDL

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

// TestIncidentReadProbeLive runs the live PostgreSQL 18.7 proof for
// internal/incidentread against one bootstrapped disposable scratch database.
func TestIncidentReadProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: incidentread probe proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	serverPool, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(func() { _ = serverPool.Close() })

	scratchName := fmt.Sprintf("inc_probe_%s", liveHexToken(t, 6))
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
	if _, err := adminPool.ExecContext(ctx, incidentProbeSchemaDDL); err != nil {
		t.Fatalf("seed incident probe schema: %v", err)
	}

	role := "inc_probe_role_" + liveHexToken(t, 5)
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
		_, wErr := db.ExecContext(ctx, `INSERT INTO public.ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status) VALUES ('s','k','s','k','c','p',now(),now(),'active')`)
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

		roRole := "inc_ro_" + liveHexToken(t, 5)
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

	t.Run("SECURITY INVOKER underlay revocation breaks view query and Probe", func(t *testing.T) {
		for _, underlay := range []struct{ table, col string }{
			{"container_image_identity_supports", "digest"},
			{"container_image_identity_scope_state", "active_set_id"},
			{"fact_records", "fencing_token"},
		} {
			revokeSQL := fmt.Sprintf(`REVOKE SELECT (%s) ON public.%s FROM %s`, pgx.Identifier{underlay.col}.Sanitize(), pgx.Identifier{underlay.table}.Sanitize(), role)
			if _, err := adminPool.ExecContext(ctx, revokeSQL); err != nil {
				t.Fatal(err)
			}
			var tmp string
			if err := db.QueryRowContext(ctx, `SELECT digest FROM public.container_image_identity_current_supports LIMIT 1`).Scan(&tmp); err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Fatalf("underlay %s.%s revoked: expected permission denied on view select, got %v", underlay.table, underlay.col, err)
			}
			rep, err := Probe(ctx, db)
			if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != underlay.table+"."+underlay.col {
				t.Fatalf("underlay %s.%s revoked: Probe = (%+v, %v)", underlay.table, underlay.col, rep, err)
			}
			grantSQL := fmt.Sprintf(`GRANT SELECT (%s) ON public.%s TO %s`, pgx.Identifier{underlay.col}.Sanitize(), pgx.Identifier{underlay.table}.Sanitize(), role)
			if _, err := adminPool.ExecContext(ctx, grantSQL); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := db.QueryContext(ctx, `SELECT digest FROM public.container_image_identity_current_supports LIMIT 1`)
		if err != nil {
			t.Fatalf("view select with full underlay grants: %v", err)
		}
		_ = rows.Close()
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

	t.Run("unshaped view wrong relkind and absent table", func(t *testing.T) {
		if _, err := adminPool.ExecContext(ctx, "ALTER VIEW public."+currentSupportsView+" RESET (security_invoker)"); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != "table "+currentSupportsView {
			t.Fatalf("unshaped view: Probe = (%+v, %v)", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, "ALTER VIEW public."+currentSupportsView+" SET (security_invoker = true)"); err != nil {
			t.Fatal(err)
		}

		if _, err := adminPool.ExecContext(ctx, "DROP TABLE public.webhook_refresh_triggers"); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictAbsent || len(rep.Missing) != 1 || rep.Missing[0] != "table webhook_refresh_triggers" {
			t.Fatalf("dropped table: Probe = (%+v, %v), want absent [table webhook_refresh_triggers]", rep, err)
		}

		if _, err := adminPool.ExecContext(ctx, `CREATE VIEW public.webhook_refresh_triggers AS SELECT ''::text AS decision, ''::text AS event_kind, ''::text AS provider, ''::text AS pull_request_number, ''::text AS pull_request_title, ''::text AS pull_request_url, now() AS received_at, ''::text AS repository_full_name, ''::text AS target_sha, ''::text AS trigger_id`); err != nil {
			t.Fatal(err)
		}
		if _, err := adminPool.ExecContext(ctx, "GRANT SELECT ON public.webhook_refresh_triggers TO "+role); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != "table webhook_refresh_triggers" {
			t.Fatalf("view masquerading as table: Probe = (%+v, %v)", rep, err)
		}
	})
}
