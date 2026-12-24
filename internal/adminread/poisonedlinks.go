// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Changed-since poisoned-links reader (satellite
// eshu-hq/eshu-api#319, the fifth D3 store-backed promotion).
// ListChangedSincePoisonedLinks serves the bounded changed-since
// link inspection read over the same SELECT-only contract as the
// work-items, dead-letters, decisions, and input-invalid-facts
// lanes: one bounded SELECT joining changed_since_scope_cursor to
// ingestion_scopes for the scope authorization, issuing no writes,
// no DDL, and no lock or advisory calls. The serving pods
// authenticate as the SELECT-only role (see package doc): the
// reader grant for this lane is SELECT on
// changed_since_scope_cursor plus SELECT on ingestion_scopes.
//
// The access clause mirrors the core store field for field: a shared
// key carries no grants (all-scopes), so the clause is inert on the
// live lane and the query reads unscoped; only a future scoped
// resolver passing grants would restrict it. Dest invents no grants
// of its own.
//
// The scan derives the link status exactly like the core fold: a set
// poisoned_activation_seq marks the scope poisoned on the poisoned
// activation, otherwise the scope is retrying on the backing-off
// activation; NULL failure class and timestamps stay nil (never
// zero-valued inventions).

// ListChangedSincePoisonedLinks serves the bounded changed-since
// poisoned/retrying link read: the same SELECT, filters, bound,
// and ordering the core reader applies, returned as apilib rows.
func (s *Store) ListChangedSincePoisonedLinks(ctx context.Context, f apilibadmin.ChangedSincePoisonedLinkFilter) ([]apilibadmin.ChangedSincePoisonedLink, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("adminread: store is not configured")
	}
	query, args := buildListChangedSincePoisonedLinksQuery(f)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("adminread: list changed-since poisoned links: %w", err)
	}
	defer rows.Close()
	items, err := scanChangedSincePoisonedLinks(rows)
	if err != nil {
		return nil, err
	}
	// The P-READ span evidence (satellites eshu-hq/eshu-api#324 and
	// #335 carried over): one finished postgresql/read span per
	// successful reader query, recorded through the request context.
	// Outside an instrumented chain the emit is a no-op, so the
	// serving path stays safe with no recorder attached.
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "admin poisoned-links list",
	})
	return items, nil
}

// poisonedLinkRows is the minimal row cursor
// ListChangedSincePoisonedLinks scans: real pgx rows satisfy it, and
// tests drive scanChangedSincePoisonedLinks without a live database
// through it.
type poisonedLinkRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// buildListChangedSincePoisonedLinksQuery renders the bounded
// changed-since link reader SELECT: the core column set in core
// order over the changed_since_scope_cursor join to
// ingestion_scopes, the poisoned-or-retrying predicate, the
// optional status gate, the scope and forward-keyset-cursor
// selectors, the scope-authorizing access clause, and the core-exact
// scope_id ASC page with a LIMIT bind marker. An absent limit
// defaults to 100, like the apilib handler already does for its own
// fields. Selectors pass through verbatim in shape but trimmed in
// value, mirroring core (the apilib handler already trims, so the
// builder trim is inert on the lane); the access clause only binds
// when grants are present (never for the shared-key lane), so the
// live lane reads unscoped, like core.
func buildListChangedSincePoisonedLinksQuery(f apilibadmin.ChangedSincePoisonedLinkFilter) (string, []any) {
	var builder strings.Builder
	builder.WriteString(`
SELECT
    cursor.scope_id,
    cursor.poisoned_activation_seq,
    cursor.attempt_activation_seq,
    cursor.attempt_count,
    cursor.next_attempt_at,
    cursor.last_failure_class,
    cursor.poisoned_at,
    cursor.updated_at
FROM changed_since_scope_cursor AS cursor
JOIN ingestion_scopes AS scope ON scope.scope_id = cursor.scope_id
WHERE (cursor.poisoned_activation_seq IS NOT NULL OR cursor.attempt_count > 0)
`)
	args := make([]any, 0, 8)
	switch strings.TrimSpace(f.Status) {
	case "poisoned":
		builder.WriteString(" AND cursor.poisoned_activation_seq IS NOT NULL\n")
	case "retrying":
		builder.WriteString(" AND cursor.poisoned_activation_seq IS NULL AND cursor.attempt_count > 0\n")
	}
	if value := strings.TrimSpace(f.ScopeID); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND cursor.scope_id = $%d\n", len(args))
	}
	if value := strings.TrimSpace(f.Cursor); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND cursor.scope_id > $%d\n", len(args))
	}
	if len(f.AllowedRepositoryIDs) > 0 || len(f.AllowedScopeIDs) > 0 {
		args = append(args, f.AllowedRepositoryIDs)
		repoArg := len(args)
		args = append(args, f.AllowedScopeIDs)
		scopeArg := len(args)
		_, _ = fmt.Fprintf(&builder,
			" AND ((scope.scope_kind = 'repository' AND scope.source_key = ANY($%d)) OR cursor.scope_id = ANY($%d))\n",
			repoArg,
			scopeArg,
		)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit)
	_, _ = fmt.Fprintf(&builder, " ORDER BY cursor.scope_id ASC LIMIT $%d", len(args))
	return builder.String(), args
}

// scanChangedSincePoisonedLinks folds queried rows into apilib
// rows: a set poisoned_activation_seq derives the poisoned status
// on the poisoned activation, otherwise the row derives retrying
// on the backing-off activation; NULL failure class and timestamps
// stay nil, mirroring the core fold.
func scanChangedSincePoisonedLinks(rows poisonedLinkRows) ([]apilibadmin.ChangedSincePoisonedLink, error) {
	var items []apilibadmin.ChangedSincePoisonedLink
	for rows.Next() {
		var item apilibadmin.ChangedSincePoisonedLink
		var poisonedActivationSeq sql.NullInt64
		var attemptActivationSeq sql.NullInt64
		var nextAttemptAt sql.NullTime
		var lastFailureClass sql.NullString
		var poisonedAt sql.NullTime
		if err := rows.Scan(
			&item.ScopeID,
			&poisonedActivationSeq,
			&attemptActivationSeq,
			&item.AttemptCount,
			&nextAttemptAt,
			&lastFailureClass,
			&poisonedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("adminread: scan changed-since poisoned link: %w", err)
		}
		if poisonedActivationSeq.Valid {
			item.Status = "poisoned"
			item.ActivationSeq = poisonedActivationSeq.Int64
		} else {
			item.Status = "retrying"
			item.ActivationSeq = attemptActivationSeq.Int64
		}
		if lastFailureClass.Valid {
			item.LastFailureClass = &lastFailureClass.String
		}
		if nextAttemptAt.Valid {
			item.NextAttemptAt = &nextAttemptAt.Time
		}
		if poisonedAt.Valid {
			item.PoisonedAt = &poisonedAt.Time
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("adminread: list changed-since poisoned links: %w", err)
	}
	return items, nil
}
