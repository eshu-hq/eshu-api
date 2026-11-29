// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestClassifyOrder(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		state string
		want  string
	}{
		{"canceled beats superuser", fmt.Errorf("%w: %w", context.Canceled, ErrSuperuser), "", ReasonCanceled},
		{"deadline beats not primary", fmt.Errorf("%w: %w", context.DeadlineExceeded, ErrNotPrimary), "", ReasonTimeout},
		{"superuser beats auth", ErrSuperuser, "28000", ReasonSuperuser},
		{"not primary", ErrNotPrimary, "", ReasonNotPrimary},
		{"read only", ErrReadOnly, "", ReasonReadOnly},
		{"auth class", errors.New("x"), "28P01", ReasonAuth},
		{"other sqlstate", errors.New("x"), "57P03", ReasonUnavailable},
		{"plain failure", errors.New("x"), "", ReasonUnavailable},
	}
	for _, tc := range cases {
		if got := classify(tc.err, tc.state); got != tc.want {
			t.Errorf("%s: classify = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestConnectErrorAccessorsAndText(t *testing.T) {
	cause := &pgconn.PgError{Code: "28P01", Message: "password authentication failed for user \"leak_user\""}
	e := newConnectError(Backfill, cause)
	if e.Operation() != Backfill || e.Reason() != ReasonAuth || e.SQLState() != "28P01" {
		t.Fatalf("accessors = %s %s %s", e.Operation(), e.Reason(), e.SQLState())
	}
	if want := "adminwrite: backfill writer connect failed (reason=auth)"; e.Error() != want {
		t.Fatalf("Error = %q, want %q", e.Error(), want)
	}
	var pgErr *pgconn.PgError
	if !errors.As(e, &pgErr) || !errors.Is(e, cause) {
		t.Fatal("cause must stay reachable through Unwrap")
	}
}

func TestConnectAuthFailureClassified(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
	_, err := connect(t, poolFor(t, f.host(), ""))
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonAuth || ce.SQLState() != "28P01" {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
}

func TestConnectUnavailableClassified(t *testing.T) {
	_, err := connect(t, poolFor(t, t.TempDir(), "")) // no socket in the directory
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonUnavailable {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
}

func TestConnectContextDeadlineClassified(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withSilent)
	db := poolFor(t, f.host(), "")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := db.Conn(ctx)
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonTimeout {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
}

func TestConnectDSNTimeoutClassified(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withSilent)
	db := poolFor(t, f.host(), "&connect_timeout=1")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := db.Conn(ctx)
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonTimeout {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
}

func TestConnectCanceledClassified(t *testing.T) {
	f := newFakePG(t, "f", "off", "off", withSilent)
	db := poolFor(t, f.host(), "")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	_, err := db.Conn(ctx)
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonCanceled {
		t.Fatalf("err = %v (%+v)", err, ce)
	}
}
