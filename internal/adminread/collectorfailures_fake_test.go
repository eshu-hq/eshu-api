// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// errFailuresFakeShape fails a Scan whose destinations do not fit the
// staged record: a fake wiring bug, never a backend value.
var errFailuresFakeShape = errors.New("collector-failures fake pool: scan shape mismatch")

// errFailuresFakeOverlap fails a Query issued while an earlier result
// set is still open: the lane must hold at most one pool connection.
var errFailuresFakeOverlap = errors.New("collector-failures fake pool: statement issued while rows are open")

// failuresFakeCall records one statement the reader issued.
type failuresFakeCall struct {
	sql  string
	args []any
}

// failuresFakePool answers the three collector-failures statements from
// staged records keyed by the exact statement text, so a drifted SQL
// constant fails on an unknown statement instead of reading canned rows.
// It counts open result sets and refuses a statement that overlaps one.
type failuresFakePool struct {
	mu       sync.Mutex
	calls    []failuresFakeCall
	inRecov  bool
	instance [][]any
	list     [][]any
	queryErr map[string]error
	rowsErr  map[string]error
	open     int
	maxOpen  int
}

func (p *failuresFakePool) Query(_ context.Context, statement string, args ...any) (pgx.Rows, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, failuresFakeCall{sql: statement, args: args})
	if p.open != 0 {
		return nil, errFailuresFakeOverlap
	}
	if err := p.queryErr[statement]; err != nil {
		return nil, err
	}
	rows := &failuresFakeRows{pool: p, err: p.rowsErr[statement]}
	switch statement {
	case terminalFailurePrimaryQuery:
		rows.records = [][]any{{p.inRecov}}
	case collectorInstanceProjectionQuery:
		rows.records = p.instance
	case terminalFailureListQuery:
		rows.records = p.list
	default:
		return nil, fmt.Errorf("collector-failures fake pool: unknown statement %q", statement)
	}
	p.open++
	p.maxOpen = max(p.maxOpen, p.open)
	return rows, nil
}

func (p *failuresFakePool) Close() {}

// statements returns the issued statement texts in order.
func (p *failuresFakePool) statements() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.calls))
	for _, c := range p.calls {
		out = append(out, c.sql)
	}
	return out
}

// argsOf returns the arguments of the first call of statement.
func (p *failuresFakePool) argsOf(statement string) []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.calls {
		if c.sql == statement {
			return c.args
		}
	}
	return nil
}

// failuresFakeRows serves staged records behind pgx.Rows. A nil value
// scans as SQL NULL: the destination pointer is set to nil, and a
// non-pointer destination is a shape mismatch.
type failuresFakeRows struct {
	pool    *failuresFakePool
	records [][]any
	pos     int
	err     error
	closed  bool
}

func (r *failuresFakeRows) Next() bool { return r.pos < len(r.records) }

func (r *failuresFakeRows) Scan(dest ...any) error {
	if r.pos >= len(r.records) || len(dest) != len(r.records[r.pos]) {
		return errFailuresFakeShape
	}
	record := r.records[r.pos]
	r.pos++
	for i, value := range record {
		slot := reflect.ValueOf(dest[i])
		if slot.Kind() != reflect.Pointer || slot.IsNil() {
			return errFailuresFakeShape
		}
		target := slot.Elem()
		if value == nil {
			if target.Kind() != reflect.Pointer {
				return errFailuresFakeShape
			}
			target.SetZero()
			continue
		}
		v := reflect.ValueOf(value)
		switch {
		case v.Type().AssignableTo(target.Type()):
			target.Set(v)
		case target.Kind() == reflect.Pointer && v.Type().AssignableTo(target.Type().Elem()):
			ptr := reflect.New(target.Type().Elem())
			ptr.Elem().Set(v)
			target.Set(ptr)
		default:
			return errFailuresFakeShape
		}
	}
	return nil
}

func (r *failuresFakeRows) Err() error { return r.err }

func (r *failuresFakeRows) Close() {
	if r.closed {
		return
	}
	r.closed = true
	r.pool.mu.Lock()
	r.pool.open--
	r.pool.mu.Unlock()
}

func (r *failuresFakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *failuresFakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *failuresFakeRows) Values() ([]any, error)                       { return nil, nil }
func (r *failuresFakeRows) RawValues() [][]byte                          { return nil }
func (r *failuresFakeRows) Conn() *pgx.Conn                              { return nil }
func (r *failuresFakeRows) TypeMap() *pgtype.Map                         { return nil }
