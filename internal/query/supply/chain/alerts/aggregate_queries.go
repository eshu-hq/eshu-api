// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package alerts

// SQL for the reducer-owned security-alert reconciliation aggregate read model.
//
// Active generations resolve FIRST (#928): active_generations materializes
// the narrow (scope_id, active_generation_id) pairs whose generation is
// status='active', then an optimization-fenced LATERAL probe (OFFSET 0) per
// pair reads fact_records by (scope_id, generation_id, fact_kind) equality --
// the probe predicate of fact_records_scope_generation_idx -- so historical
// generations are never scanned. The previous shape materialized
// candidate_facts from fact_records across ALL generations (full payload
// included) before joining the active generation, on the theory that driving
// from the partial alert expression indexes beat looping scopes; at fleet
// scale that materialization exceeded the 30s Postgres deadline on the count
// and inventory routes and stalled the security posture security_alerts leg.
// OFFSET 0 prevents Postgres from flattening the lateral subquery into the
// outer query, keeping the per-generation Nested Loop + Index Scan plan shape
// stable and keeping the full payload blob out of the WindowAgg sort.
//
// Scaling note: this shape executes one index probe per active scope
// generation, including scopes with zero reconciliation facts. At very large
// active-scope counts (~40k+ active scopes), prefer a reducer-maintained
// current-state read model table or narrowing active_generations to scopes
// proven to emit reducer_security_alert_reconciliation.
//
// Requested repository scope ($1), provider/package/CVE/GHSA filters ($2-$5),
// and the scoped-token grant set ($8) apply inside the probe, before ranking,
// so aggregate totals and inventory buckets never include reconciliation rows
// outside a scoped caller's granted repositories, and the post-rank
// state/status filters ($6/$7) apply exactly as before.
//
// All SQL text below is unexported; aggregates_test.go pins the exact text
// and grant-predicate ordering in-package
// (TestSecurityAlertReconciliationAggregateQueriesUseCurrentProviderAlertRows,
// TestSecurityAlertReconciliationInventoryQueriesResolveActiveGenerationsFirst,
// TestSecurityAlertReconciliationAggregateSourceFreshnessUsesCurrentFactAlias).

const aggregateRankingCTE = `
WITH active_generations AS MATERIALIZED (
  SELECT
      scope.scope_id,
      scope.active_generation_id AS generation_id
  FROM ingestion_scopes AS scope
  JOIN scope_generations AS generation
    ON generation.scope_id = scope.scope_id
   AND generation.generation_id = scope.active_generation_id
  WHERE scope.active_generation_id IS NOT NULL
    AND generation.status = 'active'
),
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
          COALESCE(NULLIF(fact.cve_ids, 'null'::jsonb), '[]'::jsonb),
          COALESCE(NULLIF(fact.ghsa_ids, 'null'::jsonb), '[]'::jsonb)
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
        fact.payload->>'provider' AS provider,
        fact.payload->>'provider_alert_id' AS provider_alert_id,
        fact.payload->>'provider_alert_number' AS provider_alert_number,
        fact.payload->>'provider_repository_id' AS provider_repository_id,
        fact.payload->>'scope_id' AS payload_scope_id,
        fact.payload->>'repository_id' AS repository_id,
        fact.payload->>'package_id' AS package_id,
        fact.payload->>'provider_state' AS provider_state,
        fact.payload->>'reconciliation_status' AS reconciliation_status,
        fact.payload->>'source_freshness' AS source_freshness,
        fact.payload->>'collection_coverage_state' AS collection_coverage_state,
        fact.payload->'cve_ids' AS cve_ids,
        fact.payload->'ghsa_ids' AS ghsa_ids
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

// aggregateRollupQuery computes the count handler's total and four grouped
// bucket rollups (reconciliation_status, provider, provider_state, and
// source_freshness) in a single pass via GROUP BY GROUPING SETS (#12415).
const aggregateRollupQuery = aggregateRankingCTE + `,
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

// AggregateRollupSQL is the single-pass GROUPING SETS statement executed by
// CountSecurityAlertReconciliations. Exported as a constant so live PostgreSQL
// EXPLAIN proofs measure the exact shipped statement text.
const AggregateRollupSQL = aggregateRollupQuery

// inventoryQueryTemplate is the paginated grouped-bucket inventory query
// template; the substituted group-by expression comes from
// inventoryGroupExpression and reads the extracted current_fact columns.
const inventoryQueryTemplate = aggregateRankingCTE + `
SELECT %s AS bucket, COUNT(*) AS bucket_count
FROM security_alert_current AS current_fact
WHERE current_fact.security_alert_current_rank = 1
  AND ($6 = '' OR current_fact.provider_state = $6)
  AND ($7 = '' OR current_fact.reconciliation_status = $7)
GROUP BY bucket
ORDER BY bucket_count DESC, bucket
LIMIT $9 OFFSET $10;
`
