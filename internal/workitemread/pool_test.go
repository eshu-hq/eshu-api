// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workitemread

import (
	"context"
	"database/sql/driver"
	"errors"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

func TestOpen_UnconfiguredRefused(t *testing.T) {
	t.Parallel()
	if _, err := Open(Config{}, OpenOptions{}); err == nil {
		t.Fatal("Open(Config{}) = nil, want error")
	}
}

func TestOpen_NilConnectorRejected(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(cfg, OpenOptions{
		Connector: func(driver.Connector) driver.Connector { return nil },
	})
	if err == nil {
		t.Fatal("expected error when Connector returns nil")
	}
}

func TestOpen_LazyNeverDialsOnOpenAndRedactsConnectFailure(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg, err := LoadConfig(envOf(map[string]string{
		DSNEnv: "postgres://secretuser:secretpass@" + addr + "/secretdb?sslmode=disable",
	}))
	if err != nil {
		t.Fatal(err)
	}

	var failures atomic.Int32
	var gotReason atomic.Value
	db, err := Open(cfg, OpenOptions{
		OnConnectFailure: func(reason string) {
			failures.Add(1)
			gotReason.Store(reason)
		},
	})
	if err != nil {
		t.Fatalf("Open failed unexpectedly (should be lazy): %v", err)
	}
	defer func() { _ = db.Close() }()

	err = db.PingContext(context.Background())
	if err == nil {
		t.Fatal("PingContext succeeded against closed port, want ConnectError")
	}
	var ce *ConnectError
	if !errors.As(err, &ce) {
		t.Fatalf("error %T is not *ConnectError", err)
	}
	for _, secret := range []string{"secretuser", "secretpass", "secretdb", addr} {
		if strings.Contains(ce.Error(), secret) {
			t.Fatalf("ConnectError.Error() = %q leaked %q", ce.Error(), secret)
		}
	}
	if ce.Reason() == "" || !slices.Contains(ConnectReasons(), ce.Reason()) {
		t.Fatalf("ConnectError.Reason() = %q not in ConnectReasons()", ce.Reason())
	}
	if failures.Load() == 0 {
		t.Fatal("OnConnectFailure was not called")
	}
	if errors.Is(ce, adminwrite.ErrNotPrimary) {
		t.Fatal("closed port misclassified as ErrNotPrimary")
	}
	if ce.Unwrap() == nil {
		t.Fatal("ConnectError.Unwrap() = nil")
	}
}

func TestConnectReasons_ReturnsCopy(t *testing.T) {
	t.Parallel()
	r1 := ConnectReasons()
	if len(r1) == 0 {
		t.Fatal("ConnectReasons() is empty")
	}
	orig := r1[0]
	r1[0] = "tampered"
	r2 := ConnectReasons()
	if r2[0] != orig {
		t.Fatal("mutating ConnectReasons() mutated subsequent call")
	}
}
