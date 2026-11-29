// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"syscall"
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

// TestConnectReasonRefusedAndDNS pins the two labels carved out of
// unavailable (eshu-hq/eshu-api#523): a typed ECONNREFUSED is refused, a
// typed *net.DNSError is dns, and both come after every older case. A
// refused dial on a real socket goes through the pool seam, so the label
// matches what a live connect returns. The set stays closed: every
// classify result is a member of ConnectReasons.
func TestConnectReasonRefusedAndDNS(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	dns := fmt.Errorf("hostname resolving error: %w", errors.Join(&net.DNSError{Err: "no such host", Name: "db.invalid", IsNotFound: true}))
	cases := []struct {
		name  string
		err   error
		state string
		want  string
	}{
		{"refused", refused, "", ReasonRefused},
		{"refused, joined", fmt.Errorf("connect: %w", errors.Join(errors.New("x"), refused)), "", ReasonRefused},
		{"dns", dns, "", ReasonDNS},
		{"canceled beats refused", fmt.Errorf("%w: %w", context.Canceled, refused), "", ReasonCanceled},
		{"deadline beats dns", fmt.Errorf("%w: %w", context.DeadlineExceeded, dns), "", ReasonTimeout},
		{"superuser beats refused", fmt.Errorf("%w: %w", ErrSuperuser, refused), "", ReasonSuperuser},
		{"auth beats refused", refused, "28P01", ReasonAuth},
		{"refused beats dns", errors.Join(refused, dns), "", ReasonRefused},
		{"untyped refused text stays unavailable", errors.New("dial tcp: connect: connection refused"), "", ReasonUnavailable},
		{"untyped dns text stays unavailable", errors.New("lookup db.invalid: no such host"), "", ReasonUnavailable},
	}
	for _, tc := range cases {
		if got := classify(tc.err, tc.state); got != tc.want {
			t.Errorf("%s: classify = %q, want %q", tc.name, got, tc.want)
		}
	}

	// A socket file whose listener is gone refuses the dial with a real
	// ECONNREFUSED, without spending a TCP port.
	dir, err := os.MkdirTemp("", "pgr")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, ".s.PGSQL.5432"), Net: "unix"})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	_, err = connect(t, poolFor(t, dir, ""))
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != ReasonRefused {
		t.Fatalf("dead socket: err = %v (%+v), want reason %s", err, ce, ReasonRefused)
	}

	want := []string{ReasonCanceled, ReasonTimeout, ReasonSuperuser, ReasonNotPrimary, ReasonReadOnly, ReasonAuth, ReasonRefused, ReasonDNS, ReasonUnavailable}
	got := ConnectReasons()
	if !slices.Equal(got, want) {
		t.Fatalf("ConnectReasons() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if ConnectReasons()[0] != ReasonCanceled {
		t.Fatal("ConnectReasons() must return a copy")
	}
	for _, tc := range cases {
		if r, _ := ConnectReason(tc.err); !slices.Contains(want, r) {
			t.Errorf("%s: ConnectReason = %q, outside the closed set", tc.name, r)
		}
	}
}
