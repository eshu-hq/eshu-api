package authread

import (
	"context"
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
}

// TestStore_CloseNilSafe covers the shutdown-only Close legs: nil store
// and store with a nil pool must not panic.
func TestStore_CloseNilSafe(t *testing.T) {
	t.Parallel()

	var nilStore *Store
	nilStore.Close()
	(&Store{}).Close()
}

// TestLoadConfigFromEnv_NilGetenv covers the nil-getenv default leg.
// No t.Parallel: it mutates process env directly.
func TestLoadConfigFromEnv_NilGetenv(t *testing.T) {
	t.Setenv(AuthReadDSNEnv, "")
	if _, err := LoadConfigFromEnv(nil); err == nil {
		t.Fatal("LoadConfigFromEnv(nil) with empty env = nil, want a refusal")
	}
}
