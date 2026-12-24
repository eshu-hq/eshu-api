// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

// Live PostgreSQL 18 proofs for the cohesive probes (#889 Phase
// 3): every role census judged sufficient, missing, and in excess
// on a bootstrapped scratch database, with cross-domain isolation
// and the pin connect refusals. They run only when ESHU_TEST_PG_DSN
// names a superuser on a throwaway cluster; the live-postgres CI
// job selects this package and fails on a skip.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
)

const (
	liveCorebootstrapPkg   = "github.com/eshu-hq/eshu/go/coreserve/internal/corebootstrap"
	liveCoreParentModule   = "github.com/eshu-hq/eshu/go"
	liveProbeDeadline      = 5 * time.Minute
	sqlStateLiveDeniedCode = "42501"
)

// liveProbeDB is one bootstrapped scratch database plus its owner
// pool.
type liveProbeDB struct {
	base    *url.URL
	name    string
	owner   *sql.DB
	rolesMu sync.Mutex
	roles   []string
}

func (db *liveProbeDB) trackRole(name string) {
	db.rolesMu.Lock()
	db.roles = append(db.roles, name)
	db.rolesMu.Unlock()
}

func liveHex(t *testing.T, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(buf)
}

// newLiveProbeDB creates and bootstraps a scratch database the way
// the cmd live harness does: corebootstrap at the pinned parent.
func newLiveProbeDB(t *testing.T, baseDSN string) *liveProbeDB {
	t.Helper()
	base, err := url.Parse(baseDSN)
	if err != nil || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		t.Fatalf("the test DSN is not a URL DSN: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveProbeDeadline)
	defer cancel()
	admin, err := sql.Open("pgx", baseDSN)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer func() { _ = admin.Close() }()
	name := "pgpools_live_" + liveHex(t, 6)
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	db := &liveProbeDB{base: base, name: name}
	t.Cleanup(func() {
		c, err := sql.Open("pgx", baseDSN)
		if err != nil {
			t.Errorf("cleanup open: %v", err)
			return
		}
		defer func() { _ = c.Close() }()
		if _, err := c.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database: %v", err)
		}
		db.rolesMu.Lock()
		roles := append([]string(nil), db.roles...)
		db.rolesMu.Unlock()
		if len(roles) > 0 {
			if _, err := c.ExecContext(context.Background(), "DROP ROLE IF EXISTS "+strings.Join(roles, ", ")); err != nil {
				t.Errorf("drop scratch roles: %v", err)
			}
		}
	})
	db.bootstrap(t, ctx)
	owner, err := sql.Open("pgx", db.dsn("", ""))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	db.owner = owner
	db.exec(t, "REVOKE ALL ON SCHEMA public FROM PUBLIC")
	return db
}

func (db *liveProbeDB) bootstrap(t *testing.T, ctx context.Context) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("the go command is required to run corebootstrap: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	list := exec.CommandContext(ctx, goBin, "list", "-m", "-f", "{{.Version}}", liveCoreParentModule)
	list.Dir = root
	list.Env = append(os.Environ(), "GOFLAGS=-mod=readonly")
	pin, err := list.Output()
	if err != nil {
		t.Fatalf("resolve the pinned parent: %v", err)
	}
	run := exec.CommandContext(ctx, goBin, "run", liveCorebootstrapPkg, "-disposable")
	run.Dir = root
	run.Env = append(os.Environ(), "GOFLAGS=-mod=readonly", "ESHU_POSTGRES_DSN="+db.dsn("", ""))
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("corebootstrap: %v\n%s", err, out)
	}
	if want := "corebootstrap: applied core bootstrap parent=" + strings.TrimSpace(string(pin)); !strings.Contains(string(out), want) {
		t.Fatalf("corebootstrap output = %q, want %q", out, want)
	}
}

func (db *liveProbeDB) dsn(user, password string) string {
	u := *db.base
	u.Path = "/" + db.name
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func (db *liveProbeDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := db.owner.ExecContext(ctx, query, args...); err != nil {
		t.Fatalf("exec %.60q: %v", query, err)
	}
}

// createRole builds a login role holding exactly the census of
// role and returns its pool, opened through the pinned cohesive
// path (LoadConfig + Open) so the probe's array arguments ride
// pgx/v5/stdlib exactly as production sends them.
func (db *liveProbeDB) createRole(t *testing.T, role Role, includeAudit bool) (string, string, *sql.DB) {
	t.Helper()
	name := "pgl_" + strings.ReplaceAll(string(role), "-", "_") + "_" + liveHex(t, 4)
	password := liveHex(t, 12)
	grants := grantsFor(role, includeAudit)
	stmts := make([]string, 0, len(grants)+1)
	stmts = append(stmts, fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'", name, password))
	for _, g := range grants {
		stmt, err := g.Statement(name)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		stmts = append(stmts, stmt)
	}
	db.exec(t, strings.Join(stmts, ";\n"))
	db.trackRole(name)
	dsn := db.dsn(name, password)
	cfg, err := LoadConfig(func(k string) string {
		if k == role.DSNEnv() {
			return dsn
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig(%s): %v", role, err)
	}
	pools, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open(%s): %v", role, err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	pool, ok := pools.DB(role)
	if !ok {
		t.Fatalf("pool %s not configured", role)
	}
	return name, dsn, pool
}

func (db *liveProbeDB) probeRole(t *testing.T, role Role, pool *sql.DB, includeAudit bool) Report {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	report, err := ProbeRole(ctx, pool, role, includeAudit)
	if err != nil {
		t.Fatalf("ProbeRole(%s): %v", role, err)
	}
	return report
}

func requireCompatible(t *testing.T, role Role, report Report) {
	t.Helper()
	if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("%s: probe = %+v, want compatible with nothing missing", role, report)
	}
}

func requireMissing(t *testing.T, role Role, report Report, verdict Verdict, wants ...string) {
	t.Helper()
	if report.Verdict != verdict {
		t.Fatalf("%s: verdict = %s missing %v, want %s", role, report.Verdict, report.Missing, verdict)
	}
	for _, want := range wants {
		if !slices.Contains(report.Missing, want) {
			t.Fatalf("%s: missing = %v, want it to name %q", role, report.Missing, want)
		}
	}
}

// sqlStateAs runs stmt on pool and returns its SQLSTATE, or "" on
// success.
func sqlStateAs(t *testing.T, pool *sql.DB, stmt string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := pool.ExecContext(ctx, stmt)
	if err == nil {
		return ""
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	t.Fatalf("exec %.60q: non-pg error %v", stmt, err)
	return ""
}

// TestProbeLiveRoles proves all four cohesive censuses on
// PostgreSQL 18: sufficiency, one missing grant and one excess
// privilege per role, NOINHERIT group excess, cross-domain
// isolation, the activation-epoch sequence, the table-level
// DELETE census row (empty column through textArray), the
// punctuated textArray round-trip, and the pin connect refusals.
func TestProbeLiveRoles(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the pgpools live probe proof needs a live database")
	}
	db := newLiveProbeDB(t, base)

	readName, readDSN, readPool := db.createRole(t, Read, false)
	authName, _, authPool := db.createRole(t, AuthWrite, true)
	adminName, _, adminPool := db.createRole(t, AdminWrite, true)
	auditName, _, auditPool := db.createRole(t, AuditWrite, false)

	t.Run("every role census is sufficient", func(t *testing.T) {
		requireCompatible(t, Read, db.probeRole(t, Read, readPool, false))
		requireCompatible(t, AuthWrite, db.probeRole(t, AuthWrite, authPool, true))
		requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, true))
		requireCompatible(t, AuditWrite, db.probeRole(t, AuditWrite, auditPool, false))
		// The view exception is load-bearing in the read verdict:
		// the object really is a security-invoker view here.
		var kind string
		var invoker bool
		err := db.owner.QueryRowContext(context.Background(), `SELECT c.relkind, 'security_invoker=true' = ANY(COALESCE(c.reloptions, '{}'::text[])) FROM pg_catalog.pg_class AS c JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND c.relname = 'container_image_identity_current_supports'`).Scan(&kind, &invoker)
		if err != nil || kind != "v" || !invoker {
			t.Fatalf("container_image_identity_current_supports shape = (%q, %v, %v), want security-invoker view", kind, invoker, err)
		}
	})

	t.Run("textArray quotes empty and punctuated elements on live Postgres", func(t *testing.T) {
		vals := []string{"", "a,b", `x"y`, `back\slash`, "with space", "brace{}", "plain", "tab\there"}
		rows, err := db.owner.QueryContext(context.Background(),
			`SELECT v FROM unnest($1::text[]) WITH ORDINALITY AS u(v, ord) ORDER BY ord`, textArray(vals))
		if err != nil {
			t.Fatalf("unnest textArray: %v", err)
		}
		defer func() { _ = rows.Close() }()
		var got []string
		for rows.Next() {
			var v sql.NullString
			if err := rows.Scan(&v); err != nil {
				t.Fatalf("scan: %v", err)
			}
			if !v.Valid {
				t.Fatalf("element scanned NULL, want text (an unquoted empty element collapses): %v", got)
			}
			got = append(got, v.String)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, vals) {
			t.Fatalf("textArray round-trip = %q, want %q", got, vals)
		}
		// The auth census carries the table-level DELETE row whose
		// empty column rides the same quoting through ProbeAuthWrite.
		if got := sqlStateAs(t, authPool, `DELETE FROM public.identity_local_auth_attempts WHERE false`); got != "" {
			t.Fatalf("censused table-level DELETE = %q, want success", got)
		}
		if got := sqlStateAs(t, authPool, `DELETE FROM public.identity_users WHERE false`); got != sqlStateLiveDeniedCode {
			t.Fatalf("uncensused DELETE = %q, want %s", got, sqlStateLiveDeniedCode)
		}
	})

	t.Run("missing grant per role", func(t *testing.T) {
		db.exec(t, "REVOKE SELECT (payload) ON public.fact_records FROM "+readName)
		requireMissing(t, Read, db.probeRole(t, Read, readPool, false), VerdictIncompatible, "fact_records.payload SELECT")
		db.exec(t, "GRANT SELECT (payload) ON public.fact_records TO "+readName)

		db.exec(t, "REVOKE SELECT (tenant_id) ON public.tenants FROM "+authName)
		requireMissing(t, AuthWrite, db.probeRole(t, AuthWrite, authPool, true), VerdictIncompatible, "tenants.tenant_id SELECT")
		db.exec(t, "GRANT SELECT (tenant_id) ON public.tenants TO "+authName)

		db.exec(t, "REVOKE USAGE ON SEQUENCE public.container_image_identity_activation_epoch_seq FROM "+adminName)
		requireMissing(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, true), VerdictIncompatible,
			"sequence container_image_identity_activation_epoch_seq")
		db.exec(t, "GRANT USAGE ON SEQUENCE public.container_image_identity_activation_epoch_seq TO "+adminName)

		db.exec(t, "REVOKE SELECT (event_id) ON public.governance_audit_events FROM "+auditName)
		requireMissing(t, AuditWrite, db.probeRole(t, AuditWrite, auditPool, false), VerdictIncompatible,
			"governance_audit_events.event_id SELECT")
		db.exec(t, "GRANT SELECT (event_id) ON public.governance_audit_events TO "+auditName)

		requireCompatible(t, Read, db.probeRole(t, Read, readPool, false))
		requireCompatible(t, AuthWrite, db.probeRole(t, AuthWrite, authPool, true))
		requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, true))
		requireCompatible(t, AuditWrite, db.probeRole(t, AuditWrite, auditPool, false))
	})

	t.Run("excess privilege and cross-domain isolation", func(t *testing.T) {
		// Read holds zero writes: a DELETE files excess and the
		// write itself then really succeeds (proof is not vacuous).
		db.exec(t, "GRANT DELETE ON public.fact_records TO "+readName)
		requireMissing(t, Read, db.probeRole(t, Read, readPool, false), VerdictIncompatible, "excess table fact_records DELETE")
		if got := sqlStateAs(t, readPool, `DELETE FROM public.fact_records WHERE false`); got != "" {
			t.Fatalf("excess DELETE as read role = %q, want success", got)
		}
		db.exec(t, "REVOKE DELETE ON public.fact_records FROM "+readName)
		if got := sqlStateAs(t, readPool, `DELETE FROM public.fact_records WHERE false`); got != sqlStateLiveDeniedCode {
			t.Fatalf("DELETE as censused read role = %q, want %s", got, sqlStateLiveDeniedCode)
		}

		// Auth holds zero core pipeline grants.
		db.exec(t, "GRANT SELECT (fact_id) ON public.fact_records TO "+authName)
		requireMissing(t, AuthWrite, db.probeRole(t, AuthWrite, authPool, true), VerdictIncompatible,
			"excess forbidden table fact_records SELECT")
		db.exec(t, "REVOKE SELECT (fact_id) ON public.fact_records FROM "+authName)

		// Admin holds zero auth-table writes.
		db.exec(t, "GRANT UPDATE ON public.identity_users TO "+adminName)
		requireMissing(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, true), VerdictIncompatible,
			"excess forbidden table identity_users UPDATE")
		db.exec(t, "REVOKE UPDATE ON public.identity_users FROM "+adminName)

		// Audit holds zero UPDATE/DELETE, as do both writers on
		// the audit table.
		db.exec(t, "GRANT UPDATE (event_id) ON public.governance_audit_events TO "+auditName)
		requireMissing(t, AuditWrite, db.probeRole(t, AuditWrite, auditPool, false), VerdictIncompatible,
			"excess table governance_audit_events UPDATE")
		db.exec(t, "REVOKE UPDATE (event_id) ON public.governance_audit_events FROM "+auditName)
		db.exec(t, "GRANT DELETE ON public.governance_audit_events TO "+authName)
		requireMissing(t, AuthWrite, db.probeRole(t, AuthWrite, authPool, true), VerdictIncompatible,
			"excess table governance_audit_events DELETE")
		db.exec(t, "REVOKE DELETE ON public.governance_audit_events FROM "+authName)

		// A predefined escalation membership files excess on any role.
		db.exec(t, "GRANT pg_write_all_data TO "+readName)
		requireMissing(t, Read, db.probeRole(t, Read, readPool, false), VerdictIncompatible, "excess role pg_write_all_data")
		db.exec(t, "REVOKE pg_write_all_data FROM "+readName)

		requireCompatible(t, Read, db.probeRole(t, Read, readPool, false))
		requireCompatible(t, AuthWrite, db.probeRole(t, AuthWrite, authPool, true))
		requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, adminPool, true))
		requireCompatible(t, AuditWrite, db.probeRole(t, AuditWrite, auditPool, false))
	})

	t.Run("audit-isolated admin must not retain governance_audit_events", func(t *testing.T) {
		// 4-role mode: a clean admin census without the audit INSERT
		// passes with includeAudit=false, but a stale grant on the
		// audit table files incompatible under the same probe.
		isolatedName, _, isolatedPool := db.createRole(t, AdminWrite, false)
		requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, isolatedPool, false))
		for _, priv := range []string{"INSERT", "UPDATE", "SELECT"} {
			db.exec(t, "GRANT "+priv+" ON public.governance_audit_events TO "+isolatedName)
			requireMissing(t, AdminWrite, db.probeRole(t, AdminWrite, isolatedPool, false), VerdictIncompatible,
				"excess forbidden table governance_audit_events "+priv)
			db.exec(t, "REVOKE "+priv+" ON public.governance_audit_events FROM "+isolatedName)
		}
		requireCompatible(t, AdminWrite, db.probeRole(t, AdminWrite, isolatedPool, false))
	})

	t.Run("NOINHERIT group membership files excess", func(t *testing.T) {
		group := "pgl_grp_" + liveHex(t, 4)
		db.exec(t, "CREATE ROLE "+group+" NOLOGIN NOSUPERUSER")
		db.trackRole(group)
		db.exec(t, "GRANT DELETE ON public.fact_records TO "+group)
		db.exec(t, "GRANT "+group+" TO "+readName+" WITH INHERIT FALSE")
		if got := sqlStateAs(t, readPool, `DELETE FROM public.fact_records WHERE false`); got != sqlStateLiveDeniedCode {
			t.Fatalf("direct DELETE as NOINHERIT member = %q, want %s (not session-effective)", got, sqlStateLiveDeniedCode)
		}
		requireMissing(t, Read, db.probeRole(t, Read, readPool, false), VerdictIncompatible, "excess table fact_records DELETE")
		db.exec(t, "REVOKE "+group+" FROM "+readName)
		requireCompatible(t, Read, db.probeRole(t, Read, readPool, false))
	})

	t.Run("superuser and read-only primary refuse at connect", func(t *testing.T) {
		// The probe itself files the superuser excess over an
		// unpinned owner pool; the pinned pool refuses to connect.
		report := db.probeRole(t, Read, db.owner, false)
		requireMissing(t, Read, report, VerdictIncompatible, "excess role rolsuper")

		assertPingRefused(t, Read, db.dsn("", ""), ErrSuperuser, ReasonSuperuser)
		db.exec(t, "ALTER ROLE "+readName+" SET default_transaction_read_only = on")
		defer db.exec(t, "ALTER ROLE "+readName+" RESET default_transaction_read_only")
		assertPingRefused(t, Read, readDSN, ErrReadOnly, ReasonReadOnly)
	})
}

// assertPingRefused opens a pinned pool over dsn for role and
// requires the exact pin sentinel and reason label.
func assertPingRefused(t *testing.T, role Role, dsn string, sentinel error, reason string) {
	t.Helper()
	cfg, err := LoadConfig(func(k string) string {
		if k == role.DSNEnv() {
			return dsn
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	pool, _ := pools.DB(role)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = pool.PingContext(ctx)
	if err == nil {
		t.Fatal("Ping succeeded, want the pin refusal")
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("Ping err = %v, want errors.Is %v", err, sentinel)
	}
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != reason {
		t.Fatalf("Ping err = %v, want ConnectError reason %q", err, reason)
	}
}
