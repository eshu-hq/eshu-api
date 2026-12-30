// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package alerts

// SQL for the reducer-owned security-alert reconciliation aggregate read model.
//
// Active generations resolve FIRST and narrow to scope_kind = 'security_alert'
// (#937) so 40k+ unrelated active scopes (e.g. vulnerability_intelligence, git,
// terraform) are never probed. For each active security_alert generation, the
// optimization-fenced LATERAL (OFFSET 0) reads the reducer-maintained scalar
// current-state table security_alert_reconciliations_current (migration 004,
// zero TOASTed JSONB extractions), falling back per-generation to fact_records
// ONLY when that active generation has not yet been materialized in the read
// model table (for example, an active generation ingested before the reducer
// has run its first post-migration pass). Migration 004 + eshu_api_read grants
// are a required pre-deploy prerequisite under pgpools.ProbeRead; the 42P01
// fallback CTE below is strictly defensive for stores wired without ProbeRead
// or post-boot table absence.
//
// Requested repository scope ($1), provider/package/CVE/GHSA filters ($2-$5),
// and the scoped-token grant set ($8) apply inside the probe, before ranking,
// so aggregate totals and inventory buckets never include reconciliation rows
// outside a scoped caller's granted repositories, and the post-rank
// state/status filters ($6/$7) apply exactly as before.

const activeAlertGenerationsCTE = `
WITH active_generations AS MATERIALIZED (
  SELECT
      scope.scope_id,
      scope.active_generation_id AS generation_id
  FROM ingestion_scopes AS scope
  JOIN scope_generations AS generation
    ON generation.scope_id = scope.scope_id
   AND generation.generation_id = scope.active_generation_id
  WHERE scope.active_generation_id IS NOT NULL
    AND scope.scope_kind = 'security_alert'
    AND generation.status = 'active'
),`

const aggregateRankingCTE = activeAlertGenerationsCTE + `
security_alert_current AS (
  SELECT
      fact.provider,
      fact.provider_state,
      fact.reconciliation_status,
      fact.repository_id,
      fact.package_id,
      fact.source_freshness,
      fact.collection_coverage_state,
      ROW_NUMBER() OVER (
        PARTITION BY
          COALESCE(NULLIF(fact.provider, ''), 'unknown'),
          COALESCE(NULLIF(fact.provider_alert_id, ''), NULLIF(fact.provider_alert_number, ''), 'unknown'),
          COALESCE(NULLIF(fact.provider_repository_id, ''), NULLIF(fact.payload_scope_id, ''), NULLIF(fact.repository_id, ''), 'unknown'),
          COALESCE(NULLIF(fact.package_id, ''), 'unknown'),
          COALESCE(fact.cve_ids, '{}'::text[]),
          COALESCE(fact.ghsa_ids, '{}'::text[])
        ORDER BY
          fact.observed_at DESC,
          fact.ingested_at DESC,
          CASE fact.reconciliation_status
            WHEN 'stale' THEN 50
            WHEN 'matched' THEN 40
            WHEN 'unmatched' THEN 30
            WHEN 'fixed' THEN 20
            WHEN 'dismissed' THEN 20
            WHEN 'provider_only' THEN 0
            ELSE 10
          END DESC,
          fact.fact_id DESC
      ) AS security_alert_current_rank
  FROM active_generations AS active
  JOIN LATERAL (
    SELECT
        fact.fact_id,
        fact.observed_at,
        fact.ingested_at,
        fact.provider,
        fact.provider_alert_id,
        fact.provider_alert_number,
        fact.provider_repository_id,
        fact.payload_scope_id,
        fact.repository_id,
        fact.package_id,
        fact.provider_state,
        fact.reconciliation_status,
        fact.source_freshness,
        fact.collection_coverage_state,
        fact.cve_ids,
        fact.ghsa_ids
    FROM security_alert_reconciliations_current AS fact
    WHERE fact.scope_id = active.scope_id
      AND fact.generation_id = active.generation_id
      AND (
        COALESCE(cardinality($1::text[]), 0) = 0
        OR fact.repository_id = ANY($1::text[])
        OR fact.provider_repository_id = ANY($1::text[])
        OR fact.payload_scope_id = ANY($1::text[])
      )
      AND ($2 = '' OR fact.provider = $2)
      AND ($3 = '' OR fact.package_id = $3)
      AND ($4 = '' OR $4 = ANY(fact.cve_ids))
      AND ($5 = '' OR $5 = ANY(fact.ghsa_ids))
      AND (
        COALESCE(cardinality($8::text[]), 0) = 0
        OR fact.repository_id = ANY($8::text[])
        OR fact.provider_repository_id = ANY($8::text[])
        OR fact.payload_scope_id = ANY($8::text[])` + shardGrantMatch8 + `
      )
    UNION ALL
    SELECT
        fact.fact_id,
        fact.observed_at,
        fact.ingested_at,
        COALESCE(fact.payload->>'provider', '') AS provider,
        COALESCE(fact.payload->>'provider_alert_id', '') AS provider_alert_id,
        COALESCE(fact.payload->>'provider_alert_number', '') AS provider_alert_number,
        COALESCE(fact.payload->>'provider_repository_id', '') AS provider_repository_id,
        COALESCE(fact.payload->>'scope_id', '') AS payload_scope_id,
        COALESCE(fact.payload->>'repository_id', '') AS repository_id,
        COALESCE(fact.payload->>'package_id', '') AS package_id,
        COALESCE(fact.payload->>'provider_state', '') AS provider_state,
        COALESCE(fact.payload->>'reconciliation_status', '') AS reconciliation_status,
        COALESCE(fact.payload->>'source_freshness', '') AS source_freshness,
        COALESCE(fact.payload->>'collection_coverage_state', '') AS collection_coverage_state,
        CASE
          WHEN jsonb_typeof(fact.payload->'cve_ids') = 'array'
            THEN ARRAY(SELECT jsonb_array_elements_text(fact.payload->'cve_ids'))
          ELSE '{}'::text[]
        END AS cve_ids,
        CASE
          WHEN jsonb_typeof(fact.payload->'ghsa_ids') = 'array'
            THEN ARRAY(SELECT jsonb_array_elements_text(fact.payload->'ghsa_ids'))
          ELSE '{}'::text[]
        END AS ghsa_ids
    FROM fact_records AS fact
    -- Per-generation NOT EXISTS relies on core's reconciliation.Store
    -- materializing each (scope_id, generation_id) batch atomically under one
    -- per-scope advisory lock in a single transaction (eshu#13605), so an
    -- active generation is either materialized for its committed batch or
    -- absent.
    WHERE NOT EXISTS (
        SELECT 1
        FROM security_alert_reconciliations_current AS current_row
        WHERE current_row.scope_id = active.scope_id
          AND current_row.generation_id = active.generation_id
      )
      AND fact.scope_id = active.scope_id
      AND fact.generation_id = active.generation_id
      AND fact.fact_kind = 'reducer_security_alert_reconciliation'
      AND fact.is_tombstone = FALSE
      AND fact.domain_family = 'reducer_derived'
      AND (
        COALESCE(cardinality($1::text[]), 0) = 0
        OR fact.payload->>'repository_id' = ANY($1::text[])
        OR fact.payload->>'provider_repository_id' = ANY($1::text[])
        OR fact.payload->>'scope_id' = ANY($1::text[])
      )
      AND ($2 = '' OR fact.payload->>'provider' = $2)
      AND ($3 = '' OR fact.payload->>'package_id' = $3)
      AND ($4 = '' OR fact.payload->'cve_ids' ? $4)
      AND ($5 = '' OR fact.payload->'ghsa_ids' ? $5)
      AND (
        COALESCE(cardinality($8::text[]), 0) = 0
        OR fact.payload->>'repository_id' = ANY($8::text[])
        OR fact.payload->>'provider_repository_id' = ANY($8::text[])
        OR fact.payload->>'scope_id' = ANY($8::text[])` + shardGrantMatch8 + `
      )
    OFFSET 0
  ) AS fact ON TRUE
)
`

// aggregateFallbackRankingCTE serves pre-migration databases where
// security_alert_reconciliations_current does not exist yet (PostgreSQL 42P01),
// while still enforcing scope.scope_kind = 'security_alert' narrowing (#937).
const aggregateFallbackRankingCTE = activeAlertGenerationsCTE + `
security_alert_current AS (
  SELECT
      fact.provider,
      fact.provider_state,
      fact.reconciliation_status,
      fact.repository_id,
      fact.package_id,
      fact.source_freshness,
      fact.collection_coverage_state,
      ROW_NUMBER() OVER (
        PARTITION BY
          COALESCE(NULLIF(fact.provider, ''), 'unknown'),
          COALESCE(NULLIF(fact.provider_alert_id, ''), NULLIF(fact.provider_alert_number, ''), 'unknown'),
          COALESCE(NULLIF(fact.provider_repository_id, ''), NULLIF(fact.payload_scope_id, ''), NULLIF(fact.repository_id, ''), 'unknown'),
          COALESCE(NULLIF(fact.package_id, ''), 'unknown'),
          COALESCE(fact.cve_ids, '{}'::text[]),
          COALESCE(fact.ghsa_ids, '{}'::text[])
        ORDER BY
          fact.observed_at DESC,
          fact.ingested_at DESC,
          CASE fact.reconciliation_status
            WHEN 'stale' THEN 50
            WHEN 'matched' THEN 40
            WHEN 'unmatched' THEN 30
            WHEN 'fixed' THEN 20
            WHEN 'dismissed' THEN 20
            WHEN 'provider_only' THEN 0
            ELSE 10
          END DESC,
          fact.fact_id DESC
      ) AS security_alert_current_rank
  FROM active_generations AS active
  JOIN LATERAL (
    SELECT
        fact.fact_id,
        fact.observed_at,
        fact.ingested_at,
        COALESCE(fact.payload->>'provider', '') AS provider,
        COALESCE(fact.payload->>'provider_alert_id', '') AS provider_alert_id,
        COALESCE(fact.payload->>'provider_alert_number', '') AS provider_alert_number,
        COALESCE(fact.payload->>'provider_repository_id', '') AS provider_repository_id,
        COALESCE(fact.payload->>'scope_id', '') AS payload_scope_id,
        COALESCE(fact.payload->>'repository_id', '') AS repository_id,
        COALESCE(fact.payload->>'package_id', '') AS package_id,
        COALESCE(fact.payload->>'provider_state', '') AS provider_state,
        COALESCE(fact.payload->>'reconciliation_status', '') AS reconciliation_status,
        COALESCE(fact.payload->>'source_freshness', '') AS source_freshness,
        COALESCE(fact.payload->>'collection_coverage_state', '') AS collection_coverage_state,
        CASE
          WHEN jsonb_typeof(fact.payload->'cve_ids') = 'array'
            THEN ARRAY(SELECT jsonb_array_elements_text(fact.payload->'cve_ids'))
          ELSE '{}'::text[]
        END AS cve_ids,
        CASE
          WHEN jsonb_typeof(fact.payload->'ghsa_ids') = 'array'
            THEN ARRAY(SELECT jsonb_array_elements_text(fact.payload->'ghsa_ids'))
          ELSE '{}'::text[]
        END AS ghsa_ids
    FROM fact_records AS fact
    WHERE fact.scope_id = active.scope_id
      AND fact.generation_id = active.generation_id
      AND fact.fact_kind = 'reducer_security_alert_reconciliation'
      AND fact.is_tombstone = FALSE
      AND fact.domain_family = 'reducer_derived'
      AND (
        COALESCE(cardinality($1::text[]), 0) = 0
        OR fact.payload->>'repository_id' = ANY($1::text[])
        OR fact.payload->>'provider_repository_id' = ANY($1::text[])
        OR fact.payload->>'scope_id' = ANY($1::text[])
      )
      AND ($2 = '' OR fact.payload->>'provider' = $2)
      AND ($3 = '' OR fact.payload->>'package_id' = $3)
      AND ($4 = '' OR fact.payload->'cve_ids' ? $4)
      AND ($5 = '' OR fact.payload->'ghsa_ids' ? $5)
      AND (
        COALESCE(cardinality($8::text[]), 0) = 0
        OR fact.payload->>'repository_id' = ANY($8::text[])
        OR fact.payload->>'provider_repository_id' = ANY($8::text[])
        OR fact.payload->>'scope_id' = ANY($8::text[])` + shardGrantMatch8 + `
      )
    OFFSET 0
  ) AS fact ON TRUE
)
`

// sourceFreshnessGroupExpr is the group-by expression for the
// by-source-freshness aggregate bucket. It reads the extracted
// current_fact columns the ranking CTE now produces.
const sourceFreshnessGroupExpr = `
COALESCE(
  NULLIF(current_fact.source_freshness, ''),
  CASE
    WHEN current_fact.collection_coverage_state = 'incomplete' THEN 'partial'
    ELSE 'active'
  END
)
`

const aggregateRollupTail = `,
filtered_current AS (
  SELECT
      COALESCE(NULLIF(current_fact.reconciliation_status, ''), 'unknown') AS reconciliation_status,
      COALESCE(NULLIF(current_fact.provider, ''), 'unknown') AS provider,
      COALESCE(NULLIF(current_fact.provider_state, ''), 'unknown') AS provider_state,
      ` + sourceFreshnessGroupExpr + ` AS source_freshness
  FROM security_alert_current AS current_fact
  WHERE current_fact.security_alert_current_rank = 1
    AND ($6 = '' OR current_fact.provider_state = $6)
    AND ($7 = '' OR current_fact.reconciliation_status = $7)
)
SELECT
    GROUPING(reconciliation_status) AS grouping_reconciliation_status,
    GROUPING(provider) AS grouping_provider,
    GROUPING(provider_state) AS grouping_provider_state,
    GROUPING(source_freshness) AS grouping_source_freshness,
    reconciliation_status,
    provider,
    provider_state,
    source_freshness,
    COUNT(*) AS bucket_count
FROM filtered_current
GROUP BY GROUPING SETS (
    (),
    (reconciliation_status),
    (provider),
    (provider_state),
    (source_freshness)
);
`

// aggregateRollupQuery computes the count handler's total and four grouped
// bucket rollups (reconciliation_status, provider, provider_state, and
// source_freshness) in a single pass via GROUP BY GROUPING SETS (#12415).
const aggregateRollupQuery = aggregateRankingCTE + aggregateRollupTail

// aggregateFallbackRollupQuery is used only when the target database has not
// yet applied migration 004_security_alert_reconciliations_current.sql.
const aggregateFallbackRollupQuery = aggregateFallbackRankingCTE + aggregateRollupTail

// AggregateRollupSQL is the single-pass GROUPING SETS statement executed by
// CountSecurityAlertReconciliations. Exported as a constant so live PostgreSQL
// EXPLAIN proofs measure the exact shipped statement text.
const AggregateRollupSQL = aggregateRollupQuery

const inventoryQueryTail = `
SELECT %s AS bucket, COUNT(*) AS bucket_count
FROM security_alert_current AS current_fact
WHERE current_fact.security_alert_current_rank = 1
  AND ($6 = '' OR current_fact.provider_state = $6)
  AND ($7 = '' OR current_fact.reconciliation_status = $7)
GROUP BY bucket
ORDER BY bucket_count DESC, bucket
LIMIT $9 OFFSET $10;
`

// inventoryQueryTemplate is the paginated grouped-bucket inventory query
// template; the substituted group-by expression comes from
// inventoryGroupExpression and reads the extracted current_fact columns.
const inventoryQueryTemplate = aggregateRankingCTE + inventoryQueryTail

// inventoryFallbackQueryTemplate serves pre-migration databases without
// security_alert_reconciliations_current (42P01).
const inventoryFallbackQueryTemplate = aggregateFallbackRankingCTE + inventoryQueryTail
