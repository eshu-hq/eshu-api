// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
)

// failingConnector stands in for a connector wrapper that fails every
// connect with text carrying a sentinel.
type failingConnector struct{ inner driver.Connector }

func (c failingConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("wrapped failure for " + sentHost)
}

func (c failingConnector) Driver() driver.Driver { return c.inner.Driver() }

func replayConfig(t *testing.T, dsn string) Config {
	t.Helper()
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): dsn, AuditDSNEnv: dsnFor("audit")}), []Operation{Replay}, WithAuditPool())
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	return cfg
}

// TestWithConnectorReceivesPgxStdlibConnector proves the hook sees the raw
// pgx stdlib connector for every pool, the audit pool included.
func TestWithConnectorReceivesPgxStdlibConnector(t *testing.T) {
	var seen []driver.Connector
	pools, err := Open(replayConfig(t, dsnFor("r")), WithConnector(func(inner driver.Connector) driver.Connector {
		seen = append(seen, inner)
		return inner
	}))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	if len(seen) != 2 {
		t.Fatalf("hook called %d times, want once per pool (2)", len(seen))
	}
	for _, c := range seen {
		if _, ok := c.Driver().(*stdlib.Driver); !ok {
			t.Fatalf("hook got driver %T, want the pgx stdlib driver", c.Driver())
		}
	}
}

// TestWithConnectorRedactionStaysOutermost proves a connect failure from
// the wrapped connector still reaches the caller as a ConnectError with the
// fixed text: the redacting connector sits outside the hook.
func TestWithConnectorRedactionStaysOutermost(t *testing.T) {
	pools, err := Open(replayConfig(t, dsnFor("r")), WithConnector(func(inner driver.Connector) driver.Connector {
		return failingConnector{inner: inner}
	}))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	db, _ := pools.DB(Replay)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = db.Conn(ctx)
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Operation() != Replay || ce.Reason() != ReasonUnavailable {
		t.Fatalf("err = %v, want a replay ConnectError", err)
	}
	if strings.Contains(err.Error(), sentHost) {
		t.Fatalf("connect error leaks the wrapped text: %q", err)
	}
}

func TestWithConnectorNilResultRefusesOpen(t *testing.T) {
	_, err := Open(replayConfig(t, dsnFor("r")), WithConnector(func(driver.Connector) driver.Connector { return nil }))
	if err == nil {
		t.Fatal("a hook that returns no connector must refuse Open")
	}
}

func TestOpenOptionsNilAreIgnored(t *testing.T) {
	pools, err := Open(replayConfig(t, dsnFor("r")), nil, WithConnector(nil))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	if _, ok := pools.DB(Replay); !ok {
		t.Fatal("replay pool missing")
	}
}

// TestOpenAuditWithoutConnectionConfigClosesBuiltPools pins the unwind: an
// audit entry with no connection configuration fails Open after the
// operation pools were built, and Open closes them.
func TestOpenAuditWithoutConnectionConfigClosesBuiltPools(t *testing.T) {
	cfg := replayConfig(t, dsnFor("r"))
	cfg.audit = &opConfig{op: auditPool, maxConns: 2}
	if _, err := Open(cfg); err == nil || !strings.Contains(err.Error(), "audit has no connection configuration") {
		t.Fatalf("Open error = %v, want the audit configuration refusal", err)
	}
	cfg = replayConfig(t, dsnFor("r"))
	cfg.ops = append(cfg.ops, opConfig{op: Skip, maxConns: 2})
	if _, err := Open(cfg); err == nil {
		t.Fatal("an operation without a connection configuration must refuse Open")
	}
}
