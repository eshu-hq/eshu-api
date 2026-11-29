// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// poolFor loads a one-operation Config against the comma-joined socket
// hosts and opens it.
func poolFor(t *testing.T, hosts string, extraQuery string) *sql.DB {
	t.Helper()
	dsn := "postgres://u_pin:pw_pin@/db_pin?sslmode=disable&host=" + hosts + extraQuery
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): dsn}), []Operation{Replay})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	db, ok := pools.DB(Replay)
	if !ok {
		t.Fatal("replay pool missing")
	}
	return db
}

func connect(t *testing.T, db *sql.DB) (*sql.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return db.Conn(ctx)
}

func TestPrimaryAccepted(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	c, err := connect(t, poolFor(t, f.host(), ""))
	if err != nil {
		t.Fatalf("primary refused: %v", err)
	}
	_ = c.Close()
	if got := f.queries.Load(); got != 2 {
		t.Fatalf("validation queries = %d, want 2", got)
	}
}

func TestStandbyRefused(t *testing.T) {
	f := newFakePG(t, "t", "on", "off")
	_, err := connect(t, poolFor(t, f.host(), ""))
	if !errors.Is(err, ErrNotPrimary) || !errors.Is(err, pgconn.ErrStandbyConnection) {
		t.Fatalf("standby err = %v, want ErrNotPrimary", err)
	}
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonNotPrimary || ce.Operation() != Replay {
		t.Fatalf("ConnectError = %+v", ce)
	}
}

func TestReadOnlyPrimaryRefused(t *testing.T) {
	f := newFakePG(t, "f", "on", "off")
	_, err := connect(t, poolFor(t, f.host(), ""))
	if !errors.Is(err, ErrReadOnly) || !errors.Is(err, pgconn.ErrReadOnlyConnection) {
		t.Fatalf("read-only err = %v, want ErrReadOnly", err)
	}
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonReadOnly {
		t.Fatalf("ConnectError = %+v", ce)
	}
}

func TestSuperuserRefusedWithoutQueries(t *testing.T) {
	f := newFakePG(t, "f", "off", "on")
	_, err := connect(t, poolFor(t, f.host(), ""))
	if !errors.Is(err, ErrSuperuser) {
		t.Fatalf("superuser err = %v, want ErrSuperuser", err)
	}
	if got := f.queries.Load(); got != 0 {
		t.Fatalf("superuser refusal ran %d queries, want 0", got)
	}
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonSuperuser {
		t.Fatalf("ConnectError = %+v", ce)
	}
}

// TestAbsentSuperuserParameterPasses pins the pooler caveat: an absent
// is_superuser value passes the superuser check.
func TestAbsentSuperuserParameterPasses(t *testing.T) {
	f := newFakePG(t, "f", "off", "")
	c, err := connect(t, poolFor(t, f.host(), ""))
	if err != nil {
		t.Fatalf("absent parameter refused: %v", err)
	}
	_ = c.Close()
}

// TestMultiHostFallsThroughToPrimary proves the pin is forced in code: the
// DSN carries no target_session_attrs, yet the standby is skipped.
func TestMultiHostFallsThroughToPrimary(t *testing.T) {
	standby := newFakePG(t, "t", "on", "off")
	primary := newFakePG(t, "f", "off", "off")
	c, err := connect(t, poolFor(t, standby.host()+","+primary.host(), ""))
	if err != nil {
		t.Fatalf("multi-host: %v", err)
	}
	_ = c.Close()
	if standby.accepts.Load() == 0 || primary.accepts.Load() == 0 {
		t.Fatalf("accepts standby=%d primary=%d, want both dialed", standby.accepts.Load(), primary.accepts.Load())
	}
}

func TestAllStandbyStillClassifiesNotPrimary(t *testing.T) {
	a := newFakePG(t, "t", "on", "off")
	b := newFakePG(t, "t", "on", "off")
	_, err := connect(t, poolFor(t, a.host()+","+b.host(), ""))
	if !errors.Is(err, ErrNotPrimary) {
		t.Fatalf("err = %v, want ErrNotPrimary", err)
	}
}

// TestDSNValidatorStillRuns proves the DSN's own validator runs after the
// pin: target_session_attrs=read-only conflicts with the forced read-write
// pin, so every primary is refused by the DSN's validator.
func TestDSNValidatorStillRuns(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	_, err := connect(t, poolFor(t, f.host(), "&target_session_attrs=read-only"))
	if !errors.Is(err, pgconn.ErrReadWriteConnection) {
		t.Fatalf("err = %v, want the DSN validator's refusal", err)
	}
}

func TestPinOrderStandbyBeforeReadOnly(t *testing.T) {
	f := newFakePG(t, "t", "on", "off")
	_, err := connect(t, poolFor(t, f.host(), ""))
	if errors.Is(err, ErrReadOnly) {
		t.Fatalf("standby must report not_primary first, got %v", err)
	}
}

// TestPinRefusalPassesTransportErrorsThrough: a probe that fails for a
// reason other than the refusal is not relabeled as a refusal.
func TestPinRefusalPassesTransportErrorsThrough(t *testing.T) {
	boom := errors.New("probe transport failed")
	got := pinRefusal(ErrNotPrimary, pgconn.ErrStandbyConnection, boom)
	if got != boom || errors.Is(got, ErrNotPrimary) {
		t.Fatalf("got %v, want the original error", got)
	}
}
