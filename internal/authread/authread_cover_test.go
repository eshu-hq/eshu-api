package authread

import (
	"context"
	"errors"
	"testing"
)

// TestNewStore_FailClosedLegs covers the no-database refusal legs of
// NewStore: empty DSN, oversized ceiling, and unparseable DSN all fail
// without opening a pool. The ping leg is covered by the live-scratch
// test when ESHU_TEST_PG_DSN is set.
func TestNewStore_FailClosedLegs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	if _, err := NewStore(ctx, Config{}); err == nil {
		t.Fatal("NewStore with empty DSN = nil, want a refusal")
	}
	if _, err := NewStore(ctx, Config{DSN: "postgres://127.0.0.1:1/eshu?sslmode=disable", MaxConns: -1}); err == nil {
		t.Fatal("NewStore with negative ceiling = nil, want a refusal")
	}
	if _, err := NewStore(ctx, Config{DSN: "://bad-dsn"}); err == nil {
		t.Fatal("NewStore with unparseable DSN = nil, want a refusal")
	}
	if _, err := NewStore(ctx, Config{DSN: "postgres://127.0.0.1:1/eshu?sslmode=disable"}); err == nil {
		t.Fatal("NewStore with refused endpoint = nil, want a dial/ping refusal")
	}
}

// TestStore_CloseNilSafe covers the shutdown-only Close legs: nil store
// and store with a nil pool must not panic.
func TestStore_CloseNilSafe(t *testing.T) {
	t.Parallel()

	var nilStore *Store
	nilStore.Close()
	(&Store{}).Close()
	NewStoreFromPool(&fakeAuthPool{}).Close()
}

// TestStore_ScanAndRowsErrFailClosed covers the mid-scan failure legs: a
// Scan error and a terminal rows.Err() both fail the listing with no
// span, proving partial reads never surface as success.
func TestStore_ScanAndRowsErrFailClosed(t *testing.T) {
	t.Parallel()

	scanFail := NewStoreFromPool(&fakeAuthPool{
		rows: &fakeAuthRows{ids: []string{"a"}, kinds: []string{"oidc"}, scanErr: errors.New("fake scan boom")},
	})
	if _, err := scanFail.ListLoginProviders(context.Background(), "tenant_a"); err == nil {
		t.Fatal("ListLoginProviders on scan failure = nil, want an error")
	}
	rowsFail := NewStoreFromPool(&fakeAuthPool{
		rows: &fakeAuthRows{ids: []string{"a"}, kinds: []string{"oidc"}, rowsErr: errors.New("fake rows boom")},
	})
	if _, err := rowsFail.ListLoginProviders(context.Background(), "tenant_a"); err == nil {
		t.Fatal("ListLoginProviders on rows error = nil, want an error")
	}
}

// TestLoadConfigFromEnv_NilGetenv covers the nil-getenv default leg.
// No t.Parallel: it mutates process env directly.
func TestLoadConfigFromEnv_NilGetenv(t *testing.T) {
	t.Setenv(AuthReadDSNEnv, "")
	if _, err := LoadConfigFromEnv(nil); err == nil {
		t.Fatal("LoadConfigFromEnv(nil) with empty env = nil, want a refusal")
	}
}
