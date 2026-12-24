// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

const repositoryCatalogIDExpr = "coalesce(payload->>'repo_id', payload->>'id', scope_id)"

// RepositoryCatalogReader resolves repository selectors against
// ingestion_scopes for admin reindex and repository-retirement routes.
type RepositoryCatalogReader struct {
	database db.Queryer
}

// NewRepositoryCatalogReader constructs a RepositoryCatalogReader over db.
// Passing nil returns a literal nil pointer so callers that check for nil
// still surface their configured 503.
func NewRepositoryCatalogReader(database *sql.DB) *RepositoryCatalogReader {
	if database == nil {
		return nil
	}
	return &RepositoryCatalogReader{database: SQLDB{DB: database}}
}

// NewRepositoryCatalogReaderFromQueryer constructs a RepositoryCatalogReader
// over an arbitrary db.Queryer.
func NewRepositoryCatalogReaderFromQueryer(queryer db.Queryer) *RepositoryCatalogReader {
	if queryer == nil {
		return nil
	}
	return &RepositoryCatalogReader{database: queryer}
}

// MatchRepositories returns exact repository catalog matches for one selector.
func (r *RepositoryCatalogReader) MatchRepositories(
	ctx context.Context,
	selector string,
) ([]querycontract.RepositoryCatalogEntry, error) {
	if r == nil || r.database == nil {
		return nil, nil
	}

	rows, err := r.database.QueryContext(ctx, `
		SELECT `+repositoryCatalogIDExpr+` AS id,
		       coalesce(payload->>'name', payload->>'repo_name', payload->>'repo_slug', scope_id) AS name,
		       coalesce(payload->>'path', '') AS path,
		       coalesce(payload->>'local_path', payload->>'path', '') AS local_path,
		       coalesce(payload->>'remote_url', '') AS remote_url,
		       coalesce(payload->>'repo_slug', '') AS repo_slug,
		       CASE WHEN coalesce(payload->>'remote_url', '') <> '' THEN true ELSE false END AS has_remote,
		       scope_id
		FROM ingestion_scopes
		WHERE scope_kind = 'repository'
		  AND (
			`+repositoryCatalogIDExpr+` = $1 OR
			scope_id = $1 OR
			payload->>'name' = $1 OR
			payload->>'repo_name' = $1 OR
			payload->>'repo_slug' = $1 OR
			payload->>'path' = $1 OR
			payload->>'local_path' = $1
		  )
		ORDER BY scope_id
	`, selector)
	if err != nil {
		return nil, fmt.Errorf("match repository catalog rows: %w", err)
	}
	defer func() { _ = rows.Close() }()

	repositories := make([]querycontract.RepositoryCatalogEntry, 0, 1)
	for rows.Next() {
		var repo querycontract.RepositoryCatalogEntry
		if err := rows.Scan(
			&repo.ID,
			&repo.Name,
			&repo.Path,
			&repo.LocalPath,
			&repo.RemoteURL,
			&repo.RepoSlug,
			&repo.HasRemote,
			&repo.ScopeID,
		); err != nil {
			return nil, fmt.Errorf("scan repository catalog match: %w", err)
		}
		repositories = append(repositories, repo)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository catalog matches: %w", err)
	}
	return repositories, nil
}
