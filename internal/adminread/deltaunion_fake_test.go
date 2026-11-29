// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// errDeltaFakeShape fails a Scan whose destination list does not
// match the staged record: a fake wiring bug, never a backend value.
var errDeltaFakeShape = errors.New("delta fake pool: scan shape mismatch")

// deltaFakeCall records one statement the reader issued.
type deltaFakeCall struct {
	sql  string
	args []any
}

// deltaFakePool answers the five delta-union statements from staged
// records keyed by the exact statement text, so a test that drifts the
// SQL fails on an unknown statement instead of reading canned rows.
type deltaFakePool struct {
	mu       sync.Mutex
	calls    []deltaFakeCall
	inRecov  bool
	primary  [][]any
	actives  [][]any
	bases    [][]any
	facts    [][]any
	deltas   [][]any
	queryErr map[string]error
	rowsErr  map[string]error
	// factsHook, when set, runs once per facts Next() call, letting a
	// test cancel the context mid-scan.
	factsHook func()
}

func (p *deltaFakePool) Query(_ context.Context, statement string, args ...any) (pgx.Rows, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, deltaFakeCall{sql: statement, args: args})
	if err := p.queryErr[statement]; err != nil {
		return nil, err
	}
	rows := &deltaFakeRows{err: p.rowsErr[statement]}
	switch statement {
	case deltaUnionPrimaryQuery:
		rows.records = [][]any{{p.inRecov}}
		if p.primary != nil {
			rows.records = p.primary
		}
	case deltaUnionActiveGenerationsQuery:
		rows.records = p.actives
	case deltaUnionActiveBaseQuery:
		rows.records = p.bases
	case deltaUnionActiveFactsQuery:
		rows.records = p.facts
		rows.hook = p.factsHook
	case deltaUnionActiveDeltaRepoQuery:
		rows.records = p.deltas
	default:
		return nil, fmt.Errorf("delta fake pool: unknown statement %q", statement)
	}
	return rows, nil
}

func (p *deltaFakePool) Close() {}

// statements returns the issued statement texts in order.
func (p *deltaFakePool) statements() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.calls))
	for _, c := range p.calls {
		out = append(out, c.sql)
	}
	return out
}

// deltaFakeRows serves staged records behind pgx.Rows.
type deltaFakeRows struct {
	records [][]any
	pos     int
	err     error
	closed  bool
	hook    func()
}

func (r *deltaFakeRows) Next() bool {
	if r.hook != nil {
		r.hook()
	}
	return r.pos < len(r.records)
}

func (r *deltaFakeRows) Scan(dest ...any) error {
	if r.pos >= len(r.records) {
		return errDeltaFakeShape
	}
	record := r.records[r.pos]
	r.pos++
	if len(dest) != len(record) {
		return errDeltaFakeShape
	}
	for i, value := range record {
		switch slot := dest[i].(type) {
		case *string:
			v, ok := value.(string)
			if !ok {
				return errDeltaFakeShape
			}
			*slot = v
		case **string:
			if value == nil {
				*slot = nil
				continue
			}
			v, ok := value.(string)
			if !ok {
				return errDeltaFakeShape
			}
			*slot = &v
		case *bool:
			v, ok := value.(bool)
			if !ok {
				return errDeltaFakeShape
			}
			*slot = v
		case *[]byte:
			if value == nil {
				*slot = nil
				continue
			}
			v, ok := value.(string)
			if !ok {
				return errDeltaFakeShape
			}
			*slot = []byte(v)
		default:
			return errDeltaFakeShape
		}
	}
	return nil
}

func (r *deltaFakeRows) Err() error { return r.err }

func (r *deltaFakeRows) Close() { r.closed = true }

func (r *deltaFakeRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

func (r *deltaFakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }

func (r *deltaFakeRows) Values() ([]any, error) { return nil, nil }

func (r *deltaFakeRows) RawValues() [][]byte { return nil }

func (r *deltaFakeRows) Conn() *pgx.Conn { return nil }

func (r *deltaFakeRows) TypeMap() *pgtype.Map { return nil }

// factRecord builds one staged facts-statement record in column order:
// scope, repo_id (nil for NULL), generation, status, is_delta, kind,
// stable key, path, tombstone, entity.
func factRecord(scope string, repo any, gen, status string, isDelta bool, kind, key, path string, tomb, entity bool) []any {
	return []any{scope, repo, gen, status, isDelta, kind, key, path, tomb, entity}
}
