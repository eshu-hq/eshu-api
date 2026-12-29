// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/pgbootstrap"
)

func liveHex(t *testing.T, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(buf)
}

func openProbeLiveDB(t *testing.T, baseDSN string) (*sql.DB, context.Context) {
	t.Helper()
	u, err := url.Parse(baseDSN)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("parse dsn: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	bootCfg, err := pgbootstrap.Resolve(root, os.Getenv)
	if err != nil {
		t.Fatalf("resolve pgbootstrap: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	adminDB, err := sql.Open("pgx", baseDSN)
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	defer func() { _ = adminDB.Close() }()

	dbName := "adminmut_probe_" + liveHex(t, 6)
	createSQL, err := pgbootstrap.CreateDatabaseSQL(dbName, bootCfg)
	if err != nil {
		t.Fatalf("build create database sql: %v", err)
	}
	if _, err := adminDB.ExecContext(ctx, createSQL); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		c, openErr := sql.Open("pgx", baseDSN)
		if openErr != nil {
			t.Errorf("cleanup open admin db: %v", openErr)
			return
		}
		defer func() { _ = c.Close() }()
		if _, dropErr := c.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)"); dropErr != nil {
			t.Errorf("drop database %s: %v", dbName, dropErr)
		}
	})

	targetURL := *u
	targetURL.Path = "/" + dbName
	q := targetURL.Query()
	if q.Get("sslmode") == "" {
		q.Set("sslmode", "disable")
		targetURL.RawQuery = q.Encode()
	}
	if _, err := pgbootstrap.Apply(ctx, bootCfg, targetURL.String()); err != nil {
		t.Fatalf("bootstrap schema: %v", err)
	}
	db, err := sql.Open("pgx", targetURL.String())
	if err != nil {
		t.Fatalf("open target db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	testCtx, testCancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(testCancel)
	return db, testCtx
}

func TestProbeSchemaZeroDDLManifestLive(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the adminmut schema-probe live proof needs a live database")
	}
	db, ctx := openProbeLiveDB(t, dsn)

	report, err := adminmut.ProbeSchema(ctx, db, adminmut.AuditAppendGrants())
	if err != nil {
		t.Fatalf("ProbeSchema() error = %v", err)
	}
	if report.Verdict() != adminmut.SchemaCompatible || len(report.Findings) != 0 {
		t.Fatalf("ProbeSchema() verdict = %s findings = %+v, want compatible with 0 findings", report.Verdict(), report.Findings)
	}
	// The bootstrapped ledger must equal the embedded floor manifest, so count
	// the manifest's data rows rather than pinning a number that drifts on
	// every core bump.
	manifest, err := os.ReadFile("schema_floor_manifest.txt")
	if err != nil {
		t.Fatalf("read schema floor manifest: %v", err)
	}
	wantMigrations := 0
	for _, line := range strings.Split(string(manifest), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			wantMigrations++
		}
	}
	if wantMigrations == 0 || report.MigrationsExpected != wantMigrations {
		t.Fatalf("MigrationsExpected = %d, want %d (manifest rows)", report.MigrationsExpected, wantMigrations)
	}

	// Additive newer migration stays compatible with MigrationsUnrecognized == 1.
	if _, err := db.ExecContext(ctx, `INSERT INTO eshu_schema_migrations (path, variant, checksum_sha256) VALUES ('go/internal/storage/postgres/migrations/999_future_additive.sql', 'full', 'deadbeef')`); err != nil {
		t.Fatalf("seed additive migration: %v", err)
	}
	additive, err := adminmut.ProbeSchema(ctx, db, adminmut.AuditAppendGrants())
	if err != nil {
		t.Fatalf("ProbeSchema(additive) error = %v", err)
	}
	if additive.Verdict() != adminmut.SchemaCompatible || additive.MigrationsUnrecognized != 1 {
		t.Fatalf("additive report = (%s, unrecognized=%d), want (compatible, 1)", additive.Verdict(), additive.MigrationsUnrecognized)
	}

	// Unembedded incompatible_floor fails closed with FindingIncompatibleFloor.
	if _, err := db.ExecContext(ctx, `INSERT INTO eshu_schema_migrations (path, variant, checksum_sha256) VALUES ('go/internal/storage/postgres/migrations/999_breaking_floor.sql', $1, 'deadbeef')`, adminmut.IncompatibleFloorVariant); err != nil {
		t.Fatalf("seed incompatible floor: %v", err)
	}
	incompat, err := adminmut.ProbeSchema(ctx, db, adminmut.AuditAppendGrants())
	if err != nil {
		t.Fatalf("ProbeSchema(incompatible floor) error = %v", err)
	}
	if incompat.Verdict() != adminmut.SchemaIncompatible {
		t.Fatalf("incompatible floor verdict = %s, want incompatible", incompat.Verdict())
	}
}
