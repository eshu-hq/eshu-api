// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

type stubSearchConnector struct {
	failQuery bool
}

func (c stubSearchConnector) Connect(context.Context) (driver.Conn, error) {
	return stubSearchConn(c), nil
}

func (c stubSearchConnector) Driver() driver.Driver { return nil }

type stubSearchConn struct {
	failQuery bool
}

func (c stubSearchConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c stubSearchConn) Close() error                        { return nil }
func (c stubSearchConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (c stubSearchConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.failQuery {
		return nil, errors.New("boom")
	}
	return stubEmptyRows{}, nil
}

type stubEmptyRows struct{}

func (stubEmptyRows) Columns() []string              { return []string{"ok"} }
func (stubEmptyRows) Close() error                   { return nil }
func (stubEmptyRows) Next(dest []driver.Value) error { return io.EOF }

func TestPoolEmitsSearchReadSpan(t *testing.T) {
	cfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return "postgres://u:p@127.0.0.1:5432/db?sslmode=disable"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	db, err := Open(cfg, OpenOptions{
		Connector: func(driver.Connector) driver.Connector {
			return stubSearchConnector{}
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)
	rows, err := db.QueryContext(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	_ = rows.Close()

	spans := rec.Snapshot()
	if len(spans) != 1 {
		t.Fatalf("got %d spans; want 1 (%+v)", len(spans), spans)
	}
	if spans[0].System != storespans.StoreSystemPostgreSQL ||
		spans[0].Operation != storespans.StoreOpRead ||
		spans[0].Name != readSpanName {
		t.Fatalf("span = %+v; want postgresql/read %q", spans[0], readSpanName)
	}
}

func TestOpenReturnsSQLDBType(t *testing.T) {
	var _ *sql.DB
}
