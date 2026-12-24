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

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// errFakePoisonedLinksExhausted fails a Scan that arrives with no row
// staged or the wrong column count: a shape mismatch in the fake,
// never a backend value.
var errFakePoisonedLinksExhausted = errors.New("fake poisoned-links pool: no row staged for scan")

// fakePoisonedLinksRows serves one canned changed_since_scope_cursor
// reader row in SELECT column order behind pgx.Rows: the P-READ
// proof drives the real adminread store read path (SQL, scan)
// without a live database.
type fakePoisonedLinksRows struct {
	staged bool
	closed bool
	at     time.Time
}

func (r *fakePoisonedLinksRows) Next() bool { return r.staged }

func (r *fakePoisonedLinksRows) Scan(dest ...any) error {
	if !r.staged || len(dest) != 8 {
		return errFakePoisonedLinksExhausted
	}
	r.staged = false
	values := []any{
		"scope-1",
		sql.NullInt64{Int64: 41, Valid: true},
		sql.NullInt64{Int64: 41, Valid: true},
		3,
		sql.NullTime{},
		sql.NullString{String: "link_timeout", Valid: true},
		sql.NullTime{},
		r.at,
	}
	for i, value := range values {
		switch slot := dest[i].(type) {
		case *string:
			*slot = value.(string)
		case *int:
			*slot = value.(int)
		case *time.Time:
			*slot = value.(time.Time)
		case *sql.NullInt64:
			*slot = value.(sql.NullInt64)
		case *sql.NullTime:
			*slot = value.(sql.NullTime)
		case *sql.NullString:
			*slot = value.(sql.NullString)
		default:
			return errFakePoisonedLinksExhausted
		}
	}
	return nil
}

func (r *fakePoisonedLinksRows) Err() error { return nil }

func (r *fakePoisonedLinksRows) Close() { r.closed = true }

// The pgx.Rows remainder: the proof drives Next/Scan/Err/Close only,
// so the rest stay inert.
func (r *fakePoisonedLinksRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

func (r *fakePoisonedLinksRows) FieldDescriptions() []pgconn.FieldDescription { return nil }

func (r *fakePoisonedLinksRows) Values() ([]any, error) { return nil, nil }

func (r *fakePoisonedLinksRows) RawValues() [][]byte { return nil }

func (r *fakePoisonedLinksRows) Conn() *pgx.Conn { return nil }

func (r *fakePoisonedLinksRows) TypeMap() *pgtype.Map { return nil }

// fakePoisonedLinksPool binds one canned cursor row behind the
// adminread Pool seam: the P-READ proof runs the real production
// store read path over this pool. The lane issues a single bounded
// SELECT (no fan-out), so every query reads the staged row.
type fakePoisonedLinksPool struct {
	rows   *fakePoisonedLinksRows
	err    error
	closed bool
}

func (p *fakePoisonedLinksPool) Query(_ context.Context, _ string, _ ...any) (adminread.Rows, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.rows, nil
}

func (p *fakePoisonedLinksPool) Close() { p.closed = true }

// fakePoisonedLinksStore is the in-memory apilib PoisonedLinkStore
// the lane matrix tests run against: it records the filter and call
// count and answers canned rows or a canned error. It emits no
// spans by design: span evidence must come from the production
// reader store path (internal/adminread over a fake pool, see the
// P-READ proof below), never from a fake PoisonedLinkStore.
type fakePoisonedLinksStore struct {
	items []apilibadmin.ChangedSincePoisonedLink
	err   error
	got   apilibadmin.ChangedSincePoisonedLinkFilter
	calls int
}

func (f *fakePoisonedLinksStore) ListChangedSincePoisonedLinks(_ context.Context, filter apilibadmin.ChangedSincePoisonedLinkFilter) ([]apilibadmin.ChangedSincePoisonedLink, error) {
	f.got = filter
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.items, nil
}
