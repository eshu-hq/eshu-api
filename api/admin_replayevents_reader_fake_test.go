// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/eshu-hq/eshu-api/internal/adminread"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// errFakeReplayEventsExhausted fails a Scan that arrives with no row
// staged or the wrong column count: a shape mismatch in the fake,
// never a backend value.
var errFakeReplayEventsExhausted = errors.New("fake replay-events pool: no row staged for scan")

// fakeReplayEventRows serves one canned reader row in SELECT column order
// behind pgx.Rows: the P-READ proof drives the real adminread store
// read path (SQL, scan, fold) without a live database.
type fakeReplayEventRows struct {
	staged bool
	closed bool
	at     time.Time
}

func (r *fakeReplayEventRows) Next() bool { return r.staged }

func (r *fakeReplayEventRows) Scan(dest ...any) error {
	if !r.staged || len(dest) != 9 {
		return errFakeReplayEventsExhausted
	}
	r.staged = false
	values := []any{
		"e1", "w1", "s1", "g1",
		sql.NullString{},
		sql.NullString{},
		r.at,
		sql.NullInt64{},
		sql.NullInt64{},
	}
	for i, value := range values {
		switch slot := dest[i].(type) {
		case *string:
			*slot = value.(string)
		case *time.Time:
			*slot = value.(time.Time)
		case *sql.NullString:
			*slot = value.(sql.NullString)
		case *sql.NullInt64:
			*slot = value.(sql.NullInt64)
		default:
			return errFakeReplayEventsExhausted
		}
	}
	return nil
}

func (r *fakeReplayEventRows) Err() error { return nil }

func (r *fakeReplayEventRows) Close() { r.closed = true }

// The pgx.Rows remainder: the proof drives Next/Scan/Err/Close only,
// so the rest stay inert.
func (r *fakeReplayEventRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

func (r *fakeReplayEventRows) FieldDescriptions() []pgconn.FieldDescription { return nil }

func (r *fakeReplayEventRows) Values() ([]any, error) { return nil, nil }

func (r *fakeReplayEventRows) RawValues() [][]byte { return nil }

func (r *fakeReplayEventRows) Conn() *pgx.Conn { return nil }

func (r *fakeReplayEventRows) TypeMap() *pgtype.Map { return nil }

// fakeReplayEventsPool binds one canned row (or a canned query error)
// behind the adminread Pool seam: the P-READ proof runs the real
// production store over this pool.
type fakeReplayEventsPool struct {
	rows   *fakeReplayEventRows
	err    error
	closed bool
}

func (p *fakeReplayEventsPool) Query(context.Context, string, ...any) (adminread.Rows, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.rows, nil
}

func (p *fakeReplayEventsPool) Close() { p.closed = true }
