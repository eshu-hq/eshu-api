// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeflowread

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// unreachablePoolDSN names a unix socket directory that does not exist,
// so a connect fails at once and spends no TCP port (the failureread
// precedent).
const unreachablePoolDSN = "postgres://sentuser:sentpass@/sentdb?sslmode=disable&host=/nonexistent-codeflowread-dir"

// refusingPoolConnector fails every connect with cause.
type refusingPoolConnector struct {
	inner driver.Connector
	cause error
}

func (c refusingPoolConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, c.cause
}
func (c refusingPoolConnector) Driver() driver.Driver { return c.inner.Driver() }

func loadedPoolConfig(t *testing.T, dsn string) Config {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: dsn, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// connectOnce takes one connection from a fresh Open over cfg and opts.
func connectOnce(t *testing.T, cfg Config, opts OpenOptions) error {
	t.Helper()
	db, err := Open(cfg, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

// TestOpenHookPassthroughAndRefusal pins the connector hook legs: a
// hook that returns its inner opens lazily at the ceiling over the pgx
// stdlib connector, and a hook that returns nil refuses Open.
func TestOpenHookPassthroughAndRefusal(t *testing.T) {
	t.Parallel()

	var seen driver.Connector
	db, err := Open(loadedPoolConfig(t, unreachablePoolDSN), OpenOptions{Connector: func(inner driver.Connector) driver.Connector {
		seen = inner
		return inner
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, ok := seen.Driver().(*stdlib.Driver); !ok {
		t.Fatalf("hook got %T, want the pgx stdlib connector", seen)
	}
	if st := db.Stats(); st.MaxOpenConnections != 3 || st.OpenConnections != 0 {
		t.Fatalf("stats = %+v, want ceiling 3 and no connection at open", st)
	}

	if _, err := Open(loadedPoolConfig(t, unreachablePoolDSN), OpenOptions{Connector: func(driver.Connector) driver.Connector { return nil }}); err == nil {
		t.Fatal("a hook that returns no connector must refuse Open")
	}
}

// TestConnectFailuresAreRedactedAndCounted pins the connect-error legs:
// an unreachable pool, a standby pin refusal, and a login failure each
// surface the fixed redacted text (never user, host, or database), the
// closed reason, the SQLSTATE when the cause carries one, standby
// classification behind Unwrap, and exactly one closed-reason count.
func TestConnectFailuresAreRedactedAndCounted(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		cause      error
		reason     string
		sqlState   string
		notPrimary bool
	}{
		"unreachable": {nil, adminwrite.ReasonUnavailable, "", false},
		"standby":     {fmt.Errorf("pin: %w", adminwrite.ErrNotPrimary), adminwrite.ReasonNotPrimary, "", true},
		"login":       {&pgconn.PgError{Code: "28P01", Message: "password authentication failed for user sentuser"}, adminwrite.ReasonAuth, "28P01", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var counted []string
			opts := OpenOptions{OnConnectFailure: func(reason string) {
				mu.Lock()
				defer mu.Unlock()
				counted = append(counted, reason)
			}}
			if tc.cause != nil {
				opts.Connector = func(inner driver.Connector) driver.Connector {
					return refusingPoolConnector{inner: inner, cause: tc.cause}
				}
			}
			err := connectOnce(t, loadedPoolConfig(t, unreachablePoolDSN), opts)
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != tc.reason || ce.SQLState() != tc.sqlState {
				t.Fatalf("err = %v, want a ConnectError reason=%s sqlstate=%q", err, tc.reason, tc.sqlState)
			}
			requireNoSentinel(t, "connect error", err.Error())
			if want := "codeflowread: reader connect failed (reason=" + tc.reason + ")"; err.Error() != want {
				t.Fatalf("text = %q, want %q", err.Error(), want)
			}
			if errors.Is(err, adminwrite.ErrNotPrimary) != tc.notPrimary || ce.Unwrap() == nil {
				t.Fatalf("cause visibility wrong for %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(counted, []string{tc.reason}) {
				t.Fatalf("counted = %v, want one %s", counted, tc.reason)
			}
		})
	}
}

// TestConnectFailureWithoutCounterStillRedacts pins the nil-counter leg:
// without OnConnectFailure the pool still refuses with the same redacted
// ConnectError instead of the driver text.
func TestConnectFailureWithoutCounterStillRedacts(t *testing.T) {
	t.Parallel()

	err := connectOnce(t, loadedPoolConfig(t, unreachablePoolDSN), OpenOptions{})
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() == "" || ce.SQLState() != "" {
		t.Fatalf("err = %v, want a redacted ConnectError with an empty SQLSTATE", err)
	}
	requireNoSentinel(t, "connect error", err.Error())
}
