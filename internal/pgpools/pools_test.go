// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func mustConfig(t *testing.T, env map[string]string) Config {
	t.Helper()
	cfg, err := LoadConfig(envOf(env))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func fakeEnv(t *testing.T, f *fakePG) map[string]string {
	t.Helper()
	return map[string]string{
		ReadDSNEnv:       fmt.Sprintf("host=%s user=reader dbname=core sslmode=disable", f.host()),
		AuthWriteDSNEnv:  fmt.Sprintf("host=%s user=authw dbname=core sslmode=disable", f.host()),
		AdminWriteDSNEnv: fmt.Sprintf("host=%s user=adminw dbname=core sslmode=disable", f.host()),
		AuditWriteDSNEnv: fmt.Sprintf("host=%s user=auditw dbname=core sslmode=disable", f.host()),
	}
}

func TestOpenIsLazyAndPinned(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	pools, err := Open(mustConfig(t, fakeEnv(t, f)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	if got := f.accepts.Load(); got != 0 {
		t.Fatalf("Open dialed %d times, want lazy 0", got)
	}
	if got := pools.Configured(); len(got) != 4 {
		t.Fatalf("Configured = %v", got)
	}
	if pools.PerReplicaConns() != 24 || pools.MaxConns(Read) != 12 {
		t.Fatalf("ceilings: per-replica %d read %d", pools.PerReplicaConns(), pools.MaxConns(Read))
	}
	db, ok := pools.DB(Read)
	if !ok {
		t.Fatal("read pool missing")
	}
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("ping primary: %v", err)
	}
	startup := f.startupFor("reader")
	if startup["search_path"] != "public" || startup["application_name"] != "eshu-api-read" {
		t.Errorf("startup params = %v, want forced search_path and app name", startup)
	}
	stats := pools.Stats(Read)
	if stats.MaxOpenConnections != 12 {
		t.Errorf("Stats.MaxOpenConnections = %d, want 12", stats.MaxOpenConnections)
	}
	if _, ok := pools.DB(Role("nope")); ok {
		t.Error("invalid role must not resolve")
	}
	audit, ok := pools.AuditOr(AuthWrite)
	if !ok {
		t.Fatal("AuditOr must resolve")
	}
	direct, _ := pools.DB(AuditWrite)
	if audit != direct {
		t.Error("AuditOr must prefer the audit pool when configured")
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("second Close must be safe: %v", err)
	}
}

func TestAuditOrFallbackAndNilPools(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	env := fakeEnv(t, f)
	delete(env, AuditWriteDSNEnv)
	pools, err := Open(mustConfig(t, env), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	got, ok := pools.AuditOr(AdminWrite)
	want, _ := pools.DB(AdminWrite)
	if !ok || got != want {
		t.Error("AuditOr must fall back when no audit pool is configured")
	}
	if pools.PerReplicaConns() != 22 {
		t.Errorf("per-replica without audit = %d, want 22", pools.PerReplicaConns())
	}
	var nilPools *Pools
	if _, ok := nilPools.DB(Read); ok {
		t.Error("nil pools DB must miss")
	}
	if _, ok := nilPools.AuditOr(Read); ok {
		t.Error("nil pools AuditOr must miss")
	}
	if nilPools.Configured() != nil || nilPools.MaxConns(Read) != 0 || nilPools.PerReplicaConns() != 0 {
		t.Error("nil pools accessors must zero")
	}
	if nilPools.Stats(Read).MaxOpenConnections != 0 {
		t.Error("nil pools Stats must zero")
	}
	if err := nilPools.Close(); err != nil {
		t.Errorf("nil Close: %v", err)
	}
}

func TestOpenEmptyConfig(t *testing.T) {
	t.Parallel()
	pools, err := Open(Config{}, OpenOptions{})
	if err != nil || len(pools.Configured()) != 0 {
		t.Fatalf("empty Open = (%v, %v)", pools, err)
	}
	if err := pools.Close(); err != nil {
		t.Fatal(err)
	}
	// A hand-built config without a parsed conn refuses.
	broken := Config{entries: []roleConfig{{role: Read, maxConns: 12}}}
	if _, err := Open(broken, OpenOptions{}); err == nil {
		t.Fatal("conn-less entry must refuse")
	}
}

func TestPinRefusals(t *testing.T) {
	cases := []struct {
		name             string
		recovery, ro, su string
		sentinel         error
		reason           string
	}{
		{"superuser", "f", "off", "on", ErrSuperuser, ReasonSuperuser},
		{"standby", "t", "off", "off", ErrNotPrimary, ReasonNotPrimary},
		{"read only", "f", "on", "off", ErrReadOnly, ReasonReadOnly},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakePG(t, tc.recovery, tc.ro, tc.su)
			var failed atomic.Int32
			var gotRole Role
			var gotReason string
			pools, err := Open(mustConfig(t, fakeEnv(t, f)), OpenOptions{
				OnConnectFailure: func(role Role, reason string) {
					failed.Add(1)
					gotRole, gotReason = role, reason
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = pools.Close() }()
			db, _ := pools.DB(Read)
			err = db.PingContext(context.Background())
			if err == nil {
				t.Fatal("ping must refuse")
			}
			if !errors.Is(err, tc.sentinel) {
				t.Errorf("err = %v, want sentinel %v in chain", err, tc.sentinel)
			}
			var ce *ConnectError
			if !errors.As(err, &ce) {
				t.Fatalf("err %T is not a ConnectError", err)
			}
			if ce.Role() != Read || ce.Reason() != tc.reason || ce.SQLState() != "" {
				t.Errorf("ConnectError = role %s reason %s state %q", ce.Role(), ce.Reason(), ce.SQLState())
			}
			if !errors.Is(ce.Unwrap(), ce.Unwrap()) || ce.Unwrap() == nil {
				t.Error("Unwrap must carry the cause")
			}
			if strings.Contains(ce.Error(), f.host()) || strings.Contains(ce.Error(), "reader@") {
				t.Errorf("ConnectError text leaks the DSN: %q", ce.Error())
			}
			if failed.Load() == 0 || gotRole != Read || gotReason != tc.reason {
				t.Errorf("observer = %d %s %s", failed.Load(), gotRole, gotReason)
			}
			if tc.name == "superuser" && f.queries.Load() != 0 {
				t.Errorf("superuser refusal must cost no query, saw %d", f.queries.Load())
			}
		})
	}
}

func TestPinAuthAndTimeout(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
	pools, err := Open(mustConfig(t, fakeEnv(t, f)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	db, _ := pools.DB(AuthWrite)
	err = db.PingContext(context.Background())
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonAuth || ce.SQLState() != "28P01" {
		t.Fatalf("auth refusal = %v", err)
	}

	silent := newFakePG(t, "f", "off", "off", withSilent)
	pools2, err := Open(mustConfig(t, fakeEnv(t, silent)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools2.Close() }()
	db2, _ := pools2.DB(Read)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err = db2.PingContext(ctx)
	var ce2 *ConnectError
	if !errors.As(err, &ce2) || (ce2.Reason() != ReasonTimeout && ce2.Reason() != ReasonCanceled) {
		t.Fatalf("silent server = %v, want timeout-class ConnectError", err)
	}
}

func TestSearchPathForcingAndConnConfig(t *testing.T) {
	t.Parallel()
	parsed, err := pgx.ParseConfig("host=/tmp user=u dbname=d sslmode=disable search_path=private SEARCH_PATH=sneaky application_name=custom connect_timeout=9")
	if err != nil {
		t.Fatal(err)
	}
	cc := PinnedConnConfig("eshu-api-read", parsed)
	if cc == parsed {
		t.Fatal("PinnedConnConfig must copy")
	}
	if cc.RuntimeParams["search_path"] != "public" {
		t.Errorf("search_path = %q", cc.RuntimeParams["search_path"])
	}
	for k := range cc.RuntimeParams {
		if strings.EqualFold(k, "search_path") && k != "search_path" {
			t.Errorf("variant search_path key %q survived", k)
		}
	}
	if cc.RuntimeParams["application_name"] != "custom" {
		t.Error("an explicit application_name must win")
	}
	if cc.ConnectTimeout != 9*time.Second {
		t.Errorf("explicit connect timeout = %v", cc.ConnectTimeout)
	}
	if parsed.RuntimeParams["search_path"] != "private" {
		t.Error("the caller's config must not be mutated")
	}
	if PinnedConnConfig("x", nil) != nil {
		t.Error("nil parsed must return nil")
	}
	bare, err := pgx.ParseConfig("host=/tmp user=u dbname=d sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	cc = connConfigFor("eshu-api-read", bare)
	if cc.RuntimeParams["application_name"] != "eshu-api-read" || cc.ConnectTimeout != connectTimeout {
		t.Errorf("defaults not filled: %v %v", cc.RuntimeParams["application_name"], cc.ConnectTimeout)
	}
	if cc.ValidateConnect == nil {
		t.Error("the pin validator must be installed")
	}
	// pinRefusal passes non-matching errors through unchanged.
	other := errors.New("transport")
	if pinRefusal(ErrNotPrimary, pgconn.ErrStandbyConnection, other) != other {
		t.Error("pinRefusal must pass transport errors through")
	}
	wrapped := pinRefusal(ErrNotPrimary, pgconn.ErrStandbyConnection, pgconn.ErrStandbyConnection)
	if !errors.Is(wrapped, ErrNotPrimary) || !errors.Is(wrapped, pgconn.ErrStandbyConnection) {
		t.Errorf("pinRefusal must keep both matchable: %v", wrapped)
	}
	// A DSN validator runs after the pin checks: connect through the
	// fake primary with a parsed validator that refuses.
	f := newFakePG(t, "f", "off", "off")
	parsed2, err := pgx.ParseConfig(fmt.Sprintf("host=%s user=u dbname=core sslmode=disable", f.host()))
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("dsn validator refusal")
	parsed2.ValidateConnect = func(context.Context, *pgconn.PgConn) error { return sentinel }
	db := OpenPinned(parsed2, "app", 2, nil)
	defer func() { _ = db.Close() }()
	if err := db.PingContext(context.Background()); !errors.Is(err, sentinel) {
		t.Errorf("dsn validator must run: %v", err)
	}
}

func TestConnectorHookAndSpanName(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	cfg := mustConfig(t, fakeEnv(t, f))
	if _, err := Open(cfg, OpenOptions{Connector: func(driver.Connector) driver.Connector { return nil }}); err == nil {
		t.Fatal("a nil-returning hook must fail Open")
	}
	var hooked atomic.Int32
	pools, err := Open(cfg, OpenOptions{
		ReadSpanName: "pg read test",
		Connector: func(c driver.Connector) driver.Connector {
			hooked.Add(1)
			return c
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	if hooked.Load() != 4 {
		t.Errorf("hook ran %d times, want once per pool", hooked.Load())
	}
	db, _ := pools.DB(Read)
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("span-wrapped pool must still connect: %v", err)
	}
	// OpenPinnedWith surfaces the same hook failure.
	parsed, err := pgx.ParseConfig("host=/tmp user=u dbname=d sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPinnedWith(parsed, "app", 2, nil, func(driver.Connector) driver.Connector { return nil }); err == nil {
		t.Fatal("OpenPinnedWith nil hook must fail")
	}
	db2, err := OpenPinnedWith(parsed, "app", 3, nil, nil)
	if err != nil || db2.Stats().MaxOpenConnections != 3 {
		t.Fatalf("OpenPinnedWith = (%v, %v)", db2, err)
	}
	_ = db2.Close()
}

func TestConnectReasonClassification(t *testing.T) {
	t.Parallel()
	reasons := ConnectReasons()
	if len(reasons) != 9 || reasons[0] != ReasonCanceled || reasons[8] != ReasonUnavailable {
		t.Fatalf("ConnectReasons = %v", reasons)
	}
	reasons[0] = "x"
	if ConnectReasons()[0] == "x" {
		t.Fatal("ConnectReasons must return a copy")
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"canceled", context.Canceled, ReasonCanceled},
		{"deadline", context.DeadlineExceeded, ReasonTimeout},
		{"wrapped deadline", fmt.Errorf("dial: %w", context.DeadlineExceeded), ReasonTimeout},
		{"superuser", ErrSuperuser, ReasonSuperuser},
		{"not primary", fmt.Errorf("x: %w", ErrNotPrimary), ReasonNotPrimary},
		{"read only", ErrReadOnly, ReasonReadOnly},
		{"unavailable", errors.New("boom"), ReasonUnavailable},
		{"nil", nil, ReasonUnavailable},
	}
	for _, tc := range cases {
		if got, state := ConnectReason(tc.err); got != tc.want || state != "" {
			t.Errorf("%s: ConnectReason = (%q, %q), want %q", tc.name, got, state, tc.want)
		}
	}
	// Typed network refusals classify by type, never by text.
	if got, _ := ConnectReason(refusedErr()); got != ReasonRefused {
		t.Errorf("refused = %q", got)
	}
	if got, _ := ConnectReason(&netDNSError); got != ReasonDNS {
		t.Errorf("dns = %q", got)
	}
	pg := &pgconn.PgError{Code: "28000", Message: "no"}
	if got, state := ConnectReason(pg); got != ReasonAuth || state != "28000" {
		t.Errorf("pg auth = (%q, %q)", got, state)
	}
	pgOther := &pgconn.PgError{Code: "08006"}
	if got, state := ConnectReason(pgOther); got != ReasonUnavailable || state != "08006" {
		t.Errorf("pg other = (%q, %q)", got, state)
	}
	ce := newConnectError(AdminWrite, errors.New("raw postgres://secret"))
	if ce.Error() != "pgpools: admin_write connect failed (reason=unavailable)" {
		t.Errorf("ConnectError text = %q", ce.Error())
	}
	// A nil-returning wrap passes the driver error through.
	rc := redactingConnector{wrap: func(error) error { return nil }, inner: failConnector{err: errOther}}
	if _, err := rc.Connect(context.Background()); err != errOther {
		t.Errorf("nil wrap result must pass through: %v", err)
	}
	rc2 := redactingConnector{inner: failConnector{err: errOther}}
	if _, err := rc2.Connect(context.Background()); err != errOther {
		t.Errorf("absent wrap must pass through: %v", err)
	}
	if rc2.Driver() == nil {
		t.Error("Driver must forward")
	}
}
