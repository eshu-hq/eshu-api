// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// wrapped is the error a test wrap function returns, so the test can
// prove OpenPinned routed the connect error through the caller's wrap.
type wrapped struct{ cause error }

func (w *wrapped) Error() string { return "wrapped connect failure" }
func (w *wrapped) Unwrap() error { return w.cause }

func parsedFor(t *testing.T, host string) *pgx.ConnConfig {
	t.Helper()
	cc, err := pgx.ParseConfig("postgres://u_pin:pw_pin@/db_pin?sslmode=disable&host=" + host)
	if err != nil {
		t.Fatal(err)
	}
	return cc
}

// TestOpenPinnedIsLazyAndSized proves the exported seam never dials at
// open time and applies the caller's ceiling.
func TestOpenPinnedIsLazyAndSized(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	db := OpenPinned(parsedFor(t, f.host()), "eshu-api-test", 3, nil)
	t.Cleanup(func() { _ = db.Close() })
	time.Sleep(150 * time.Millisecond)
	if got := f.accepts.Load(); got != 0 {
		t.Fatalf("accepts before first use = %d, want 0", got)
	}
	if got := db.Stats().MaxOpenConnections; got != 3 {
		t.Fatalf("MaxOpenConnections = %d, want 3", got)
	}
	c, err := connect(t, db)
	if err != nil {
		t.Fatalf("primary refused: %v", err)
	}
	_ = c.Close()
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepts after first use = %d, want 1", got)
	}
}

// TestOpenPinnedForcesPinAndWraps proves the pin runs on a pool opened
// through the seam and that every connect error goes through wrap.
func TestOpenPinnedForcesPinAndWraps(t *testing.T) {
	cases := map[string]struct {
		recovery, readOnly, super string
		want                      error
	}{
		"standby":   {"t", "on", "off", ErrNotPrimary},
		"read only": {"f", "on", "off", ErrReadOnly},
		"superuser": {"f", "off", "on", ErrSuperuser},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakePG(t, tc.recovery, tc.readOnly, tc.super)
			calls := 0
			db := OpenPinned(parsedFor(t, f.host()), "eshu-api-test", 2, func(err error) error {
				calls++
				return &wrapped{cause: err}
			})
			t.Cleanup(func() { _ = db.Close() })
			_, err := connect(t, db)
			var w *wrapped
			if !errors.As(err, &w) || !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want a wrapped %v", err, tc.want)
			}
			if calls == 0 {
				t.Fatal("wrap was never called")
			}
		})
	}
}

// TestOpenPinnedNilWrapResultKeepsCause proves a wrap that returns nil
// cannot turn a failed connect into a nil error.
func TestOpenPinnedNilWrapResultKeepsCause(t *testing.T) {
	f := newFakePG(t, "t", "on", "off")
	db := OpenPinned(parsedFor(t, f.host()), "eshu-api-test", 2, func(error) error { return nil })
	t.Cleanup(func() { _ = db.Close() })
	if _, err := connect(t, db); !errors.Is(err, ErrNotPrimary) {
		t.Fatalf("err = %v, want the unwrapped pin refusal", err)
	}
}

func TestConnectReason(t *testing.T) {
	cases := []struct {
		name             string
		err              error
		reason, sqlState string
	}{
		{"superuser", fmt.Errorf("x: %w", ErrSuperuser), ReasonSuperuser, ""},
		{"not primary", ErrNotPrimary, ReasonNotPrimary, ""},
		{"auth", &pgconn.PgError{Code: "28P01"}, ReasonAuth, "28P01"},
		{"other state", &pgconn.PgError{Code: "57P03"}, ReasonUnavailable, "57P03"},
		{"plain", errors.New("x"), ReasonUnavailable, ""},
	}
	for _, tc := range cases {
		reason, state := ConnectReason(tc.err)
		if reason != tc.reason || state != tc.sqlState {
			t.Errorf("%s: ConnectReason = (%q, %q), want (%q, %q)", tc.name, reason, state, tc.reason, tc.sqlState)
		}
	}
}
