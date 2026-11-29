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

// pinnedWithFailure is the redacted error the OpenPinnedWith tests wrap
// connect failures in.
var pinnedWithFailure = errors.New("pinned-with: connect failed")

// TestOpenPinnedWithAppliesHookInsideRedaction proves the hook receives the
// raw pgx stdlib connector and that a failure from the wrapped connector
// still leaves through wrap: the redacting connector stays outermost.
func TestOpenPinnedWithAppliesHookInsideRedaction(t *testing.T) {
	var seen driver.Connector
	db, err := OpenPinnedWith(parsedFor(t, "/nonexistent-socket-dir"), "eshu-api-test", 3,
		func(error) error { return pinnedWithFailure },
		func(inner driver.Connector) driver.Connector {
			seen = inner
			return failingConnector{inner: inner}
		})
	if err != nil {
		t.Fatalf("OpenPinnedWith: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, ok := seen.Driver().(*stdlib.Driver); !ok {
		t.Fatalf("hook got %T, want the pgx stdlib connector", seen)
	}
	if got := db.Stats().MaxOpenConnections; got != 3 {
		t.Fatalf("max open = %d, want 3", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = db.Conn(ctx)
	if !errors.Is(err, pinnedWithFailure) || strings.Contains(err.Error(), sentHost) {
		t.Fatalf("connect err = %v, want the wrapped redacted error", err)
	}
}

// TestOpenPinnedWithNilHookResultRefuses pins the refusal of a hook that
// returns no connector.
func TestOpenPinnedWithNilHookResultRefuses(t *testing.T) {
	db, err := OpenPinnedWith(parsedFor(t, "/nonexistent-socket-dir"), "eshu-api-test", 2, nil,
		func(driver.Connector) driver.Connector { return nil })
	if err == nil || db != nil {
		t.Fatalf("OpenPinnedWith = (%v, %v), want a refusal and no pool", db, err)
	}
}

// TestOpenPinnedWithNilHookOpens pins that a nil hook opens the plain
// pinned pool.
func TestOpenPinnedWithNilHookOpens(t *testing.T) {
	db, err := OpenPinnedWith(parsedFor(t, "/nonexistent-socket-dir"), "eshu-api-test", 2, nil, nil)
	if err != nil || db == nil {
		t.Fatalf("OpenPinnedWith = (%v, %v), want a pool", db, err)
	}
	_ = db.Close()
}
