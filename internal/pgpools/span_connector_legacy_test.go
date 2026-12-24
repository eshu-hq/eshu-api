// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"context"
	"database/sql/driver"
	"testing"
)

// TestConnectorLegacyDriverPair exercises the pre-context driver
// entries database/sql only reaches when a context interface is
// absent somewhere below it: conn Prepare, stmt Exec, and conn
// Begin (which routes through BeginTx), plus the connector's
// Driver passthrough.
func TestConnectorLegacyDriverPair(t *testing.T) {
	t.Parallel()

	d := &fullDB{}
	wrapped := WrapReadSpanConnector(d, "")
	if wrapped.Driver() == nil {
		t.Fatal("Driver() = nil, want the inner driver")
	}
	conn, err := wrapped.Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	stmt, err := conn.Prepare("SELECT 1")
	if err != nil {
		t.Fatalf("legacy Prepare: %v", err)
	}
	if _, err := stmt.Exec(nil); err != nil { //nolint:staticcheck // SA1019: exercising the legacy driver.Stmt pair on purpose.
		t.Fatalf("legacy stmt Exec: %v", err)
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("stmt close: %v", err)
	}
	tx, err := conn.Begin() //nolint:staticcheck // SA1019: exercising the legacy driver.Conn entry on purpose.
	if err != nil {
		t.Fatalf("legacy Begin: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if d.prepares.Load() != 1 || d.execs.Load() != 1 || d.begins.Load() != 1 {
		t.Errorf("prepares %d execs %d begins %d, want 1/1/1", d.prepares.Load(), d.execs.Load(), d.begins.Load())
	}
}

// TestConnectorSessionAndValidityDelegate calls the session
// interfaces database/sql itself drives on pooled connections, so
// a wrapper that dropped them would fail here instead of silently
// narrowing the pool at production reuse.
func TestConnectorSessionAndValidityDelegate(t *testing.T) {
	t.Parallel()

	d := &fullDB{}
	conn, err := WrapReadSpanConnector(d, "").Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	resetter, ok := conn.(driver.SessionResetter)
	if !ok {
		t.Fatal("wrapped conn must offer SessionResetter")
	}
	if err := resetter.ResetSession(context.Background()); err != nil || d.resets.Load() != 1 {
		t.Errorf("ResetSession = %v after %d inner resets, want forwarded once", err, d.resets.Load())
	}
	validator, ok := conn.(driver.Validator)
	if !ok || !validator.IsValid() {
		t.Errorf("wrapped conn validity = %v/%v, want forwarded true", ok, validator.IsValid())
	}
	checker, ok := conn.(driver.NamedValueChecker)
	if !ok {
		t.Fatal("wrapped conn must offer NamedValueChecker")
	}
	if err := checker.CheckNamedValue(&driver.NamedValue{Value: []string{"k"}}); err != nil {
		t.Errorf("CheckNamedValue = %v, want the inner accept", err)
	}
	if err := conn.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	// Without the inner interfaces the wrapper answers with the
	// database/sql defaults: valid, resettable, ErrSkip checks.
	bare, err := WrapReadSpanConnector(&prepareOnlyDB{}, "").Connect(context.Background())
	if err != nil {
		t.Fatalf("bare connect: %v", err)
	}
	if v, ok := bare.(driver.Validator); !ok || !v.IsValid() {
		t.Errorf("bare validity = %v, want default true", ok)
	}
	if r, ok := bare.(driver.SessionResetter); !ok || r.ResetSession(context.Background()) != nil {
		t.Errorf("bare reset = %v, want default nil", ok)
	}
}
