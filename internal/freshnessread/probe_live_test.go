// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

const freshnessProbeSchemaDDL = `
CREATE TABLE public.ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	scope_kind TEXT NOT NULL,
	source_system TEXT NOT NULL,
	source_key TEXT NOT NULL,
	parent_scope_id TEXT NULL,
	collector_kind TEXT NOT NULL,
	partition_key TEXT NOT NULL,
	observed_at TIMESTAMPTZ NOT NULL,
	ingested_at TIMESTAMPTZ NOT NULL,
	status TEXT NOT NULL,
	active_generation_id TEXT NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
	trigger_kind TEXT NOT NULL,
	freshness_hint TEXT NULL,
	source_commit_sha TEXT NULL,
	is_delta BOOLEAN NOT NULL DEFAULT false,
	observed_at TIMESTAMPTZ NOT NULL,
	ingested_at TIMESTAMPTZ NOT NULL,
	status TEXT NOT NULL,
	activated_at TIMESTAMPTZ NULL,
	superseded_at TIMESTAMPTZ NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.fact_records (
	fact_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
	generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
	fact_kind TEXT NOT NULL,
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
	ingested_at TIMESTAMPTZ NOT NULL,
	is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.fact_work_items (
	work_item_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
	generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
	stage TEXT NOT NULL,
	domain TEXT NOT NULL,
	conflict_domain TEXT NOT NULL DEFAULT 'scope',
	conflict_key TEXT NULL,
	status TEXT NOT NULL,
	attempt_count INTEGER NOT NULL DEFAULT 0,
	lease_owner TEXT NULL,
	claim_until TIMESTAMPTZ NULL,
	visible_at TIMESTAMPTZ NULL,
	last_attempt_at TIMESTAMPTZ NULL,
	next_attempt_at TIMESTAMPTZ NULL,
	failure_class TEXT NULL,
	failure_message TEXT NULL,
	failure_details TEXT NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE public.generation_retention_events (
	event_id TEXT PRIMARY KEY,
	scope_id_hash TEXT NOT NULL,
	generation_id_hash TEXT NOT NULL,
	scope_class TEXT NOT NULL,
	policy_scope TEXT NOT NULL,
	policy_revision TEXT NOT NULL,
	generation_observed_at TIMESTAMPTZ NULL,
	generation_superseded_at TIMESTAMPTZ NULL,
	reason TEXT NOT NULL,
	row_counts JSONB NOT NULL DEFAULT '{}'::jsonb,
	pruned_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE public.service_materialization_generations (
	generation_id TEXT PRIMARY KEY,
	service_id TEXT NOT NULL,
	trigger_kind TEXT NOT NULL,
	source_intent_id TEXT NULL,
	observed_at TIMESTAMPTZ NOT NULL,
	ingested_at TIMESTAMPTZ NOT NULL,
	status TEXT NOT NULL,
	activated_at TIMESTAMPTZ NULL,
	superseded_at TIMESTAMPTZ NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	scope_id TEXT NULL
);
CREATE TABLE public.service_evidence_snapshots (
	generation_id TEXT NOT NULL REFERENCES service_materialization_generations(generation_id) ON DELETE CASCADE,
	service_id TEXT NOT NULL,
	evidence_family TEXT NOT NULL,
	service_evidence_key TEXT NOT NULL,
	payload_hash TEXT NOT NULL,
	is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
	observed_at TIMESTAMPTZ NOT NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	PRIMARY KEY (generation_id, service_evidence_key)
);
CREATE TABLE public.changed_since_activations (
	activation_seq BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	prior_generation_id TEXT NULL,
	source TEXT NOT NULL,
	activated_at TIMESTAMPTZ NOT NULL,
	UNIQUE (scope_id, generation_id)
);
CREATE TABLE public.changed_since_key_state (
	scope_id TEXT NOT NULL,
	fact_category TEXT NOT NULL,
	stable_fact_key TEXT NOT NULL,
	fact_kind TEXT NOT NULL,
	state BYTEA NOT NULL,
	owner_uri TEXT NULL,
	PRIMARY KEY (scope_id, fact_category, stable_fact_key)
);
CREATE TABLE public.changed_since_scope_cursor (
	scope_id TEXT PRIMARY KEY,
	state_generation_id TEXT NULL,
	state_activation_seq BIGINT NOT NULL DEFAULT 0,
	digest_version SMALLINT NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	attempt_activation_seq BIGINT NULL,
	attempt_count INTEGER NOT NULL DEFAULT 0,
	next_attempt_at TIMESTAMPTZ NULL,
	last_failure_class TEXT NULL,
	poisoned_activation_seq BIGINT NULL,
	poisoned_at TIMESTAMPTZ NULL
);
CREATE TABLE public.changed_since_links (
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	prior_generation_id TEXT NOT NULL,
	link_kind TEXT NOT NULL,
	digest_version SMALLINT NOT NULL,
	delta_rows BIGINT NOT NULL,
	files_keys BIGINT NOT NULL,
	content_entities_keys BIGINT NOT NULL,
	facts_keys BIGINT NOT NULL,
	computed_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (scope_id, generation_id, prior_generation_id)
);
CREATE TABLE public.changed_since_link_deltas (
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	prior_generation_id TEXT NOT NULL,
	fact_category TEXT NOT NULL,
	classification TEXT NOT NULL,
	stable_fact_key TEXT NOT NULL,
	prior_fact_kind TEXT NULL,
	current_fact_kind TEXT NULL,
	prior_state BYTEA NULL,
	current_state BYTEA NULL,
	current_tombstoned BOOLEAN NOT NULL,
	PRIMARY KEY (scope_id, generation_id, prior_generation_id, fact_category, classification, stable_fact_key)
);
CREATE TABLE public.changed_since_link_bucket_counts (
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	prior_generation_id TEXT NOT NULL,
	fact_category TEXT NOT NULL,
	classification TEXT NOT NULL,
	key_count BIGINT NOT NULL,
	PRIMARY KEY (scope_id, generation_id, prior_generation_id, fact_category, classification)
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

func requireDeniedSQLState(t *testing.T, db *sql.DB, ctx context.Context, query string) {
	t.Helper()
	_, err := db.ExecContext(ctx, query)
	if err == nil {
		t.Fatalf("%s unexpectedly succeeded; want SQLSTATE 42501", query)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("%s error = %v, want SQLSTATE 42501", query, err)
	}
}

// TestFreshnessReadLive runs the live PostgreSQL 18.7 proof for
// internal/freshnessread against one bootstrapped disposable scratch database.
func TestFreshnessReadLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: freshnessread live proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	serverPool, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(func() { _ = serverPool.Close() })

	scratchName := fmt.Sprintf("fresh_probe_%s", liveHexToken(t, 6))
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
	if _, err := adminPool.ExecContext(ctx, freshnessProbeSchemaDDL); err != nil {
		t.Fatalf("seed freshness probe schema: %v", err)
	}
	if _, err := adminPool.ExecContext(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatalf("revoke public schema: %v", err)
	}

	role := "fresh_probe_role_" + liveHexToken(t, 5)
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

	t.Run("compatible Open least-privilege boundaries and write refusal", func(t *testing.T) {
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictCompatible || len(rep.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible", rep, err)
		}
		var sp string
		if err := db.QueryRowContext(ctx, "SHOW search_path").Scan(&sp); err != nil || sp != "public" {
			t.Fatalf("search_path = %q (%v), want public", sp, err)
		}
		for _, stmt := range []string{
			`INSERT INTO public.ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status) VALUES ('s','repository','git','k','git','p',NOW(),NOW(),'active')`,
			`SELECT activation_seq FROM public.changed_since_activations LIMIT 1`,
			`SELECT key_count FROM public.changed_since_link_bucket_counts LIMIT 1`,
			`SELECT source_system FROM public.fact_records LIMIT 1`,
			`SELECT ingested_at FROM public.fact_records LIMIT 1`,
			`SELECT schema_version FROM public.fact_records LIMIT 1`,
			`SELECT state FROM public.changed_since_key_state LIMIT 1`,
			`SELECT owner_uri FROM public.changed_since_key_state LIMIT 1`,
			`SELECT last_failure_class FROM public.changed_since_scope_cursor LIMIT 1`,
			`SELECT payload FROM public.fact_work_items LIMIT 1`,
			`SELECT payload FROM public.ingestion_scopes LIMIT 1`,
			`SELECT payload FROM public.scope_generations LIMIT 1`,
		} {
			requireDeniedSQLState(t, db, ctx, stmt)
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

		roRole := "fresh_ro_" + liveHexToken(t, 5)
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

	t.Run("all 75 columns necessity sweep on Probe", func(t *testing.T) {
		checked := 0
		for _, g := range Grants() {
			if g.Table == "" {
				continue
			}
			for _, col := range g.Columns {
				checked++
				revokeSQL := fmt.Sprintf(`REVOKE SELECT (%s) ON %s.%s FROM %s`, pgx.Identifier{col}.Sanitize(), pgx.Identifier{g.Schema}.Sanitize(), pgx.Identifier{g.Table}.Sanitize(), role)
				if _, err := adminPool.ExecContext(ctx, revokeSQL); err != nil {
					t.Fatalf("revoke %s.%s: %v", g.Table, col, err)
				}
				rep, err := Probe(ctx, db)
				if err != nil || rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{g.Table + "." + col}) {
					t.Fatalf("revoked %s.%s: Probe = (%+v, %v), want incompatible [%s.%s]", g.Table, col, rep, err, g.Table, col)
				}
				grantSQL := fmt.Sprintf(`GRANT SELECT (%s) ON %s.%s TO %s`, pgx.Identifier{col}.Sanitize(), pgx.Identifier{g.Schema}.Sanitize(), pgx.Identifier{g.Table}.Sanitize(), role)
				if _, err := adminPool.ExecContext(ctx, grantSQL); err != nil {
					t.Fatalf("re-grant %s.%s: %v", g.Table, col, err)
				}
			}
		}
		if checked != 75 {
			t.Fatalf("swept %d columns, want 75", checked)
		}
	})

	t.Run("schema USAGE revoked returns closed incompatible without PG error", func(t *testing.T) {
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

	t.Run("fact_records.payload non-jsonb returns incompatible", func(t *testing.T) {
		if _, err := adminPool.ExecContext(ctx, "ALTER TABLE public.fact_records ALTER COLUMN payload DROP DEFAULT, ALTER COLUMN payload TYPE TEXT USING payload::text"); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{"fact_records.payload"}) {
			t.Fatalf("non-jsonb payload: Probe = (%+v, %v), want incompatible [fact_records.payload]", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, "ALTER TABLE public.fact_records ALTER COLUMN payload TYPE JSONB USING payload::jsonb, ALTER COLUMN payload SET DEFAULT '{}'::jsonb"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("absent table and view masquerading as table", func(t *testing.T) {
		if _, err := adminPool.ExecContext(ctx, "DROP TABLE public.changed_since_scope_cursor"); err != nil {
			t.Fatal(err)
		}
		rep, err := Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictAbsent || !slices.Equal(rep.Missing, []string{"table changed_since_scope_cursor"}) {
			t.Fatalf("dropped table: Probe = (%+v, %v), want absent [table changed_since_scope_cursor]", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, `CREATE VIEW public.changed_since_scope_cursor AS SELECT ''::text AS scope_id, ''::text AS state_generation_id, 0::bigint AS state_activation_seq, 1::smallint AS digest_version`); err != nil {
			t.Fatal(err)
		}
		if _, err := adminPool.ExecContext(ctx, "GRANT SELECT ON public.changed_since_scope_cursor TO "+role); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{"table changed_since_scope_cursor"}) {
			t.Fatalf("view masquerading as table: Probe = (%+v, %v)", rep, err)
		}
		if _, err := adminPool.ExecContext(ctx, "DROP TABLE public.fact_records"); err != nil {
			t.Fatal(err)
		}
		rep, err = Probe(ctx, db)
		if err != nil || rep.Verdict != VerdictAbsent || !slices.Equal(rep.Missing, []string{"table changed_since_scope_cursor", "table fact_records"}) {
			t.Fatalf("dropped fact_records: Probe = (%+v, %v)", rep, err)
		}
	})
}
