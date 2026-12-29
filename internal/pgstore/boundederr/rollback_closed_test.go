// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package boundederr

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestRollbackOnClosedConnectionIsQuiet pins the #930 fix for the
// closed-connection rollback records the impact readiness and explain
// snapshots left behind: a statement canceled by its deadline closes the
// connection, so the deferred Rollback finds nothing to undo. The server
// already ended the transaction, so the failure is bounded for the caller but
// logs nothing; any other rollback failure still logs exactly once.
func TestRollbackOnClosedConnectionIsQuiet(t *testing.T) {
	t.Parallel()

	for name, cause := range map[string]error{
		"conn closed":         pgconn.ErrConnClosed,
		"wrapped conn closed": fmt.Errorf("rollback: %w", pgconn.ErrConnClosed),
		"sql conn done":       sql.ErrConnDone,
		"sql tx done":         sql.ErrTxDone,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			obs := &observer{logger: slog.New(slog.NewTextHandler(&logs, nil))}
			s := script{rollbackErr: cause}
			c := &conn{inner: &fakeConn{script: &s, ordinal: 1}, obs: obs}
			tx, err := c.BeginTx(context.Background(), driver.TxOptions{})
			if err != nil {
				t.Fatalf("BeginTx() error = %v", err)
			}
			err = tx.Rollback()
			var bounded *Error
			if !errors.As(err, &bounded) {
				t.Fatalf("Rollback() error = %v, want a bounded *Error for the caller", err)
			}
			if strings.Contains(logs.String(), "postgres.store.error") {
				t.Fatalf("closed-connection rollback logged a store error:\n%s", logs.String())
			}
		})
	}
}
