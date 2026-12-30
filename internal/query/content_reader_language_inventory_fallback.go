// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

func (cr *ContentReader) queryRepositoryLanguageAggregate(
	ctx context.Context,
	query string,
	args []any,
) (RepositoryLanguageAggregate, error) {
	rows, err := cr.db.QueryContext(ctx, query, args...)
	if err != nil {
		return RepositoryLanguageAggregate{}, fmt.Errorf("count repositories by language: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return RepositoryLanguageAggregate{}, fmt.Errorf("count repositories by language: %w", err)
		}
		return RepositoryLanguageAggregate{}, nil
	}
	aggregate, err := scanRepositoryLanguageAggregate(rows)
	if err != nil {
		return RepositoryLanguageAggregate{}, fmt.Errorf("count repositories by language: %w", err)
	}
	if err := rows.Err(); err != nil {
		return RepositoryLanguageAggregate{}, fmt.Errorf("count repositories by language: %w", err)
	}
	return aggregate, nil
}

func scanRepositoryLanguageAggregate(row db.Row) (RepositoryLanguageAggregate, error) {
	var aggregate RepositoryLanguageAggregate
	var repositoryCount, fileCount int64
	var lastIndexedAt sql.NullTime
	if err := row.Scan(&repositoryCount, &fileCount, &lastIndexedAt); err != nil {
		return RepositoryLanguageAggregate{}, err
	}
	aggregate.RepositoryCount = int(repositoryCount)
	aggregate.FileCount = int(fileCount)
	if lastIndexedAt.Valid {
		aggregate.LastIndexedAt = lastIndexedAt.Time
	}
	return aggregate, nil
}

func (cr *ContentReader) countRepositoriesByLanguageFromContentFiles(
	ctx context.Context,
	languages []string,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) (RepositoryLanguageAggregate, error) {
	query := `
		SELECT COUNT(DISTINCT repo_id) AS repository_count,
		       COUNT(*) AS file_count,
		       MAX(indexed_at) AS last_indexed_at
		FROM content_files
		WHERE coalesce(NULLIF(language, ''), 'unknown') = ANY($1)`
	args := []any{array.Of(languages)}
	if !allScopes {
		query += " AND (repo_id = ANY($2) OR repo_id = ANY($3))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	aggregate, err := scanRepositoryLanguageAggregate(cr.db.QueryRowContext(ctx, query, args...))
	if err != nil {
		return RepositoryLanguageAggregate{}, fmt.Errorf("count repositories by language: %w", err)
	}
	return aggregate, nil
}

func (cr *ContentReader) listRepositoriesByLanguageFromContentFiles(
	ctx context.Context,
	languages []string,
	limit int,
	offset int,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) ([]RepositoryLanguageRepository, error) {
	languageRowsWhere := "WHERE coalesce(NULLIF(language, ''), 'unknown') = ANY($1)"
	args := []any{array.Of(languages), limit, offset}
	if !allScopes {
		languageRowsWhere += " AND (repo_id = ANY($4) OR repo_id = ANY($5))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	query := repositoryLanguageCatalogCTE + `
		language_rows AS (
			SELECT repo_id,
			       coalesce(NULLIF(language, ''), 'unknown') AS language,
			       COUNT(*) AS file_count,
			       MAX(indexed_at) AS last_indexed_at
			FROM content_files
			` + languageRowsWhere + `
			GROUP BY repo_id, coalesce(NULLIF(language, ''), 'unknown')
		),
		repo_totals AS (
			SELECT repo_id,
			       SUM(file_count) AS total_file_count,
			       MAX(last_indexed_at) AS last_indexed_at
			FROM language_rows
			GROUP BY repo_id
		),
		page AS (
			SELECT rt.repo_id,
			       coalesce(c.name, rt.repo_id) AS repo_name,
			       coalesce(c.path, '') AS path,
			       coalesce(c.local_path, '') AS local_path,
			       coalesce(c.remote_url, '') AS remote_url,
			       coalesce(c.repo_slug, '') AS repo_slug,
			       coalesce(c.has_remote, false) AS has_remote,
			       rt.total_file_count,
			       rt.last_indexed_at
			FROM repo_totals rt
			LEFT JOIN catalog c ON c.id = rt.repo_id
			ORDER BY total_file_count DESC, repo_name, repo_id
			LIMIT $2 OFFSET $3
		)
		SELECT page.repo_id, page.repo_name, page.path, page.local_path,
		       page.remote_url, page.repo_slug, page.has_remote,
		       language_rows.language, language_rows.file_count, page.last_indexed_at
		FROM page
		JOIN language_rows ON language_rows.repo_id = page.repo_id
		ORDER BY page.total_file_count DESC, page.repo_name, page.repo_id, language_rows.language
	`
	return cr.queryRepositoryLanguageRepositories(ctx, query, args)
}

func (cr *ContentReader) repositoryLanguageInventoryFromContentFiles(
	ctx context.Context,
	limit int,
	offset int,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) ([]RepositoryLanguageInventoryRow, error) {
	where := ""
	args := []any{limit, offset}
	if !allScopes {
		where = "WHERE (repo_id = ANY($3) OR repo_id = ANY($4))\n\t\t"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	query := `
		WITH per_repo AS (
			SELECT coalesce(NULLIF(language, ''), 'unknown') AS language,
			       repo_id,
			       COUNT(*) AS file_count,
			       MAX(indexed_at) AS last_indexed_at
			FROM content_files
			` + where + `GROUP BY coalesce(NULLIF(language, ''), 'unknown'), repo_id
		)
		SELECT language,
		       COUNT(*) AS repository_count,
		       SUM(file_count)::bigint AS file_count,
		       MAX(last_indexed_at) AS last_indexed_at
		FROM per_repo
		GROUP BY language
		ORDER BY repository_count DESC, file_count DESC, language
		LIMIT $1 OFFSET $2
	`
	return cr.queryRepositoryLanguageInventoryRows(ctx, query, args)
}

func (cr *ContentReader) readRepositoriesByLanguageFromContentFiles(
	ctx context.Context,
	languages []string,
	limit int,
	offset int,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) (RepositoryLanguageAggregate, []RepositoryLanguageRepository, error) {
	where := "WHERE coalesce(NULLIF(language, ''), 'unknown') = ANY($1)"
	args := []any{array.Of(languages), limit, offset}
	if !allScopes {
		where += " AND (repo_id = ANY($4) OR repo_id = ANY($5))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	query := repositoryLanguageCatalogCTE + `
        language_rows AS MATERIALIZED (
            SELECT repo_id,
                   coalesce(NULLIF(language, ''), 'unknown') AS language,
                   COUNT(*) AS file_count,
                   MAX(indexed_at) AS last_indexed_at
            FROM content_files
            ` + where + `
            GROUP BY repo_id, coalesce(NULLIF(language, ''), 'unknown')
        ),
        repo_totals AS MATERIALIZED (
            SELECT repo_id,
                   SUM(file_count) AS total_file_count,
                   MAX(last_indexed_at) AS last_indexed_at
            FROM language_rows
            GROUP BY repo_id
        ),
        aggregate AS (
            SELECT COUNT(*) AS repository_count,
                   coalesce(SUM(total_file_count), 0) AS file_count,
                   MAX(last_indexed_at) AS last_indexed_at
            FROM repo_totals
        ),
        page AS (
            SELECT rt.repo_id,
                   coalesce(c.name, rt.repo_id) AS repo_name,
                   coalesce(c.path, '') AS path,
                   coalesce(c.local_path, '') AS local_path,
                   coalesce(c.remote_url, '') AS remote_url,
                   coalesce(c.repo_slug, '') AS repo_slug,
                   coalesce(c.has_remote, false) AS has_remote,
                   rt.total_file_count,
                   rt.last_indexed_at
            FROM repo_totals rt
            LEFT JOIN catalog c ON c.id = rt.repo_id
            ORDER BY total_file_count DESC, repo_name, repo_id
            LIMIT $2 OFFSET $3
        )
        SELECT aggregate.repository_count, aggregate.file_count, aggregate.last_indexed_at,
               page.repo_id, page.repo_name, page.path, page.local_path,
               page.remote_url, page.repo_slug, page.has_remote,
               language_rows.language, language_rows.file_count, page.last_indexed_at
        FROM aggregate LEFT JOIN page ON true
        LEFT JOIN language_rows ON language_rows.repo_id = page.repo_id
        ORDER BY page.total_file_count DESC, page.repo_name, page.repo_id, language_rows.language
    `
	return cr.queryReadRepositoriesByLanguage(ctx, query, args)
}

func (cr *ContentReader) queryRepositoryLanguageRepositories(
	ctx context.Context,
	query string,
	args []any,
) ([]RepositoryLanguageRepository, error) {
	rows, err := cr.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list repositories by language: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byRepo := map[string]int{}
	repos := make([]RepositoryLanguageRepository, 0)
	for rows.Next() {
		var repo RepositoryCatalogEntry
		var language RepositoryLanguageCount
		var fileCount int64
		var indexedAt sql.NullTime
		if err := rows.Scan(
			&repo.ID,
			&repo.Name,
			&repo.Path,
			&repo.LocalPath,
			&repo.RemoteURL,
			&repo.RepoSlug,
			&repo.HasRemote,
			&language.Language,
			&fileCount,
			&indexedAt,
		); err != nil {
			return nil, fmt.Errorf("scan repository language row: %w", err)
		}
		idx, ok := byRepo[repo.ID]
		if !ok {
			repos = append(repos, RepositoryLanguageRepository{Repository: repo})
			idx = len(repos) - 1
			byRepo[repo.ID] = idx
		}
		language.FileCount = int(fileCount)
		repos[idx].Languages = append(repos[idx].Languages, language)
		repos[idx].FileCount += language.FileCount
		if indexedAt.Valid {
			repos[idx].IndexedAt = maxTime(repos[idx].IndexedAt, indexedAt.Time)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository language rows: %w", err)
	}
	return repos, nil
}

func (cr *ContentReader) queryRepositoryLanguageInventoryRows(
	ctx context.Context,
	query string,
	args []any,
) ([]RepositoryLanguageInventoryRow, error) {
	rows, err := cr.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("repository language inventory: %w", err)
	}
	defer func() { _ = rows.Close() }()

	inventory := make([]RepositoryLanguageInventoryRow, 0)
	for rows.Next() {
		var row RepositoryLanguageInventoryRow
		var repositoryCount, fileCount int64
		var lastIndexedAt sql.NullTime
		if err := rows.Scan(&row.Language, &repositoryCount, &fileCount, &lastIndexedAt); err != nil {
			return nil, fmt.Errorf("scan repository language inventory row: %w", err)
		}
		row.Language = strings.TrimSpace(row.Language)
		row.RepositoryCount = int(repositoryCount)
		row.FileCount = int(fileCount)
		if lastIndexedAt.Valid {
			row.LastIndexedAt = lastIndexedAt.Time
		}
		inventory = append(inventory, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository language inventory rows: %w", err)
	}
	return inventory, nil
}

func (cr *ContentReader) queryReadRepositoriesByLanguage(
	ctx context.Context,
	query string,
	args []any,
) (RepositoryLanguageAggregate, []RepositoryLanguageRepository, error) {
	rows, err := cr.db.QueryContext(ctx, query, args...)
	if err != nil {
		return RepositoryLanguageAggregate{}, nil, fmt.Errorf("read repositories by language: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var aggregate RepositoryLanguageAggregate
	repos := make([]RepositoryLanguageRepository, 0)
	byRepo := make(map[string]int)
	for rows.Next() {
		var repositoryCount, totalFileCount int64
		var aggregateIndexedAt sql.NullTime
		var repoID, repoName, path, localPath, remoteURL, repoSlug sql.NullString
		var hasRemote sql.NullBool
		var language sql.NullString
		var languageFileCount sql.NullInt64
		var pageIndexedAt sql.NullTime
		if err := rows.Scan(
			&repositoryCount, &totalFileCount, &aggregateIndexedAt,
			&repoID, &repoName, &path, &localPath, &remoteURL, &repoSlug, &hasRemote,
			&language, &languageFileCount, &pageIndexedAt,
		); err != nil {
			return RepositoryLanguageAggregate{}, nil, fmt.Errorf("scan repository language row: %w", err)
		}
		aggregate.RepositoryCount = int(repositoryCount)
		aggregate.FileCount = int(totalFileCount)
		if aggregateIndexedAt.Valid {
			aggregate.LastIndexedAt = aggregateIndexedAt.Time
		}
		if !repoID.Valid {
			continue
		}
		idx, ok := byRepo[repoID.String]
		if !ok {
			repos = append(repos, RepositoryLanguageRepository{Repository: RepositoryCatalogEntry{
				ID: repoID.String, Name: repoName.String, Path: path.String,
				LocalPath: localPath.String, RemoteURL: remoteURL.String,
				RepoSlug: repoSlug.String, HasRemote: hasRemote.Bool,
			}})
			idx = len(repos) - 1
			byRepo[repoID.String] = idx
		}
		fileCount := int(languageFileCount.Int64)
		repos[idx].Languages = append(repos[idx].Languages, RepositoryLanguageCount{Language: language.String, FileCount: fileCount})
		repos[idx].FileCount += fileCount
		if pageIndexedAt.Valid {
			repos[idx].IndexedAt = maxTime(repos[idx].IndexedAt, pageIndexedAt.Time)
		}
	}
	if err := rows.Err(); err != nil {
		return RepositoryLanguageAggregate{}, nil, fmt.Errorf("iterate repository language rows: %w", err)
	}
	return aggregate, repos, nil
}
