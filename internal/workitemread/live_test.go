// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workitemread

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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const corebootstrapPkg = "github.com/eshu-hq/eshu/go/coreserve/internal/corebootstrap"

func TestWorkItemReadGrantsLive(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN unset")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Empty DB check (absent verdict) before corebootstrap (grant only schema USAGE).
	_, emptyAdminDSN := createScratchDB(t, ctx, dsn, "wi_empty")
	emptyRole := createRoleWithGrants(t, ctx, emptyAdminDSN, Grants()[:1], "wi_empty_r")
	checkProbeForRole(t, ctx, emptyRole.dsn, VerdictAbsent, []string{
		"table fact_records",
		"table ingestion_scopes",
		"table scope_generations",
		"table work_items_current",
	})

	// Full corebootstrap scratch DB.
	_, adminDSN := createScratchDB(t, ctx, dsn, "wi_grants")
	runCoreBootstrap(t, ctx, adminDSN)
	revokePublicSchemaUsage(t, ctx, adminDSN)

	// 1. Exact least-privilege role passes Probe and refuses writes.
	fullRole := createRoleWithGrants(t, ctx, adminDSN, Grants(), "wi_full")
	db := openRolePool(t, fullRole.dsn)
	rep, err := Probe(ctx, db)
	if err != nil {
		t.Fatalf("Probe(full): %v", err)
	}
	if rep.Verdict != VerdictCompatible || len(rep.Missing) != 0 {
		t.Fatalf("Probe(full) = %+v, want compatible with no missing", rep)
	}
	assertWriteDenied(t, ctx, db)

	// 2. Missing schema USAGE fails Probe cleanly as VerdictIncompatible.
	noSchemaGrants := slices.DeleteFunc(Grants(), func(g coreserve.AdminMutationGrant) bool {
		return g.Kind == coreserve.AdminMutationObjectSchema
	})
	noSchemaRole := createRoleWithGrants(t, ctx, adminDSN, noSchemaGrants, "wi_noschema")
	checkProbeForRole(t, ctx, noSchemaRole.dsn, VerdictIncompatible, []string{"schema public"})

	// 3. Per-column necessity sweep: dropping any single granted column fails Probe.
	for _, g := range Grants() {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, col := range g.Columns {
			trimmed := withoutColumn(Grants(), g.Table, col)
			role := createRoleWithGrants(t, ctx, adminDSN, trimmed, "wi_drop")
			checkProbeForRole(t, ctx, role.dsn, VerdictIncompatible, []string{g.Table + "." + col})
		}
	}
}

type liveRole struct {
	name string
	dsn  string
}

func randomSuffix() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func createScratchDB(t *testing.T, ctx context.Context, baseDSN, prefix string) (string, string) {
	t.Helper()
	parsed, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("parse live base DSN: %v", err)
	}
	conn, err := pgx.Connect(ctx, baseDSN)
	if err != nil {
		t.Fatalf("connect admin DB: %v", err)
	}
	dbName := fmt.Sprintf("%s_%d_%s", prefix, os.Getpid(), randomSuffix())
	ident := pgx.Identifier{dbName}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("CREATE DATABASE %s: %v", dbName, err)
	}
	_ = conn.Close(ctx)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		c, err := pgx.Connect(cleanCtx, baseDSN)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(cleanCtx) }()
		_, _ = c.Exec(cleanCtx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()", dbName)
		_, _ = c.Exec(cleanCtx, "DROP DATABASE IF EXISTS "+ident)
	})

	u := *parsed
	u.Path = "/" + dbName
	return dbName, u.String()
}

func runCoreBootstrap(t *testing.T, ctx context.Context, scratchDSN string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, "go", "run", corebootstrapPkg, "-disposable")
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=readonly", "ESHU_POSTGRES_DSN="+scratchDSN)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("corebootstrap failed: %v\n%s", err, out)
	}
}

func revokePublicSchemaUsage(t *testing.T, ctx context.Context, scratchDSN string) {
	t.Helper()
	conn, err := pgx.Connect(ctx, scratchDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatalf("REVOKE ALL ON SCHEMA public FROM PUBLIC: %v", err)
	}
}

func createRoleWithGrants(t *testing.T, ctx context.Context, scratchDSN string, grants []coreserve.AdminMutationGrant, prefix string) liveRole {
	t.Helper()
	conn, err := pgx.Connect(ctx, scratchDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	role := fmt.Sprintf("%s_%s", prefix, randomSuffix())
	pass := "pw_" + randomSuffix()
	roleIdent := pgx.Identifier{role}.Sanitize()
	if _, err := conn.Exec(ctx, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION", roleIdent, pass)); err != nil {
		t.Fatalf("CREATE ROLE %s: %v", role, err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		c, err := pgx.Connect(cleanCtx, scratchDSN)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(cleanCtx) }()
		_, _ = c.Exec(cleanCtx, "DROP OWNED BY "+roleIdent)
		_, _ = c.Exec(cleanCtx, "DROP ROLE IF EXISTS "+roleIdent)
	})

	for _, g := range grants {
		if g.Kind == coreserve.AdminMutationObjectTable && len(g.Columns) == 0 {
			continue
		}
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("Grant.Statement(%+v): %v", g, err)
		}
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}

	u, err := url.Parse(scratchDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, pass)
	return liveRole{name: role, dsn: u.String()}
}

func openRolePool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: dsn}))
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func checkProbeForRole(t *testing.T, ctx context.Context, dsn string, wantVerdict Verdict, wantMissing []string) {
	t.Helper()
	db := openRolePool(t, dsn)
	rep, err := Probe(ctx, db)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if rep.Verdict != wantVerdict {
		t.Fatalf("Verdict = %q, want %q (missing=%v)", rep.Verdict, wantVerdict, rep.Missing)
	}
	if !slices.Equal(rep.Missing, wantMissing) {
		t.Fatalf("Missing = %v, want %v", rep.Missing, wantMissing)
	}
}

func assertWriteDenied(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	writes := []string{
		"DELETE FROM fact_records WHERE false",
		"UPDATE ingestion_scopes SET scope_id = scope_id WHERE false",
		"INSERT INTO scope_generations(generation_id, scope_id, status) VALUES ('g', 's', 'active')",
		"DELETE FROM work_items_current WHERE false",
		"SELECT fencing_token FROM work_items_current",
		"SELECT row_updated_at FROM work_items_current",
		"SELECT * FROM work_items_current",
		"CREATE TABLE public.should_fail_write_test(id int)",
	}
	for _, stmt := range writes {
		_, err := db.ExecContext(ctx, stmt)
		if err == nil {
			t.Fatalf("write statement %q succeeded unexpectedly", stmt)
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("write statement %q error = %v, want SQLSTATE 42501", stmt, err)
		}
	}
}

func withoutColumn(grants []coreserve.AdminMutationGrant, table, dropCol string) []coreserve.AdminMutationGrant {
	var out []coreserve.AdminMutationGrant
	for _, g := range grants {
		if g.Kind == coreserve.AdminMutationObjectTable && g.Table == table {
			g.Columns = slices.DeleteFunc(slices.Clone(g.Columns), func(c string) bool { return c == dropCol })
		}
		out = append(out, g)
	}
	return out
}
