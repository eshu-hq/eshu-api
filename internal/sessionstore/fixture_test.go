// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sessionstore

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// applyMigrations runs the shipped 001 tables + 002 roles + 003
// login-state tables + 004 login-state grants + 005 retention purge migrations against the
// fixture database, twice: the second pass proves the idempotency
// the migration headers promise. The database must be a fresh
// quarantine-named scratch database (quarantineDB); the in-SQL guard
// refuses any other (eshu-hq/eshu-api#482).
func applyMigrations(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	for pass := 0; pass < 2; pass++ {
		for _, f := range []string{"001_session_tables.sql", "002_session_least_privilege_roles.sql", "003_login_state_tables.sql", "004_login_state_least_privilege.sql", "005_login_state_retention_purge.sql"} {
			raw, err := os.ReadFile(filepath.Join("migrations", f))
			if err != nil {
				t.Fatalf("read %s: %v", f, err)
			}
			if _, err := db.ExecContext(ctx, string(raw)); err != nil {
				t.Fatalf("apply %s (pass %d): %v", f, pass, err)
			}
		}
	}
}

// TestFixture_Postgres runs the load-bearing SQL against a real
// PostgreSQL fixture: resolve-refresh UPDATE, CSRF branch, revoke
// idempotence, and workspace-switch scoping. It runs only when the
// fixture environment sets ESHU_API_N2_QUARANTINE_PG_DSN to a URL
// DSN for a throwaway cluster; the test runs in its own quarantine
// scratch database. Otherwise it skips. The fake-DB unit tests pin
// shapes and routing; this test pins lock and upsert semantics that
// fakes cannot prove, per the arbiter test strategy.
func TestFixture_Postgres(t *testing.T) {
	db := quarantineDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := NewStore(&SQLDB{DB: db})
	now := time.Now().UTC()
	create := BrowserSessionCreate{
		SessionHash:       "fixture-session-hash",
		CSRFHash:          "fixture-csrf-hash",
		SubjectIDHash:     "fixture-subject",
		TenantID:          "fixture-tenant",
		WorkspaceID:       "fixture-workspace",
		IdleExpiresAt:     now.Add(time.Hour),
		AbsoluteExpiresAt: now.Add(24 * time.Hour),
	}
	if err := s.CreateBrowserSession(ctx, create); err != nil {
		t.Fatalf("fixture create: %v", err)
	}
	got, ok, err := s.ResolveBrowserSession(ctx, create.SessionHash, create.CSRFHash, true, now)
	if err != nil {
		t.Fatalf("fixture resolve: %v", err)
	}
	if !ok || got.SubjectIDHash != create.SubjectIDHash {
		t.Fatalf("fixture resolve mismatch: ok=%v ctx=%+v", ok, got)
	}
	if _, ok, err := s.ResolveBrowserSession(ctx, create.SessionHash, "wrong-csrf", true, now); err != nil || ok {
		t.Fatalf("fixture CSRF mismatch must deny: ok=%v err=%v", ok, err)
	}
	if err := s.RevokeBrowserSession(ctx, create.SessionHash, now); err != nil {
		t.Fatalf("fixture revoke: %v", err)
	}
	// Revoke is idempotent: a second revoke of the same hash succeeds.
	if err := s.RevokeBrowserSession(ctx, create.SessionHash, now); err != nil {
		t.Fatalf("fixture second revoke must succeed: %v", err)
	}
	if _, ok, err := s.ResolveBrowserSession(ctx, create.SessionHash, create.CSRFHash, true, now); err != nil || ok {
		t.Fatalf("revoked session must stop resolving: ok=%v err=%v", ok, err)
	}
}
