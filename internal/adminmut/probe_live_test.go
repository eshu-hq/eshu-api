// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/pgbootstrap"
)

func openProbeLiveDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("ESHU_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set ESHU_POSTGRES_DSN and ESHU_POSTGRES_DISPOSABLE=1 to run the schema-probe live proof")
	}
	if strings.TrimSpace(os.Getenv("ESHU_POSTGRES_DISPOSABLE")) != "1" {
		t.Skip("set ESHU_POSTGRES_DISPOSABLE=1 to run the schema-probe live proof on a disposable database")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	adminURL := *u
	adminURL.Path = "/postgres"

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	adminDB, err := sql.Open("pgx", adminURL.String())
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	t.Cleanup(func() { _ = adminDB.Close() })
	dbName := fmt.Sprintf("adminmut_probe_%d", time.Now().UnixNano())
	if _, err := adminDB.ExecContext(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminDB.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+dbName+`" WITH (FORCE)`)
	})
	targetURL := *u
	targetURL.Path = "/" + dbName
	if _, err := pgbootstrap.Apply(ctx, pgbootstrap.Config{}, targetURL.String()); err != nil {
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
	db, ctx := openProbeLiveDB(t)

	report, err := adminmut.ProbeSchema(ctx, db, adminmut.AuditAppendGrants())
	if err != nil {
		t.Fatalf("ProbeSchema() error = %v", err)
	}
	if report.Verdict() != adminmut.SchemaCompatible || len(report.Findings) != 0 {
		t.Fatalf("ProbeSchema() verdict = %s findings = %+v, want compatible with 0 findings", report.Verdict(), report.Findings)
	}
	if report.MigrationsExpected != 590 {
		t.Fatalf("MigrationsExpected = %d, want 590", report.MigrationsExpected)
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
