// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/codequery/deadcode"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var _ deadcode.DeadCodeScopeExactnessStore = (*ContentReader)(nil)

const deadCodeScopeExactnessFileCoverageQuery = `
WITH code_files AS (
	SELECT cf.relative_path,
	       CASE
	           WHEN coalesce(trim(cf.language), '') = '' THEN 'unknown'
	           ELSE lower(trim(cf.language))
	       END AS lang
	FROM content_files AS cf
	WHERE cf.repo_id = $1
	  AND (
	      lower(trim(coalesce(cf.language, ''))) IN (
	          'go', 'python', 'typescript', 'tsx', 'javascript', 'jsx',
	          'java', 'rust', 'ruby', 'php', 'c_sharp', 'csharp', 'c#',
	          'c', 'cpp', 'c++', 'kotlin', 'scala', 'swift', 'dart',
	          'elixir', 'haskell', 'perl', 'groovy', 'sql'
	      )
	      OR lower(cf.relative_path) ~ '\.(go|py|ts|tsx|js|jsx|java|rs|rb|php|cs|c|cc|cpp|h|hpp|kt|kts|scala|swift|dart|ex|exs|hs|pl|pm|groovy|sql)$'
	  )
),
covered_files AS (
	SELECT DISTINCT e.relative_path
	FROM content_entities AS e
	WHERE e.repo_id = $1
	  AND lower(coalesce(e.metadata->>'exact_resolution_covered', '')) = 'true'
)
SELECT count(DISTINCT code_files.relative_path) AS total_code_files,
       count(DISTINCT covered_files.relative_path) AS exact_covered_files,
       coalesce(
           jsonb_agg(DISTINCT code_files.lang) FILTER (WHERE code_files.lang IS NOT NULL),
           '[]'::jsonb
       ) AS languages
FROM code_files
LEFT JOIN covered_files
  ON covered_files.relative_path = code_files.relative_path
`

const deadCodeScopeExactnessEntityMetadataQuery = `
WITH repo_entities AS (
	SELECT e.metadata
	FROM content_entities AS e
	WHERE e.repo_id = $1
	  AND e.metadata IS NOT NULL
),
exact_sources AS (
	SELECT DISTINCT lower(trim(e.metadata->>'exact_resolution_source')) AS val
	FROM repo_entities AS e
	WHERE coalesce(trim(e.metadata->>'exact_resolution_source'), '') <> ''
),
scope_blockers AS (
	SELECT DISTINCT trim(b.val) AS val
	FROM repo_entities AS e
	CROSS JOIN LATERAL (
		SELECT jsonb_array_elements_text(e.metadata->'exactness_blockers') AS val
		WHERE jsonb_typeof(e.metadata->'exactness_blockers') = 'array'
		UNION ALL
		SELECT jsonb_array_elements_text(e.metadata->'scope_exactness_blockers') AS val
		WHERE jsonb_typeof(e.metadata->'scope_exactness_blockers') = 'array'
	) AS b
	WHERE trim(b.val) <> ''
),
frameworks AS (
	SELECT DISTINCT lower(trim(e.metadata->>'framework')) AS val
	FROM repo_entities AS e
	WHERE coalesce(trim(e.metadata->>'framework'), '') <> ''
)
SELECT coalesce((SELECT jsonb_agg(val ORDER BY val) FROM exact_sources), '[]'::jsonb) AS exact_sources,
       coalesce((SELECT jsonb_agg(val ORDER BY val) FROM scope_blockers), '[]'::jsonb) AS scope_blockers,
       coalesce((SELECT jsonb_agg(val ORDER BY val) FROM frameworks), '[]'::jsonb) AS frameworks
`

const deadCodeScopeExactnessGenerationQuery = `
WITH producer_scopes AS (
	SELECT scope.scope_id,
	       scope.active_generation_id,
	       generation.is_delta
	FROM ingestion_scopes AS scope
	JOIN scope_generations AS generation
	  ON generation.generation_id = scope.active_generation_id
	 AND generation.status = 'active'
	WHERE scope.scope_kind = 'repository'
	  AND scope.source_key = $1
	  AND scope.active_generation_id IS NOT NULL
),
producer_status AS (
	SELECT count(*) > 0
	       AND coalesce(bool_and(NOT ps.is_delta), false)
	       AND coalesce(bool_and(
	           EXISTS (
	               SELECT 1
	               FROM fact_work_items AS w
	               WHERE w.scope_id = ps.scope_id
	                 AND w.generation_id = ps.active_generation_id
	                 AND w.stage = 'reducer'
	                 AND w.domain = 'code_call_materialization'
	                 AND w.status = 'succeeded'
	           )
	           AND EXISTS (
	               SELECT 1
	               FROM fact_work_items AS w
	               WHERE w.scope_id = ps.scope_id
	                 AND w.generation_id = ps.active_generation_id
	                 AND w.stage = 'reducer'
	                 AND w.domain = 'inheritance_materialization'
	                 AND w.status = 'succeeded'
	           )
	           AND NOT EXISTS (
	               SELECT 1
	               FROM fact_work_items AS w
	               WHERE w.scope_id = ps.scope_id
	                 AND w.generation_id = ps.active_generation_id
	                 AND w.stage = 'reducer'
	                 AND w.domain IN ('code_call_materialization', 'inheritance_materialization')
	                 AND w.status <> 'succeeded'
	           )
	           AND NOT EXISTS (
	               SELECT 1
	               FROM shared_projection_intents AS intent
	               WHERE intent.scope_id = ps.scope_id
	                 AND intent.generation_id = ps.active_generation_id
	                 AND intent.projection_domain IN ('code_calls', 'inheritance_edges')
	                 AND intent.completed_at IS NULL
	           )
	       ), false) AS producer_generation_complete
	FROM producer_scopes AS ps
)
SELECT (SELECT producer_generation_complete FROM producer_status) AS producer_generation_complete,
       EXISTS (
           SELECT 1
           FROM ingestion_scopes AS active_scope
           JOIN scope_generations AS active_gen
             ON active_gen.generation_id = active_scope.active_generation_id
            AND active_gen.status = 'active'
           JOIN fact_work_items AS work
             ON work.scope_id = active_scope.scope_id
            AND work.generation_id = active_scope.active_generation_id
           WHERE active_scope.scope_kind = 'repository'
             AND active_scope.active_generation_id IS NOT NULL
             AND work.stage = 'reducer'
             AND work.domain IN ('code_call_materialization', 'inheritance_materialization')
             AND work.status <> 'succeeded'
       ) AS pending_reducer_work
`

// DeadCodeScopeExactness aggregates repository-wide code-file exactness
// coverage, entity metadata blockers/frameworks, non-delta producer generation
// completeness, and pending reducer work using only existing eshu_api_read
// granted columns.
func (cr *ContentReader) DeadCodeScopeExactness(
	ctx context.Context,
	repoID string,
	_ string,
) (deadcode.DeadCodeScopeExactness, error) {
	repoID = strings.TrimSpace(repoID)
	if cr == nil || cr.db == nil || repoID == "" {
		return deadcode.DeadCodeScopeExactness{}, nil
	}

	ctx, span := cr.tracer.Start(
		ctx,
		"postgres.query",
		trace.WithAttributes(
			attribute.String("db.system", "postgresql"),
			attribute.String("db.operation", "dead_code_scope_exactness"),
			attribute.String("db.sql.table", "content_files"),
		),
	)
	defer span.End()

	var (
		totalCodeFiles    int
		exactCoveredFiles int
		rawLanguages      []byte
	)
	if err := cr.db.QueryRowContext(ctx, deadCodeScopeExactnessFileCoverageQuery, repoID).Scan(
		&totalCodeFiles,
		&exactCoveredFiles,
		&rawLanguages,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return deadcode.DeadCodeScopeExactness{}, nil
		}
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("dead-code scope exactness file coverage: %w", err)
	}
	languages, err := decodeExactnessStringArray(rawLanguages)
	if err != nil {
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("decode dead-code scope exactness languages: %w", err)
	}
	if totalCodeFiles == 0 {
		span.SetAttributes(attribute.Int("dead_code.total_code_files", 0))
		return deadcode.DeadCodeScopeExactness{
			Available:      true,
			TotalCodeFiles: 0,
			Languages:      languages,
		}, nil
	}

	var (
		rawExactSources  []byte
		rawScopeBlockers []byte
		rawFrameworks    []byte
	)
	if err := cr.db.QueryRowContext(ctx, deadCodeScopeExactnessEntityMetadataQuery, repoID).Scan(
		&rawExactSources,
		&rawScopeBlockers,
		&rawFrameworks,
	); err != nil {
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("dead-code scope exactness entity metadata: %w", err)
	}
	exactSources, err := decodeExactnessStringArray(rawExactSources)
	if err != nil {
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("decode dead-code scope exactness sources: %w", err)
	}
	scopeBlockers, err := decodeExactnessStringArray(rawScopeBlockers)
	if err != nil {
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("decode dead-code scope exactness blockers: %w", err)
	}
	frameworks, err := decodeExactnessStringArray(rawFrameworks)
	if err != nil {
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("decode dead-code scope exactness frameworks: %w", err)
	}

	var (
		producerGenerationComplete bool
		pendingReducerWork         bool
	)
	if err := cr.db.QueryRowContext(ctx, deadCodeScopeExactnessGenerationQuery, repoID).Scan(
		&producerGenerationComplete,
		&pendingReducerWork,
	); err != nil {
		span.RecordError(err)
		return deadcode.DeadCodeScopeExactness{}, fmt.Errorf("dead-code scope exactness generation state: %w", err)
	}

	span.SetAttributes(
		attribute.Int("dead_code.total_code_files", totalCodeFiles),
		attribute.Int("dead_code.exact_covered_files", exactCoveredFiles),
		attribute.Bool("dead_code.producer_generation_complete", producerGenerationComplete),
		attribute.Bool("dead_code.pending_reducer_work", pendingReducerWork),
	)

	return deadcode.DeadCodeScopeExactness{
		Available:                  true,
		TotalCodeFiles:             totalCodeFiles,
		ExactCoveredFiles:          exactCoveredFiles,
		Languages:                  languages,
		ExactSources:               exactSources,
		ScopeBlockers:              scopeBlockers,
		Frameworks:                 frameworks,
		ProducerGenerationComplete: producerGenerationComplete,
		PendingReducerWork:         pendingReducerWork,
	}, nil
}

func decodeExactnessStringArray(raw []byte) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(trimmed, &values); err != nil {
		return nil, err
	}
	cleaned := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			cleaned = append(cleaned, v)
		}
	}
	slices.Sort(cleaned)
	return slices.Compact(cleaned), nil
}
