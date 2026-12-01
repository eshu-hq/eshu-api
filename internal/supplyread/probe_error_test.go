// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

// Probe failure legs (eshu-hq/eshu-api#295, #296, #310): the run
// failures the boot classifies into its closed reasons — a scan
// failure, an iteration failure, and a role without schema USAGE
// probing incompatible while naming only the census vocabulary.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
	"strings"
	"testing"
)

// probeNextErrDriver serves rows whose iteration fails, so Probe's
// rows.Err leg runs without a server.
type probeNextErrDriver struct{ err error }

func (d probeNextErrDriver) Open(string) (driver.Conn, error) {
	return probeNextErrConn{err: d.err}, nil
}

type probeNextErrConnector struct{ err error }

func (c probeNextErrConnector) Connect(context.Context) (driver.Conn, error) {
	return probeNextErrConn{err: c.err}, nil
}

func (c probeNextErrConnector) Driver() driver.Driver { return probeNextErrDriver{err: c.err} }

type probeNextErrConn struct{ err error }

func (probeNextErrConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}

func (probeNextErrConn) Close() error { return nil }

func (probeNextErrConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

func (probeNextErrConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c probeNextErrConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return probeNextErrRows{err: c.err}, nil
}

type probeNextErrRows struct{ err error }

func (probeNextErrRows) Columns() []string {
	return []string{"kind", "name", "present", "granted", "shaped"}
}

func (probeNextErrRows) Close() error { return nil }

func (r probeNextErrRows) Next([]driver.Value) error { return r.err }

// TestProbeScanErrorFails pins that a malformed probe row fails the
// probe instead of probing compatible: the cause stays wrapped for
// the boot's closed-reason policy.
func TestProbeScanErrorFails(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "column" {
			rows[i] = []driver.Value{"column", row[1], "not-a-bool", true, true}
			break
		}
	}
	_, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err == nil || !strings.Contains(err.Error(), "probe scan") {
		t.Fatalf("err = %v, want the wrapped probe scan failure", err)
	}
}

// TestProbeRowsErrorFails pins that an iteration failure fails the
// probe instead of probing compatible on the partial read.
func TestProbeRowsErrorFails(t *testing.T) {
	boom := errors.New("rows exploded")
	db := sql.OpenDB(probeNextErrConnector{err: boom})
	t.Cleanup(func() { _ = db.Close() })
	_, err := Probe(context.Background(), db)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the wrapped iteration failure", err)
	}
}

// TestProbeIncompatibleOnMissingSchemaUsage pins that a role without
// schema USAGE probes incompatible while the missing list names only
// the census vocabulary — no role name, no driver text.
func TestProbeIncompatibleOnMissingSchemaUsage(t *testing.T) {
	rows := fullCensusRows()
	rows[0] = []driver.Value{"schema", "", true, false, true}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a role without schema USAGE", report, err)
	}
	if !slices.Equal(report.Missing, []string{"schema public"}) {
		t.Fatalf("Missing = %v, want only the schema privilege", report.Missing)
	}
}
