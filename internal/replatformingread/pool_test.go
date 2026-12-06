// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package replatformingread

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

const unreachableDSN = "postgres://sentuser:sentpass@/sentdb?sslmode=disable&host=/nonexistent-senthost-dir"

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
		"superuser":   {adminwrite.ErrSuperuser, adminwrite.ReasonSuperuser, "", false},
		"readonly":    {adminwrite.ErrReadOnly, adminwrite.ReasonReadOnly, "", false},
		"auth":        {&pgconn.PgError{Code: "28P01", Message: "sentuser senthost"}, adminwrite.ReasonAuth, "28P01", false},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var got []string
			opts := OpenOptions{
				OnConnectFailure: func(r string) {
					mu.Lock()
					got = append(got, r)
					mu.Unlock()
				},
			}
			if tc.cause != nil {
				opts.Connector = func(inner driver.Connector) driver.Connector {
					return refusingConnector{inner: inner, cause: tc.cause}
				}
			}
			err := connectOnce(t, loadedConfig(t, unreachableDSN), opts)
			if err == nil {
				t.Fatal("want connect refusal")
			}
			requireNoSentinel(t, name, err.Error())
			var ce *ConnectError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %T, want *ConnectError", err)
			}
			if ce.Reason() != tc.reason || ce.SQLState() != tc.sqlState {
				t.Fatalf("ConnectError = (reason=%q state=%q), want (%q, %q)", ce.Reason(), ce.SQLState(), tc.reason, tc.sqlState)
			}
			if tc.notPrimary && !errors.Is(err, adminwrite.ErrNotPrimary) {
				t.Fatalf("errors.Is(ErrNotPrimary) = false for standby")
			}
			if !slices.Equal(got, []string{tc.reason}) {
				t.Fatalf("counted reasons = %v, want [%s]", got, tc.reason)
			}
		})
	}
}

func TestConnectReasonsMatchesAdminwrite(t *testing.T) {
	if !slices.Equal(ConnectReasons(), adminwrite.ConnectReasons()) {
		t.Fatalf("ConnectReasons = %v, want %v", ConnectReasons(), adminwrite.ConnectReasons())
	}
}
