// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package db_test

import (
	"reflect"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
)

// The root concrete adapters implement the hoisted contracts structurally.
// These declarations fail compilation if a method set ever drifts.
var (
	_ db.Queryer                        = pgutil.SQLDB{}
	_ db.Executor                       = pgutil.SQLDB{}
	_ db.ExecQueryer                    = pgutil.SQLDB{}
	_ db.Beginner                       = pgutil.SQLDB{}
	_ db.ReadOnlyRepeatableReadBeginner = pgutil.SQLDB{}
	_ db.ExecQueryer                    = pgutil.SQLTx{}
	_ db.Transaction                    = pgutil.SQLTx{}
	_ db.Queryer                        = pgutil.SQLQueryer{}
)

// TestRootAdaptersSatisfyContracts keeps the compile-time assertions above
// reachable from `go test -list` and pins the SQLDB.Begin shape at runtime
// so a signature drift that somehow still satisfies db.Beginner is caught.
func TestRootAdaptersSatisfyContracts(t *testing.T) {
	t.Parallel()
	m, ok := reflect.TypeFor[pgutil.SQLDB]().MethodByName("Begin")
	if !ok {
		t.Fatal("SQLDB.Begin method not found")
	}
	if got := m.Type.NumOut(); got != 2 {
		t.Fatalf("SQLDB.Begin outputs = %d, want 2", got)
	}
}
