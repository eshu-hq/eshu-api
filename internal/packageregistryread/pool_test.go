// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packageregistryread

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

// unreachableDSN names a unix socket directory that does not exist, so a
// connect fails at once and spends no TCP port.
const unreachableDSN = "postgres://sentuser:sentpass@/sentdb?sslmode=disable&host=/nonexistent-senthost-dir"

// refusingConnector fails every connect with cause.
type refusingConnector struct {
	inner driver.Connector
	cause error
}

func (c refusingConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.cause }
func (c refusingConnector) Driver() driver.Driver                        { return c.inner.Driver() }

func loadedConfig(t *testing.T, dsn string) Config {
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

func TestOpenRefusesAnAbsentConfig(t *testing.T) {
	if db, err := Open(Config{}, OpenOptions{}); err == nil || db != nil {
		t.Fatalf("Open(absent) = (%v, %v), want a refusal", db, err)
	}
}

func TestOpenIsLazySizedAndHooked(t *testing.T) {
	var seen driver.Connector
	db, err := Open(loadedConfig(t, unreachableDSN), OpenOptions{Connector: func(inner driver.Connector) driver.Connector {
		seen = inner
		return inner
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, ok := seen.Driver().(*stdlib.Driver); !ok {
		t.Fatalf("hook got %T, want the pgx stdlib connector", seen.Driver())
	}
	if st := db.Stats(); st.MaxOpenConnections != 3 || st.OpenConnections != 0 {
		t.Fatalf("stats = %+v, want ceiling 3 and no connection at open", st)
	}
}

func TestOpenRefusesAHookWithoutConnector(t *testing.T) {
	_, err := Open(loadedConfig(t, unreachableDSN), OpenOptions{Connector: func(driver.Connector) driver.Connector { return nil }})
	if err == nil {
		t.Fatal("a hook that returns no connector must refuse Open")
	}
}

func TestConnectFailuresAreRedactedAndCounted(t *testing.T) {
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
			var mu sync.Mutex
			var counted []string
			opts := OpenOptions{OnConnectFailure: func(reason string) {
				mu.Lock()
				defer mu.Unlock()
				counted = append(counted, reason)
			}}
			if tc.cause != nil {
				opts.Connector = func(inner driver.Connector) driver.Connector {
					return refusingConnector{inner: inner, cause: tc.cause}
				}
			}
			err := connectOnce(t, loadedConfig(t, unreachableDSN), opts)
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != tc.reason || ce.SQLState() != tc.sqlState {
				t.Fatalf("err = %v, want a ConnectError reason=%s sqlstate=%q", err, tc.reason, tc.sqlState)
			}
			requireNoSentinel(t, "connect error", err.Error())
			if want := "packageregistryread: reader connect failed (reason=" + tc.reason + ")"; err.Error() != want {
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

func TestConnectReasonsAreTheClosedSet(t *testing.T) {
	got := ConnectReasons()
	if !slices.Equal(got, adminwrite.ConnectReasons()) || !slices.Contains(got, adminwrite.ReasonNotPrimary) {
		t.Fatalf("ConnectReasons = %v", got)
	}
	got[0] = "mutated"
	if ConnectReasons()[0] == "mutated" {
		t.Fatal("ConnectReasons must return a copy")
	}
}
