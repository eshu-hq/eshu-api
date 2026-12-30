// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const repositoryLanguageCatalogBody = `catalog AS (
			SELECT ` + repositoryCatalogIDExpr + ` AS id,
			       coalesce(payload->>'name', payload->>'repo_name', payload->>'repo_slug', scope_id) AS name,
			       coalesce(payload->>'path', '') AS path,
			       coalesce(payload->>'local_path', payload->>'path', '') AS local_path,
			       coalesce(payload->>'remote_url', '') AS remote_url,
			       coalesce(payload->>'repo_slug', '') AS repo_slug,
			       CASE WHEN coalesce(payload->>'remote_url', '') <> '' THEN true ELSE false END AS has_remote
			FROM ingestion_scopes
			WHERE scope_kind = 'repository'
		),`

const repositoryLanguageCatalogCTE = "\n\t\tWITH " + repositoryLanguageCatalogBody

// languageInventoryMissingReposCTE returns the WITH prefix and CTE definitions
// that compute missing_repos: repositories present in content_files (for
// unscoped callers, via a loose index skip-scan over content_files(repo_id)) or
// in the caller's granted repository/scope IDs (for scoped callers) that do not
// have a row in repository_content_coverage_summaries.
//
// When repository_content_coverage_summaries is complete, missing_repos
// materializes zero rows so the UNION ALL fallback arm performs zero
// content_files data probes. When summaries are partially populated or empty,
// missing_repos supplies the exact disjoint set of unsummarized repositories
// from content_files without double-counting or silently dropping them.
func languageInventoryMissingReposCTE(allScopes bool, allowedRepoParam, allowedScopeParam int) (string, string) {
	if allScopes {
		return "WITH RECURSIVE ", `distinct_content_repos(repo_id) AS (
			(SELECT cf.repo_id FROM content_files cf ORDER BY cf.repo_id ASC LIMIT 1)
			UNION ALL
			SELECT next_repo.repo_id
			FROM distinct_content_repos prev
			CROSS JOIN LATERAL (
				SELECT cf.repo_id
				FROM content_files cf
				WHERE cf.repo_id > prev.repo_id
				ORDER BY cf.repo_id ASC
				LIMIT 1
			) next_repo
		),
		missing_repos AS MATERIALIZED (
			SELECT d.repo_id
			FROM distinct_content_repos d
			WHERE NOT EXISTS (
				SELECT 1
				FROM repository_content_coverage_summaries s
				WHERE s.repo_id = d.repo_id
			)
		),`
	}
	return "WITH ", fmt.Sprintf(`missing_repos AS MATERIALIZED (
			SELECT allowed.repo_id
			FROM (
				SELECT unnest(coalesce($%d::text[], ARRAY[]::text[])) AS repo_id
				UNION
				SELECT unnest(coalesce($%d::text[], ARRAY[]::text[])) AS repo_id
			) AS allowed
			WHERE allowed.repo_id <> ''
			  AND NOT EXISTS (
				SELECT 1
				FROM repository_content_coverage_summaries s
				WHERE s.repo_id = allowed.repo_id
			)
		),`, allowedRepoParam, allowedScopeParam)
}

// CountRepositoriesByLanguage returns aggregate repository/file coverage for a
// normalized language family. It reads repository_content_coverage_summaries
// first (#13599), unions any unsummarized repositories from content_files so
// partial or empty summary rollups never drop repositories, and falls back to
// content_files directly when the summary table does not exist (42P01). See the
// ContentStore interface doc comment (ports.go) for the #5167 access-scoping
// contract.
func (cr *ContentReader) CountRepositoriesByLanguage(
	ctx context.Context,
	languages []string,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) (RepositoryLanguageAggregate, error) {
	if cr == nil || cr.db == nil || len(languages) == 0 {
		return RepositoryLanguageAggregate{}, nil
	}
	ctx, span := cr.tracer.Start(
		ctx, "postgres.query",
		trace.WithAttributes(
			attribute.String("db.system", "postgresql"),
			attribute.String("db.operation", "count_repositories_by_language"),
			attribute.String("db.sql.table", "repository_content_coverage_summaries"),
		),
	)
	defer span.End()

	where := "WHERE (lang->>'file_count')::bigint > 0 AND coalesce(NULLIF(lang->>'language', ''), 'unknown') = ANY($1)"
	args := []any{array.Of(languages)}
	if !allScopes {
		where += " AND (s.repo_id = ANY($2) OR s.repo_id = ANY($3))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	withPrefix, missingCTE := languageInventoryMissingReposCTE(allScopes, 2, 3)
	query := `
		` + withPrefix + missingCTE + `
		matched AS (
			SELECT s.repo_id,
			       (lang->>'file_count')::bigint AS file_count,
			       s.file_indexed_at AS indexed_at
			FROM repository_content_coverage_summaries s
			CROSS JOIN LATERAL jsonb_array_elements(s.languages) AS lang
			` + where + `
			UNION ALL
			SELECT cf.repo_id,
			       COUNT(*)::bigint AS file_count,
			       MAX(cf.indexed_at) AS indexed_at
			FROM missing_repos mr
			JOIN content_files cf ON cf.repo_id = mr.repo_id
			WHERE coalesce(NULLIF(cf.language, ''), 'unknown') = ANY($1)
			GROUP BY cf.repo_id
		)
		SELECT COUNT(DISTINCT repo_id) AS repository_count,
		       coalesce(SUM(file_count), 0)::bigint AS file_count,
		       MAX(indexed_at) AS last_indexed_at
		FROM matched`
	aggregate, err := cr.queryRepositoryLanguageAggregate(ctx, query, args)
	if err == nil {
		span.SetAttributes(attribute.String("eshu.language_inventory.source", "rollup_summary"))
		return aggregate, nil
	}
	if !isUndefinedTableError(err) {
		span.RecordError(err)
		return RepositoryLanguageAggregate{}, err
	}
	span.SetAttributes(
		attribute.String("db.sql.table", "content_files"),
		attribute.String("eshu.language_inventory.source", "content_files_fallback"),
	)
	aggregate, err = cr.countRepositoriesByLanguageFromContentFiles(ctx, languages, allScopes, allowedRepositoryIDs, allowedScopeIDs)
	if err != nil {
		span.RecordError(err)
		return RepositoryLanguageAggregate{}, err
	}
	return aggregate, nil
}

// ListRepositoriesByLanguage returns a bounded page of repositories that contain
// at least one file in the normalized language family. It reads
// repository_content_coverage_summaries first (#13599), unions any unsummarized
// repositories from content_files so partial or empty summary rollups never drop
// repositories, and falls back to content_files directly when the summary table
// does not exist (42P01).
func (cr *ContentReader) ListRepositoriesByLanguage(
	ctx context.Context,
	languages []string,
	limit int,
	offset int,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) ([]RepositoryLanguageRepository, error) {
	if cr == nil || cr.db == nil || len(languages) == 0 || limit <= 0 {
		return nil, nil
	}
	if offset < 0 {
		offset = 0
	}
	ctx, span := cr.tracer.Start(
		ctx, "postgres.query",
		trace.WithAttributes(
			attribute.String("db.system", "postgresql"),
			attribute.String("db.operation", "list_repositories_by_language"),
			attribute.String("db.sql.table", "repository_content_coverage_summaries"),
		),
	)
	defer span.End()

	where := "WHERE (lang->>'file_count')::bigint > 0 AND coalesce(NULLIF(lang->>'language', ''), 'unknown') = ANY($1)"
	args := []any{array.Of(languages), limit, offset}
	if !allScopes {
		where += " AND (s.repo_id = ANY($4) OR s.repo_id = ANY($5))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	withPrefix, missingCTE := languageInventoryMissingReposCTE(allScopes, 4, 5)
	query := `
		` + withPrefix + missingCTE + `
		` + repositoryLanguageCatalogBody + `
		language_rows AS (
			SELECT s.repo_id,
			       coalesce(NULLIF(lang->>'language', ''), 'unknown') AS language,
			       SUM((lang->>'file_count')::bigint)::bigint AS file_count,
			       MAX(s.file_indexed_at) AS last_indexed_at
			FROM repository_content_coverage_summaries s
			CROSS JOIN LATERAL jsonb_array_elements(s.languages) AS lang
			` + where + `
			GROUP BY s.repo_id, coalesce(NULLIF(lang->>'language', ''), 'unknown')
			UNION ALL
			SELECT cf.repo_id,
			       coalesce(NULLIF(cf.language, ''), 'unknown') AS language,
			       COUNT(*)::bigint AS file_count,
			       MAX(cf.indexed_at) AS last_indexed_at
			FROM missing_repos mr
			JOIN content_files cf ON cf.repo_id = mr.repo_id
			WHERE coalesce(NULLIF(cf.language, ''), 'unknown') = ANY($1)
			GROUP BY cf.repo_id, coalesce(NULLIF(cf.language, ''), 'unknown')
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
	repos, err := cr.queryRepositoryLanguageRepositories(ctx, query, args)
	if err == nil {
		span.SetAttributes(attribute.String("eshu.language_inventory.source", "rollup_summary"))
		return repos, nil
	}
	if !isUndefinedTableError(err) {
		span.RecordError(err)
		return nil, err
	}
	span.SetAttributes(
		attribute.String("db.sql.table", "content_files"),
		attribute.String("eshu.language_inventory.source", "content_files_fallback"),
	)
	repos, err = cr.listRepositoriesByLanguageFromContentFiles(ctx, languages, limit, offset, allScopes, allowedRepositoryIDs, allowedScopeIDs)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	return repos, nil
}

// RepositoryLanguageInventory returns aggregate coverage for every indexed
// language bucket. It reads repository_content_coverage_summaries first
// (#13599), unions any unsummarized repositories from content_files so partial
// or empty summary rollups never drop repositories, and falls back to
// content_files directly when the summary table does not exist (42P01). See the
// ContentStore interface doc comment (ports.go) for the #5167 access-scoping
// contract.
func (cr *ContentReader) RepositoryLanguageInventory(
	ctx context.Context,
	limit int,
	offset int,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) ([]RepositoryLanguageInventoryRow, error) {
	if cr == nil || cr.db == nil || limit <= 0 {
		return nil, nil
	}
	if offset < 0 {
		offset = 0
	}
	ctx, span := cr.tracer.Start(
		ctx, "postgres.query",
		trace.WithAttributes(
			attribute.String("db.system", "postgresql"),
			attribute.String("db.operation", "repository_language_inventory"),
			attribute.String("db.sql.table", "repository_content_coverage_summaries"),
		),
	)
	defer span.End()

	where := "WHERE (lang->>'file_count')::bigint > 0"
	args := []any{limit, offset}
	if !allScopes {
		where += " AND (s.repo_id = ANY($3) OR s.repo_id = ANY($4))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	withPrefix, missingCTE := languageInventoryMissingReposCTE(allScopes, 3, 4)
	query := `
		` + withPrefix + missingCTE + `
		per_repo AS (
			SELECT coalesce(NULLIF(lang->>'language', ''), 'unknown') AS language,
			       s.repo_id,
			       SUM((lang->>'file_count')::bigint)::bigint AS file_count,
			       MAX(s.file_indexed_at) AS last_indexed_at
			FROM repository_content_coverage_summaries s
			CROSS JOIN LATERAL jsonb_array_elements(s.languages) AS lang
			` + where + `
			GROUP BY coalesce(NULLIF(lang->>'language', ''), 'unknown'), s.repo_id
			UNION ALL
			SELECT coalesce(NULLIF(cf.language, ''), 'unknown') AS language,
			       cf.repo_id,
			       COUNT(*)::bigint AS file_count,
			       MAX(cf.indexed_at) AS last_indexed_at
			FROM missing_repos mr
			JOIN content_files cf ON cf.repo_id = mr.repo_id
			GROUP BY coalesce(NULLIF(cf.language, ''), 'unknown'), cf.repo_id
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
	inventory, err := cr.queryRepositoryLanguageInventoryRows(ctx, query, args)
	if err == nil {
		span.SetAttributes(attribute.String("eshu.language_inventory.source", "rollup_summary"))
		return inventory, nil
	}
	if !isUndefinedTableError(err) {
		span.RecordError(err)
		return nil, err
	}
	span.SetAttributes(
		attribute.String("db.sql.table", "content_files"),
		attribute.String("eshu.language_inventory.source", "content_files_fallback"),
	)
	inventory, err = cr.repositoryLanguageInventoryFromContentFiles(ctx, limit, offset, allScopes, allowedRepositoryIDs, allowedScopeIDs)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	return inventory, nil
}

// ReadRepositoriesByLanguage reads the aggregate and bounded repository page
// in one PostgreSQL statement, so both reflect the same content-index snapshot.
// It reads repository_content_coverage_summaries first (#13599), unions any
// unsummarized repositories from content_files so partial or empty summary
// rollups never drop repositories, and falls back to content_files directly
// when the summary table does not exist (42P01).
func (cr *ContentReader) ReadRepositoriesByLanguage(
	ctx context.Context,
	languages []string,
	limit int,
	offset int,
	allScopes bool,
	allowedRepositoryIDs []string,
	allowedScopeIDs []string,
) (RepositoryLanguageAggregate, []RepositoryLanguageRepository, error) {
	if cr == nil || cr.db == nil || len(languages) == 0 {
		return RepositoryLanguageAggregate{}, nil, nil
	}
	if limit <= 0 {
		aggregate, err := cr.CountRepositoriesByLanguage(ctx, languages, allScopes, allowedRepositoryIDs, allowedScopeIDs)
		return aggregate, nil, err
	}
	if offset < 0 {
		offset = 0
	}
	ctx, span := cr.tracer.Start(ctx, "postgres.query", trace.WithAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", "read_repositories_by_language"),
		attribute.String("db.sql.table", "repository_content_coverage_summaries"),
	))
	defer span.End()

	where := "WHERE (lang->>'file_count')::bigint > 0 AND coalesce(NULLIF(lang->>'language', ''), 'unknown') = ANY($1)"
	args := []any{array.Of(languages), limit, offset}
	if !allScopes {
		where += " AND (s.repo_id = ANY($4) OR s.repo_id = ANY($5))"
		args = append(args, array.Of(allowedRepositoryIDs), array.Of(allowedScopeIDs))
	}
	withPrefix, missingCTE := languageInventoryMissingReposCTE(allScopes, 4, 5)
	query := `
        ` + withPrefix + missingCTE + `
        ` + repositoryLanguageCatalogBody + `
        language_rows AS MATERIALIZED (
            SELECT s.repo_id,
                   coalesce(NULLIF(lang->>'language', ''), 'unknown') AS language,
                   SUM((lang->>'file_count')::bigint)::bigint AS file_count,
                   MAX(s.file_indexed_at) AS last_indexed_at
            FROM repository_content_coverage_summaries s
            CROSS JOIN LATERAL jsonb_array_elements(s.languages) AS lang
            ` + where + `
            GROUP BY s.repo_id, coalesce(NULLIF(lang->>'language', ''), 'unknown')
            UNION ALL
            SELECT cf.repo_id,
                   coalesce(NULLIF(cf.language, ''), 'unknown') AS language,
                   COUNT(*)::bigint AS file_count,
                   MAX(cf.indexed_at) AS last_indexed_at
            FROM missing_repos mr
            JOIN content_files cf ON cf.repo_id = mr.repo_id
            WHERE coalesce(NULLIF(cf.language, ''), 'unknown') = ANY($1)
            GROUP BY cf.repo_id, coalesce(NULLIF(cf.language, ''), 'unknown')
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
	aggregate, repos, err := cr.queryReadRepositoriesByLanguage(ctx, query, args)
	if err == nil {
		span.SetAttributes(attribute.String("eshu.language_inventory.source", "rollup_summary"))
		return aggregate, repos, nil
	}
	if !isUndefinedTableError(err) {
		span.RecordError(err)
		return RepositoryLanguageAggregate{}, nil, err
	}
	span.SetAttributes(
		attribute.String("db.sql.table", "content_files"),
		attribute.String("eshu.language_inventory.source", "content_files_fallback"),
	)
	aggregate, repos, err = cr.readRepositoriesByLanguageFromContentFiles(ctx, languages, limit, offset, allScopes, allowedRepositoryIDs, allowedScopeIDs)
	if err != nil {
		span.RecordError(err)
		return RepositoryLanguageAggregate{}, nil, err
	}
	return aggregate, repos, nil
}
