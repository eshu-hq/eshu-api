// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Helpers of TestAdminMutationWorkflowRetireUnclaimedLive. The fixture
// SQL below seeds rows and builds roles only; the statements the lane
// runs are core's own, behind the mounted handler.

const (
	corebootstrapPkg   = "github.com/eshu-hq/eshu/go/coreserve/internal/corebootstrap"
	coreParentModule   = "github.com/eshu-hq/eshu/go"
	sqlStateDenied     = "42501"
	retireLiveDeadline = 4 * time.Minute
)

// retireLiveDB is one bootstrapped scratch database on the fixture
// cluster, with a superuser pool on it.
type retireLiveDB struct {
	ctx     context.Context
	base    *url.URL
	name    string
	admin   *pgxpool.Pool
	rolesMu sync.Mutex
	roles   []string
}

func (db *retireLiveDB) trackRole(name string) {
	db.rolesMu.Lock()
	db.roles = append(db.roles, name)
	db.rolesMu.Unlock()
}

func liveHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// newRetireLiveDB creates a scratch database, applies core's bootstrap at
// the pinned parent through corebootstrap (an internal command of the nested
// coreserve module, reached by go run; not an export), checks the parent it reports equals this module's pin,
// and revokes the default schema privileges from PUBLIC so every grant a
// role holds comes from its manifest.
func newRetireLiveDB(t *testing.T, baseDSN string) *retireLiveDB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), retireLiveDeadline)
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
	name := "retire_live_" + liveHex(t, 6)
	if _, err := server.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	db := &retireLiveDB{ctx: ctx, base: base, name: name}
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
		db.rolesMu.Lock()
		roles := append([]string(nil), db.roles...)
		db.rolesMu.Unlock()
		if len(roles) > 0 {
			if _, err := c.Exec(context.Background(), "DROP ROLE IF EXISTS "+strings.Join(roles, ", ")); err != nil {
				t.Errorf("drop scratch roles: %v", err)
			}
		}
	})
	db.bootstrap(t)
	admin, err := pgxpool.New(ctx, db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	t.Cleanup(admin.Close)
	db.admin = admin
	db.exec(t, `REVOKE ALL ON SCHEMA public FROM PUBLIC`)
	return db
}

// bootstrap runs corebootstrap from this module, so the schema is the one
// the pinned parent ships. corebootstrap is an internal command of the
// coreserve module, not an export: its README names
// scripts/run-coreserve-live-consumer.sh as its intended caller, so a later
// coreserve tag could move it, and this go run would then fail loudly. The first run compiles the bootstrap closure
// without -race; its wall time is logged for the cold-CI cost.
func (db *retireLiveDB) bootstrap(t *testing.T) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("the go command is required to run corebootstrap: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	list := exec.CommandContext(db.ctx, goBin, "list", "-m", "-f", "{{.Version}}", coreParentModule)
	list.Dir = root
	list.Env = append(os.Environ(), "GOFLAGS=-mod=readonly")
	pin, err := list.Output()
	if err != nil {
		t.Fatalf("resolve the pinned parent: %v", err)
	}
	start := time.Now()
	run := exec.CommandContext(db.ctx, goBin, "run", corebootstrapPkg, "-disposable")
	run.Dir = root
	run.Env = append(os.Environ(), "GOFLAGS=-mod=readonly", "ESHU_POSTGRES_DSN="+db.dsn("", "", nil))
	out, err := run.CombinedOutput()
	if err != nil {
		// The output carries no DSN: corebootstrap never prints it.
		t.Fatalf("corebootstrap: %v\n%s", err, out)
	}
	want := "corebootstrap: applied core bootstrap parent=" + strings.TrimSpace(string(pin))
	if !strings.Contains(string(out), want) {
		t.Fatalf("corebootstrap output = %q, want %q", out, want)
	}
	t.Logf("corebootstrap at %s: %s wall (build and apply)", strings.TrimSpace(string(pin)), time.Since(start).Round(time.Millisecond))
}

// dsn is the scratch database DSN as user (the fixture superuser when
// empty), with extra query parameters.
func (db *retireLiveDB) dsn(user, password string, extra map[string]string) string {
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

func (db *retireLiveDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := db.admin.Exec(db.ctx, query, args...); err != nil {
		t.Fatalf("exec %.60q: %v", query, err)
	}
}

// liveRole is one LOGIN NOSUPERUSER role built only from grant rows.
type liveRole struct {
	name, password string
}

// execGrants renders every grant row onto role and applies them in one
// multi-statement simple-protocol exec (one round-trip, one WAL commit).
func (db *retireLiveDB) execGrants(t *testing.T, role string, grants []coreserve.AdminMutationGrant) {
	t.Helper()
	if len(grants) == 0 {
		return
	}
	stmts := make([]string, 0, len(grants))
	for _, g := range grants {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		stmts = append(stmts, stmt)
	}
	db.exec(t, strings.Join(stmts, ";\n"))
}

// createLoginRole creates a login role holding exactly the rendered rows of
// grants, each from Grant.Statement, plus nothing else.
func (db *retireLiveDB) createLoginRole(t *testing.T, prefix string, grants []coreserve.AdminMutationGrant) liveRole {
	t.Helper()
	r := liveRole{name: prefix + "_" + liveHex(t, 5), password: liveHex(t, 12)}
	stmts := make([]string, 0, len(grants)+1)
	stmts = append(stmts, fmt.Sprintf(`CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'`, r.name, r.password))
	for _, g := range grants {
		stmt, err := g.Statement(r.name)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		stmts = append(stmts, stmt)
	}
	db.exec(t, strings.Join(stmts, ";\n"))
	db.trackRole(r.name)
	return r
}

// roleDSN is the scratch DSN for r with plan_cache_mode pinned, so every
// pool connection of the lane runs in that mode.
func (db *retireLiveDB) roleDSN(r liveRole, mode string) string {
	return db.dsn(r.name, r.password, map[string]string{"plan_cache_mode": mode, "sslmode": "disable"})
}

// retireSeed names the rows one seed planted.
type retireSeed struct {
	gitInstance, scanInstance, liveInstance string
	gitRetirable, scanRetirable             []string
	gitClaimed                              string
}

// seed plants a deconfigured git instance with gitItems never-claimed
// pending items and one claimed item, a deconfigured scanner_worker
// instance with two items and their attempt chains, and a configured git
// instance with one pending item. The shapes follow core's own retire
// proof harness at the pinned parent.
func (db *retireLiveDB) seed(t *testing.T, prefix string, gitItems int) retireSeed {
	t.Helper()
	now := time.Now().UTC()
	s := retireSeed{gitInstance: prefix + "-git", scanInstance: prefix + "-scan", liveInstance: prefix + "-live", gitClaimed: prefix + "-git-claimed"}
	run := prefix + "-run"
	db.exec(t, `INSERT INTO workflow_runs (run_id, trigger_kind, status, created_at, updated_at) VALUES ($1, 'schedule', 'collection_pending', $2, $2)`, run, now)
	for _, inst := range []struct {
		id, kind string
		active   bool
	}{{s.gitInstance, "git", false}, {s.scanInstance, "scanner_worker", false}, {s.liveInstance, "git", true}} {
		var deactivated any
		if !inst.active {
			deactivated = now
		}
		db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled,
    configuration, last_observed_at, deactivated_at, created_at, updated_at)
VALUES ($1, $2, 'scheduled', $3, FALSE, $3, '{"secret":"never-read"}'::jsonb, $4, $5, $4, $4)`, inst.id, inst.kind, inst.active, now, deactivated)
	}
	item := func(id, kind, instance, status string, attempts int, claim any) {
		db.exec(t, `INSERT INTO workflow_work_items (work_item_id, run_id, collector_kind, collector_instance_id, source_system,
    scope_id, acceptance_unit_id, source_run_id, generation_id, status, attempt_count, current_claim_id, current_owner_id,
    created_at, updated_at)
VALUES ($1, $2, $3, $4, $3, $5, $5, $5, $5, $6, $7, $8, $8, $9, $9)`, id, run, kind, instance, "scope-"+id, status, attempts, claim, now)
	}
	for i := 1; i <= gitItems; i++ {
		id := fmt.Sprintf("%s-git-%03d", prefix, i)
		item(id, "git", s.gitInstance, "pending", 0, nil)
		s.gitRetirable = append(s.gitRetirable, id)
	}
	item(s.gitClaimed, "git", s.gitInstance, "claimed", 1, "claim-"+prefix)
	for i := 1; i <= 2; i++ {
		id := fmt.Sprintf("%s-scan-%d", prefix, i)
		item(id, "scanner_worker", s.scanInstance, "pending", 0, nil)
		db.seedScannerAttempt(t, id, s.scanInstance, now)
		s.scanRetirable = append(s.scanRetirable, id)
	}
	item(prefix+"-live-1", "git", s.liveInstance, "pending", 0, nil)
	db.exec(t, `ANALYZE workflow_work_items, collector_instances, scanner_image_target_attempts, scanner_advisory_public_registrations`)
	return s
}

// seedScannerAttempt plants the scanner image target chain the
// workflow_scanner_image_attempt_state trigger updates.
func (db *retireLiveDB) seedScannerAttempt(t *testing.T, workItemID, scanner string, now time.Time) {
	t.Helper()
	scope, binding := "target-"+workItemID, "binding-"+workItemID
	db.exec(t, `INSERT INTO scanner_image_targets (scan_scope_id, authorization_namespace, authorization_domain, manifest_digest)
VALUES ($1, 'local', 'local', $2)`, scope, "sha256:"+workItemID)
	db.exec(t, `INSERT INTO scanner_image_target_sources (binding_id, scan_scope_id, source_fact_id, source_collector_instance_id,
    source_scope_id, source_generation_id, source_payload_sha256, scanner_collector_instance_id, registry, repository,
    runtime_digest, runtime_digest_kind, runtime_image_reference, registry_domain_config_sha256, validated_at)
VALUES ($1, $2, 'fact', 'source', 'source-scope', 'gen', 'sha', $3, 'registry.example', 'repo', 'sha256:00', 'manifest', 'ref', 'sha', $4)`,
		binding, scope, scanner, now)
	db.exec(t, `INSERT INTO scanner_image_target_attempts (work_item_id, scan_scope_id, binding_id, status, created_at)
VALUES ($1, $2, $3, 'pending', $4)`, workItemID, scope, binding, now)
}

// count runs a superuser count query.
func (db *retireLiveDB) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.admin.QueryRow(db.ctx, query, args...).Scan(&n); err != nil {
		t.Fatalf("count %.60q: %v", query, err)
	}
	return n
}

// statusCount counts ids in status.
func (db *retireLiveDB) statusCount(t *testing.T, ids []string, status string) int {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM workflow_work_items WHERE work_item_id = ANY($1) AND status = $2`, ids, status)
}

// auditReasons counts governance audit rows by reason code.
func (db *retireLiveDB) auditReasons(t *testing.T) map[string]int {
	t.Helper()
	rows, err := db.admin.Query(db.ctx, `SELECT reason_code, count(*) FROM governance_audit_events GROUP BY reason_code`)
	if err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var reason string
		var n int
		if err := rows.Scan(&reason, &n); err != nil {
			t.Fatal(err)
		}
		out[reason] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// deadlocks reads the scratch database's deadlock counter.
func (db *retireLiveDB) deadlocks(t *testing.T) int {
	t.Helper()
	return db.count(t, `SELECT deadlocks::int FROM pg_stat_database WHERE datname = current_database()`)
}

// sqlStateAs runs query as r directly and returns its SQLSTATE ("" on
// success).
func (db *retireLiveDB) sqlStateAs(t *testing.T, r liveRole, query string) string {
	t.Helper()
	c, err := pgx.Connect(db.ctx, db.dsn(r.name, r.password, map[string]string{"sslmode": "disable"}))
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

// withoutColumn returns grants minus one column unit, dropping a row left
// with no columns.
func withoutColumn(grants []coreserve.AdminMutationGrant, table string, priv coreserve.AdminMutationPrivilege, column string) []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, 0, len(grants))
	for _, g := range grants {
		if g.Table == table && g.Privilege == priv {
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
