// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package unscoped

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel/attribute"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// entityUnorderedOperation keeps the db.operation label of the unordered
// entity fast path distinct from the ordered entity walk.
const entityUnorderedOperation = "search_entity_content_unordered_any_repo"

var entityFastPathIdentity = fastPathIdentity{
	table:          entityShape.table,
	partialMessage: entityShape.partialMessage,
	partialEvent:   entityShape.partialEvent,
}

// SearchEntitiesUnordered runs an unscoped entity search without key
// ordering (#12975), the entity twin of SearchUnordered: one bounded
// trigram-first statement with no ORDER BY when the pattern carries a
// trigram, otherwise safe delegation to the ordered walk. By default
// lockfile rows are excluded through the migration 526 partial index.
func (s *Searcher) SearchEntitiesUnordered(
	ctx context.Context,
	pattern string,
	limit int,
	opts SearchOptions,
) (EntityPage, error) {
	if pattern == "" {
		return EntityPage{}, errors.New("unscoped unordered entity search: pattern is required")
	}
	if limit < 1 {
		return EntityPage{}, fmt.Errorf("unscoped unordered entity search: limit %d must be at least 1", limit)
	}
	if !patternHasTrigram(pattern) {
		page, err := s.SearchEntitiesWithOptions(ctx, pattern, limit, 0, querycontract.SearchCursor{}, opts)
		if err != nil {
			return EntityPage{}, err
		}
		if page.Partial != nil {
			page.Partial.Cursor = querycontract.SearchCursor{}
			page.Partial.Hint = `order="unordered" is not cursor-resumable; add repo_id (repo_ids in the MCP tool) to scope the search, raise budget_ms (100..10000), or use order="ordered" with cursor to resume`
		}
		return page, nil
	}
	stmt := entityUnorderedSQL
	if opts.IncludeLockfiles {
		stmt = entityUnorderedFullSQL
	}
	var hits []querycontract.EntitySearchHit
	args := []any{execMode, querycontract.EscapeLikeLiteral(pattern), int64(limit + 1)}
	partial, err := s.runFastPath(ctx, entityFastPathIdentity, entityUnorderedOperation, attribute.String("search.order", "unordered"), limit+1, stmt, args, func(rows db.Rows) error {
		for rows.Next() {
			var hit querycontract.EntitySearchHit
			var indexedAt sql.NullTime
			if err := rows.Scan(&hit.Entity.EntityID, &hit.Entity.RepoID, &hit.Entity.RelativePath,
				&hit.Entity.EntityType, &hit.Entity.EntityName, &hit.Entity.StartLine, &hit.Entity.EndLine,
				&hit.Entity.Language, &hit.Entity.SourceCache, &hit.MetadataRaw, &indexedAt); err != nil {
				return fmt.Errorf("scan unordered entity row: %w", err)
			}
			if indexedAt.Valid {
				hit.Entity.IndexedAt = indexedAt.Time.UTC()
			}
			hits = append(hits, hit)
		}
		return rows.Err()
	}, func() int64 { return 0 })
	if err != nil {
		return EntityPage{}, err
	}
	if partial != nil {
		return EntityPage{Hits: []querycontract.EntitySearchHit{}, Partial: partial}, nil
	}
	more := len(hits) > limit
	if more {
		hits = hits[:limit]
	}
	if hits == nil {
		hits = []querycontract.EntitySearchHit{}
	}
	return EntityPage{Hits: hits, More: more}, nil
}
