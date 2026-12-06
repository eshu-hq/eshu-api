// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// poolFor loads a session-only Config against the comma-joined socket
// hosts and opens it.
func poolFor(t *testing.T, hosts string) *sql.DB {
	t.Helper()
	dsn := "postgres://u_pin:pw_pin@/db_pin?sslmode=disable&host=" + hosts
	cfg, err := LoadConfig(envMap(map[string]string{SessionDSNEnv: dsn}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	db, ok := pools.DB(Session)
	if !ok {
		t.Fatal("session pool missing")
	}
	return db
}

func connect(t *testing.T, db *sql.DB) (*sql.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return db.Conn(ctx)
}

// TestOpenDoesNotDialUntilFirstUse proves lazy pools: zero accepts after
// Open and after a quiet period, one after the first connection.
func TestOpenDoesNotDialUntilFirstUse(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	db := poolFor(t, f.host())
	time.Sleep(150 * time.Millisecond)
	if got := f.accepts.Load(); got != 0 {
		t.Fatalf("accepts before first use = %d, want 0", got)
	}
	c, err := connect(t, db)
	if err != nil {
		t.Fatalf("first use: %v", err)
	}
	_ = c.Close()
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepts after first use = %d, want 1", got)
	}
	if got := f.queries.Load(); got != 2 {
		t.Fatalf("pin probes = %d, want 2", got)
	}
}

// TestEveryPoolSendsPinnedSearchPath proves, on the wire, that the
// session and audit pools open through the shared adminwrite seam: each
// startup message carries exactly one search_path parameter, public,
// although the DSN asks for other schemas under three key cases.
// application_name is the positive control that the capture reads the
// right connection.
func TestEveryPoolSendsPinnedSearchPath(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	env := map[string]string{}
	for _, p := range All() {
		env[p.DSNEnv()] = "postgres://u_" + string(p) + ":pw@/db?sslmode=disable" +
			"&search_path=dsn_schema&SEARCH_PATH=dsn_upper&Search_Path=dsn_mixed&host=" + f.host()
	}
	cfg, err := LoadConfig(envMap(env))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	for _, p := range All() {
		db, ok := pools.DB(p)
		if !ok {
			t.Fatalf("%s pool missing", p)
		}
		c, err := connect(t, db)
		if err != nil {
			t.Fatalf("%s connect: %v", p, err)
		}
		_ = c.Close()
		got := f.startupFor("u_" + string(p))
		if got["application_name"] != p.AppName() {
			t.Fatalf("%s application_name = %q, want %q", p, got["application_name"], p.AppName())
		}
		var keys []string
		for k := range got {
			if strings.EqualFold(k, "search_path") {
				keys = append(keys, k)
			}
		}
		if len(keys) != 1 || got["search_path"] != "public" {
			sort.Strings(keys)
			t.Fatalf("%s: search_path keys = %v (search_path = %q), want exactly [search_path] = public", p, keys, got["search_path"])
		}
	}
}

// TestPinRefusalsThroughOpenPinned proves the shared adminwrite pin runs
// on these pools and the refusal surfaces as this package's ConnectError.
func TestPinRefusalsThroughOpenPinned(t *testing.T) {
	cases := map[string]struct {
		recovery, readOnly, super string
		sentinel                  error
		reason                    string
	}{
		"standby":   {"t", "on", "off", adminwrite.ErrNotPrimary, adminwrite.ReasonNotPrimary},
		"read only": {"f", "on", "off", adminwrite.ErrReadOnly, adminwrite.ReasonReadOnly},
		"superuser": {"f", "off", "on", adminwrite.ErrSuperuser, adminwrite.ReasonSuperuser},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakePG(t, tc.recovery, tc.readOnly, tc.super)
			_, err := connect(t, poolFor(t, f.host()))
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("err = %v, want %v", err, tc.sentinel)
			}
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != tc.reason || ce.Pool() != Session {
				t.Fatalf("ConnectError = %+v", ce)
			}
		})
	}
}

func TestConnectAuthFailureClassified(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
	_, err := connect(t, poolFor(t, f.host()))
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonAuth || ce.SQLState() != "28P01" {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatal("the driver cause must stay reachable through Unwrap")
	}
	if want := "authwrite: session pool connect failed (reason=auth)"; ce.Error() != want {
		t.Fatalf("Error = %q, want %q", ce.Error(), want)
	}
}

func TestPoolsAccessorsAndSettings(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: "3"}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, ok := pools.DB(Session); ok {
		t.Fatal("an absent pool must have no *sql.DB")
	}
	if _, ok := pools.DB(Audit); !ok {
		t.Fatal("audit pool missing")
	}
	if pools.MaxConns(Audit) != 3 || pools.Stats(Audit).MaxOpenConnections != 3 {
		t.Fatalf("MaxConns = %d, stats max open = %d", pools.MaxConns(Audit), pools.Stats(Audit).MaxOpenConnections)
	}
	if pools.MaxConns(Session) != 0 || pools.Stats(Session) != (sql.DBStats{}) {
		t.Fatal("an absent pool must report zero")
	}
	if got := pools.Configured(); len(got) != 1 || got[0] != Audit {
		t.Fatalf("Configured = %v, want [audit]", got)
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// TestNilPoolsAreSafe pins the telemetry hooks for #513: a nil *Pools
// (flag off, nothing opened) answers zero everywhere and never panics.
func TestNilPoolsAreSafe(t *testing.T) {
	var p *Pools
	if p.Configured() != nil || p.MaxConns(Session) != 0 || p.Stats(Audit) != (sql.DBStats{}) {
		t.Fatal("nil Pools must report zero")
	}
	if _, ok := p.DB(Session); ok {
		t.Fatal("nil Pools must hold no pool")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestOpenEmptyConfigHoldsNoPools(t *testing.T) {
	pools, err := Open(Config{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(pools.Configured()) != 0 || pools.String() != "authwrite.Pools{}" {
		t.Fatalf("empty pools = %v", pools)
	}
	if raw, err := json.Marshal(pools); err != nil || string(raw) != "{}" {
		t.Fatalf("empty json = %q, %v", raw, err)
	}
}

func TestOpenRefusesPoolWithoutConnectionConfig(t *testing.T) {
	if _, err := Open(Config{entries: []poolConfig{{pool: Session, maxConns: 2}}}); err == nil {
		t.Fatal("want an error for a pool without a connection configuration")
	}
}

func TestConnectDeadlineClassified(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withSilent)
	db := poolFor(t, f.host())
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := db.Conn(ctx)
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonTimeout {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
}

func TestOpenWithWrapsConnector(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	cfg, err := LoadConfig(envMap(map[string]string{
		SessionDSNEnv: "postgres://u_pin:pw_pin@/db_pin?sslmode=disable&host=" + f.host(),
	}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	var wrapped int
	pools, err := OpenWith(cfg, func(inner driver.Connector) driver.Connector {
		wrapped++
		return inner
	})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if wrapped != 1 {
		t.Fatalf("connector wrapper invoked %d times, want 1", wrapped)
	}
	db, ok := pools.DB(Session)
	if !ok {
		t.Fatal("Session pool missing")
	}
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}
