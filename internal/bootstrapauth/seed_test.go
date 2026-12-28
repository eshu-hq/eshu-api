// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package bootstrapauth

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/auth"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// seedStubDB is a non-nil ExecQueryer+Beginner whose count query reports a
// programmed local-identity count. Every other statement succeeds without
// doing anything, and every call is recorded.
type seedStubDB struct {
	count   int64
	queries []string
	execs   []string
	begins  int
}

type seedStubRows struct {
	count int64
	done  bool
}

func (r *seedStubRows) Next() bool {
	if r.done {
		return false
	}
	r.done = true
	return true
}

func (r *seedStubRows) Scan(dest ...any) error {
	if len(dest) == 2 {
		if tenantID, ok := dest[0].(*string); ok {
			*tenantID = "tenant_seed"
		}
		if policyRevisionHash, ok := dest[1].(*string); ok {
			*policyRevisionHash = "sha256:policy"
		}
		return nil
	}
	if len(dest) != 1 {
		return nil
	}
	if p, ok := dest[0].(*int64); ok {
		*p = r.count
	}
	return nil
}

func (r *seedStubRows) Err() error   { return nil }
func (r *seedStubRows) Close() error { return nil }

type seedStubResult struct{}

func (seedStubResult) LastInsertId() (int64, error) { return 0, nil }
func (seedStubResult) RowsAffected() (int64, error) { return 1, nil }

type seedStubTx struct {
	parent *seedStubDB
}

func (t *seedStubTx) QueryContext(_ context.Context, query string, _ ...any) (db.Rows, error) {
	t.parent.queries = append(t.parent.queries, query)
	return &seedStubRows{count: t.parent.count}, nil
}

func (t *seedStubTx) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	t.parent.execs = append(t.parent.execs, query)
	return seedStubResult{}, nil
}

func (t *seedStubTx) Commit() error   { return nil }
func (t *seedStubTx) Rollback() error { return nil }

var (
	_ db.ExecQueryer = (*seedStubDB)(nil)
	_ db.Beginner    = (*seedStubDB)(nil)
	_ db.Transaction = (*seedStubTx)(nil)
	_ db.Rows        = (*seedStubRows)(nil)
)

func (f *seedStubDB) QueryContext(_ context.Context, query string, _ ...any) (db.Rows, error) {
	f.queries = append(f.queries, query)
	return &seedStubRows{count: f.count}, nil
}

func (f *seedStubDB) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	f.execs = append(f.execs, query)
	return seedStubResult{}, nil
}

func (f *seedStubDB) Begin(_ context.Context) (db.Transaction, error) {
	f.begins++
	return &seedStubTx{parent: f}, nil
}

// noDEKGetenv returns a getenv with no DEK material under any mode.
func noDEKGetenv(mode, username, password string) func(string) string {
	return func(key string) string {
		switch key {
		case "ESHU_AUTH_BOOTSTRAP_MODE":
			return mode
		case adminUsernameEnv:
			return username
		case adminPasswordEnv:
			return password
		}
		return ""
	}
}

// TestSeedNoDEKDegraded pins the startup contract: sso-only and disabled
// deployments start without a DEK with skips, and generated mode with an
// existing identity also starts without sealing anything new.
func TestSeedNoDEKDegraded(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{auth.BootstrapModeSSOOnly, auth.BootstrapModeDisabled} {
		getenv := noDEKGetenv(mode, "", "")
		if err := SeedAdminBootstrap(context.Background(), &seedStubDB{}, getenv, nil, nil, nil); err != nil {
			t.Fatalf("mode %s: seed without DEK err = %v, want skip", mode, err)
		}
	}

	// Generated mode with an existing identity: no DEK needed, nothing sealed.
	getenv := noDEKGetenv(auth.BootstrapModeGenerated, "", "")
	stub := &seedStubDB{count: 1}
	if err := SeedAdminBootstrap(context.Background(), stub, getenv, nil, nil, nil); err != nil {
		t.Fatalf("generated+existing without DEK err = %v, want sealed_existing", err)
	}
}

// TestSeedGeneratedFreshRequiresDEK pins the one startup that still fails
// without a DEK: generated mode with no existing identity would seal an
// irretrievable credential, so the seed fails closed naming the
// data-encryption key.
func TestSeedGeneratedFreshRequiresDEK(t *testing.T) {
	t.Parallel()
	getenv := noDEKGetenv(auth.BootstrapModeGenerated, "", "")
	err := SeedAdminBootstrap(context.Background(), &seedStubDB{count: 0}, getenv, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "requires a configured data-encryption key") {
		t.Fatalf("generated+fresh without DEK err = %v, want requires-a-configured-data-encryption-key", err)
	}
}

// TestSeedEnvSeededNoDEK pins that an operator-supplied admin credential
// seeds without any DEK: the env path never seals a bootstrap envelope (the
// operator already holds the password).
func TestSeedEnvSeededNoDEK(t *testing.T) {
	// Keep the one-time banner out of test logs.
	previousBannerWriter := bannerWriter
	bannerWriter = io.Discard
	t.Cleanup(func() { bannerWriter = previousBannerWriter })
	getenv := noDEKGetenv(auth.BootstrapModeGenerated, "admin", "operator-supplied-password")
	stub := &seedStubDB{count: 0}
	if err := SeedAdminBootstrap(context.Background(), stub, getenv, nil, nil, nil); err != nil {
		t.Fatalf("env-seeded without DEK err = %v, want nil", err)
	}
	if stub.begins == 0 {
		t.Fatal("env-seeded without DEK ran no transaction, want the bootstrap insert")
	}
	if !seedStubQueriesContain(stub.queries, "FROM tenants") {
		t.Fatalf("startup seed did not reconcile authorization catalog: %#v", stub.queries)
	}
}

func seedStubQueriesContain(queries []string, want string) bool {
	for _, query := range queries {
		if strings.Contains(query, want) {
			return true
		}
	}
	return false
}

// TestIdentityHashBlank pins the blank-input contract shared with the Admin
// API write path.
func TestIdentityHashBlank(t *testing.T) {
	t.Parallel()
	if got := IdentityHash("  "); got != "" {
		t.Fatalf("IdentityHash(blank) = %q, want empty", got)
	}
	if got := IdentityHash("admin"); got == "" || got[:7] != "sha256:" {
		t.Fatalf("IdentityHash(admin) = %q, want sha256: digest", got)
	}
}

// TestSeedAdminPasswordFileUnreadableFailsClosed pins that an unreadable
// ESHU_ADMIN_PASSWORD_FILE aborts startup rather than silently falling through.
func TestSeedAdminPasswordFileUnreadableFailsClosed(t *testing.T) {
	t.Parallel()
	getenv := func(key string) string {
		switch key {
		case "ESHU_AUTH_BOOTSTRAP_MODE":
			return auth.BootstrapModeSSOOnly
		case "ESHU_ADMIN_USERNAME":
			return "admin"
		case "ESHU_ADMIN_PASSWORD":
			return "fallback-ignored"
		case "ESHU_ADMIN_PASSWORD_FILE":
			return "/nonexistent-eshu-admin-password-file"
		default:
			return ""
		}
	}
	err := SeedAdminBootstrap(context.Background(), &seedStubDB{count: 0}, getenv, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "ESHU_ADMIN_PASSWORD_FILE") {
		t.Fatalf("unreadable password file err = %v, want ESHU_ADMIN_PASSWORD_FILE error", err)
	}
}

// TestSeedAdminEmptyPasswordRefusesEnvPath pins that ESHU_ADMIN_USERNAME with
// an empty password never takes the env-seeded branch (bcrypt accepts empty
// passwords, so the guard is security-relevant).
func TestSeedAdminEmptyPasswordRefusesEnvPath(t *testing.T) {
	t.Parallel()
	getenv := noDEKGetenv(auth.BootstrapModeSSOOnly, "admin", "")
	if _, _, ok, err := adminCredentialFromEnv(getenv); err != nil || ok {
		t.Fatalf("adminCredentialFromEnv(empty password) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	stub := &seedStubDB{count: 0}
	if err := SeedAdminBootstrap(context.Background(), stub, getenv, nil, nil, nil); err != nil {
		t.Fatalf("username-without-password in sso-only mode err = %v, want nil", err)
	}
	if seedStubQueriesContain(stub.execs, "INSERT INTO identity_users") {
		t.Fatalf("username-without-password inserted an identity user: %#v", stub.execs)
	}
}

// TestSeedAdminPasswordFilePrecedence pins that a readable password file seeds
// successfully without requiring ESHU_ADMIN_PASSWORD.
func TestSeedAdminPasswordFilePrecedence(t *testing.T) {
	previousBannerWriter := bannerWriter
	bannerWriter = io.Discard
	t.Cleanup(func() { bannerWriter = previousBannerWriter })
	pwFile := filepath.Join(t.TempDir(), "admin.pw")
	if err := os.WriteFile(pwFile, []byte("  file-supplied-password\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	getenv := func(key string) string {
		switch key {
		case "ESHU_AUTH_BOOTSTRAP_MODE":
			return auth.BootstrapModeSSOOnly
		case "ESHU_ADMIN_USERNAME":
			return "admin"
		case "ESHU_ADMIN_PASSWORD_FILE":
			return pwFile
		default:
			return ""
		}
	}
	stub := &seedStubDB{count: 0}
	if err := SeedAdminBootstrap(context.Background(), stub, getenv, nil, nil, nil); err != nil {
		t.Fatalf("password file seed err = %v, want nil", err)
	}
	if !seedStubQueriesContain(stub.execs, "INSERT INTO identity_users") {
		t.Fatalf("password file seed did not insert identity user: %#v", stub.execs)
	}
}

// TestSeedAdminPasswordFileBlankFailsClosed pins that a whitespace-only
// ESHU_ADMIN_PASSWORD_FILE refuses boot rather than silently falling through.
func TestSeedAdminPasswordFileBlankFailsClosed(t *testing.T) {
	t.Parallel()
	pwFile := filepath.Join(t.TempDir(), "blank.pw")
	if err := os.WriteFile(pwFile, []byte("   \n\t "), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	getenv := func(key string) string {
		switch key {
		case "ESHU_AUTH_BOOTSTRAP_MODE":
			return auth.BootstrapModeSSOOnly
		case "ESHU_ADMIN_USERNAME":
			return "admin"
		case "ESHU_ADMIN_PASSWORD_FILE":
			return pwFile
		default:
			return ""
		}
	}
	err := SeedAdminBootstrap(context.Background(), &seedStubDB{count: 0}, getenv, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "ESHU_ADMIN_PASSWORD_FILE") {
		t.Fatalf("blank password file err = %v, want ESHU_ADMIN_PASSWORD_FILE error", err)
	}
}
