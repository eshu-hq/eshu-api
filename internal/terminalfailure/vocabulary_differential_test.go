// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terminalfailure

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// Vocabulary differential (eshu-hq/eshu-api#322 PR 1): the mirror in this
// package is no longer wired; core's reader (coreserve
// NewCollectorFailureReader) bounds classes and operations on the served
// path. This test drives that real reader over a scripted database/sql
// driver and requires its bounded class and operation to equal the
// mirror's, for every collector kind plus a non-first-party kind, both
// hosted values, every mirror class, and junk, empty, padded, and
// extension-shaped classes. Any difference is a bug in one of them. It is
// removed with the mirror in the follow-up.

// vocabOperations are the raw operations each row cycles through.
var vocabOperations = []string{
	"fetch_page", "", "  list_org_alerts  ", "GET /issues", "https://x.example/a", "Fetch_Page",
	"a.b-c", strings.Repeat("a", maxFailureOperationLength), strings.Repeat("a", maxFailureOperationLength+1),
}

// vocabClasses is every class the mirror names plus classes no table
// holds.
func vocabClasses() []string {
	out := slices.Concat(commonFailureClasses, registryFailureClasses, extensionHostFailureClasses)
	for _, kind := range collectorKinds {
		out = append(out, kindFailureClasses[kind]...)
	}
	out = append(out, "", "   ", " auth_denied ", "HTTP 500 from https://x", "my.ext", "my-ext_1.v2",
		"Upper_Case", strings.Repeat("e", 97), "registry_metadata_too_large")
	slices.Sort(out)
	return slices.Compact(out)
}

// vocabDB is a scripted driver: the primary check is absent (the reader
// runs without the host adapter), the instance read answers one projected
// instance with hosted, the list answers one failed_terminal row per class,
// the acknowledgement list one record per class, and the acknowledged
// instance read the same instance.
type vocabDB struct {
	kind    string
	hosted  bool
	classes []string
}

func (v *vocabDB) Connect(context.Context) (driver.Conn, error) { return vocabConn{v}, nil }
func (v *vocabDB) Driver() driver.Driver                        { return vocabDriver{} }

type vocabDriver struct{}

func (vocabDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("vocabDriver: connector only")
}

type vocabConn struct{ v *vocabDB }

func (vocabConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("vocabConn: no prepare")
}
func (vocabConn) Close() error                             { return nil }
func (vocabConn) Begin() (driver.Tx, error)                { return nil, errors.New("vocabConn: no transactions") }
func (vocabConn) CheckNamedValue(*driver.NamedValue) error { return nil }

var vocabAt = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

func (c vocabConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	v := c.v
	switch {
	case strings.Contains(query, "WHERE instance_id = $1 AND collector_kind = $2"):
		return &vocabRows{cols: 5, rows: [][]driver.Value{{true, nil, v.hosted, int64(time.Hour), true}}}, nil
	case strings.Contains(query, "WITH cand AS MATERIALIZED"):
		rows := make([][]driver.Value, len(v.classes))
		for i, class := range v.classes {
			op := vocabOperations[i%len(vocabOperations)]
			rows[i] = []driver.Value{fmt.Sprintf("s%04d", i), class, op, vocabAt, fmt.Sprintf("w%04d", i), false, nil}
		}
		return &vocabRows{cols: 7, rows: rows}, nil
	case strings.Contains(query, "FROM collector_terminal_failure_acknowledgements\nWHERE"):
		rows := make([][]driver.Value, len(v.classes))
		for i, class := range v.classes {
			rows[i] = []driver.Value{v.kind, "inst", fmt.Sprintf("s%04d", i), class, vocabAt, "w", "r", "shared_token", "", vocabAt}
		}
		return &vocabRows{cols: 10, rows: rows}, nil
	case strings.Contains(query, "WHERE instance_id = ANY($1::text[])"):
		return &vocabRows{cols: 4, rows: [][]driver.Value{{"inst", v.kind, v.hosted, true}}}, nil
	}
	return nil, fmt.Errorf("vocabConn: unexpected statement %.40q", query)
}

type vocabRows struct {
	cols int
	rows [][]driver.Value
	i    int
}

func (r *vocabRows) Columns() []string { return make([]string, r.cols) }
func (r *vocabRows) Close() error      { return nil }

func (r *vocabRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

// TestVocabularyMatchesCoreReader is the hermetic mirror-versus-core
// differential.
func TestVocabularyMatchesCoreReader(t *testing.T) {
	classes := vocabClasses()
	kinds := append(slices.Clone(collectorKinds), "custom_extension_kind")
	checked := 0
	for _, kind := range kinds {
		for _, hosted := range []bool{false, true} {
			v := &vocabDB{kind: kind, hosted: hosted, classes: classes}
			db := sql.OpenDB(v)
			reader := coreserve.NewCollectorFailureReader(db)
			page, err := reader.ListTerminalFailures(context.Background(), apilibadmin.TerminalFailureListFilter{
				CollectorKind: kind, InstanceID: "inst", Limit: len(classes),
			})
			if err != nil || len(page.Items) != len(classes) {
				t.Fatalf("%s hosted=%v: list = %d items, %v", kind, hosted, len(page.Items), err)
			}
			for i, item := range page.Items {
				wantClass := BoundedFailureClassForInstance(kind, classes[i], hosted)
				wantOp := BoundedFailureOperation(vocabOperations[i%len(vocabOperations)])
				if item.FailureClass != wantClass || item.FailureOperation != wantOp {
					t.Errorf("%s hosted=%v class %q op %q: core = (%q, %q), mirror = (%q, %q)", kind, hosted,
						classes[i], vocabOperations[i%len(vocabOperations)], item.FailureClass, item.FailureOperation, wantClass, wantOp)
				}
				checked++
			}
			records, err := reader.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{Limit: len(classes)})
			if err != nil || len(records) != len(classes) {
				t.Fatalf("%s hosted=%v: acks = %d records, %v", kind, hosted, len(records), err)
			}
			for i, record := range records {
				if want := BoundedFailureClassForInstance(kind, classes[i], hosted); record.FailureClass != want {
					t.Errorf("%s hosted=%v ack class %q: core = %q, mirror = %q", kind, hosted, classes[i], record.FailureClass, want)
				}
				checked++
			}
			_ = db.Close()
		}
	}
	if want := len(kinds) * 2 * len(classes) * 2; checked != want || len(classes) < 50 {
		t.Fatalf("checked %d values over %d classes, want %d", checked, len(classes), want)
	}
}
