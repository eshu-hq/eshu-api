// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const activeCollectorScopesCTE = `active_scopes AS (
SELECT
    scope.collector_kind,
    scope.scope_id,
    scope.active_generation_id AS generation_id,
    scope.source_system,
    COALESCE(NULLIF(BTRIM(scope.payload ->> 'instance_id'), ''), '') AS scope_instance_id,
    generation.observed_at,
    generation.ingested_at,
    generation.activated_at,
    COALESCE((generation.payload ->> 'stream_dropped')::boolean, false) AS stream_dropped
FROM ingestion_scopes AS scope
JOIN scope_generations AS generation
  ON generation.scope_id = scope.scope_id
 AND generation.generation_id = scope.active_generation_id
WHERE scope.active_generation_id IS NOT NULL
  AND scope.collector_kind IN (
    'aws',
    'ci_cd_run',
    'cloudflare',
    'documentation',
    'git',
    'grafana',
    'jira',
    'kubernetes_live',
    'loki',
    'oci_registry',
    'package_registry',
    'pagerduty',
    'prometheus_mimir',
    'sbom_attestation',
    'scanner_worker',
    'security_alert',
    'tempo',
    'terraform_state',
    'vault_live',
    'vulnerability_intelligence'
)
  AND generation.status = 'active'
)`

type sourceLatchState struct {
	engaged   bool
	engagedAt time.Time
}

func engagedFor(latch sourceLatchState, now time.Time) time.Duration {
	if latch.engaged && !latch.engagedAt.IsZero() && now.After(latch.engagedAt) {
		return now.Sub(latch.engagedAt)
	}
	return 0
}

var claimableReadySQL = fmt.Sprintf("((work.domain NOT IN (SELECT domain FROM reducer_claim_readiness_domains)\n            OR %s)\n           AND parked_wait.parked IS NULL)",
	reducerClaimReadinessGateSQL("work", "readiness_req", "readiness_phase"))

// parkedWaitProbeSQL is the one wait-row probe the signal queries join: at
// most one lookup per scanned retrying row, none for any other status.
const parkedWaitProbeSQL = `LEFT JOIN LATERAL (
  SELECT TRUE AS parked
  FROM reducer_waiting_items AS wait
  WHERE work.status = 'retrying'
    AND wait.work_item_id = work.work_item_id
  LIMIT 1
) AS parked_wait ON TRUE
`

// sourceClaimableSignalQuery reads the per-source claimable reducer signal
// in one grouped statement (#10882 decision 1, #11512): for every source
// system, the age of its oldest claimable outstanding reducer row and its
// claimable depth. Claimable means active generation (per the shared
// active_fact_work_items semantics), pending or retrying, visible now, and
// passing the reducer claim's readiness gate, so deliberately gated
// future-visible rows and rows still waiting on canonical phases never
// throttle a source. Conflict-fenced rows stay counted: they wait on a holder
// the reducer itself finishes, so they drain without intake. Source
// attribution matches the queue observer: payload source_system, falling back
// to the scope's source_system.
//
// Both the grouped publication query and the bounded claim-hot consult probe
// (boundedSourceSignalQuery) are assembled by buildSourceClaimableSignalQuery
// so candidate selection, active-generation filtering, parked-wait probing,
// readiness gating, and aggregate columns stay byte-identical and cannot drift.
// Materializing candidate_work first lets PostgreSQL drive the single-table
// scan from the partial claimable-source index
// (fact_work_items_reducer_claimable_source_idx, migration 378), excluding
// historical succeeded rows, and resolves ingestion_scopes and scope_generations
// once per distinct (scope_id, generation_id) instead of once per work item.
var sourceClaimableSignalQuery = buildSourceClaimableSignalQuery(false)

// sourceBackpressureLatchQuery reads every reducer-source latch row. The
// row set is bounded by the source-system count, so one read serves every
// consult; a missing row reads as disengaged.
const sourceBackpressureLatchQuery = `
SELECT domain, engaged, engaged_at
FROM workflow_claim_pacing
WHERE signal = 'reducer_source'
`

// sourceSignalCache holds one grouped claimable-signal observation shared
// by a store's source-backpressure consults under SignalCacheTTL. The
// latch row stays authoritative in shared storage and is always read
// fresh; only the signal numbers may lag by the TTL.

const (
	sourceClaimablePayloadSourceExpr    = "COALESCE(NULLIF(BTRIM(work.payload->>'source_system'), ''), 'unknown')"
	sourceClaimableAttributedSourceExpr = "COALESCE(NULLIF(BTRIM(work.payload->>'source_system'), ''), NULLIF(BTRIM(scope.source_system), ''), 'unknown')"
	sourceClaimableProjectedSourceExpr  = "COALESCE(work.payload_source_system, NULLIF(BTRIM(scope.source_system), ''), 'unknown')"

	boundedSourceSignalSelectHead      = "SELECT " + sourceClaimableAttributedSourceExpr + " AS source_system,"
	sourceClaimableProjectedSelectHead = "SELECT " + sourceClaimableProjectedSourceExpr + " AS source_system,"
	boundedSourceSignalGroupTail       = "GROUP BY 1\nORDER BY source_system"

	sourceClaimableCandidateColumnsSQL = `  SELECT work.work_item_id,
         work.scope_id,
         work.generation_id,
         work.domain,
         work.status,
         work.payload,
         work.created_at,
         work.reopened_at,`

	sourceClaimableCandidateFromWhereSQL = `  FROM fact_work_items AS work
  WHERE work.stage = 'reducer'
    AND work.status IN ('pending', 'retrying')
    AND (work.visible_at IS NULL OR work.visible_at <= $1)`

	sourceClaimableCandidateScopesCTE = `candidate_scopes AS MATERIALIZED (
  SELECT scope.scope_id,
         scope.active_generation_id,
         scope.source_system
  FROM ingestion_scopes AS scope
  WHERE scope.scope_id = ANY (ARRAY(SELECT DISTINCT scope_id FROM distinct_work_scopes))
)`

	// sourceClaimableActiveScopesBodySQL mirrors activeFactWorkItemsPerRowCTE's
	// active-generation filter once per distinct (scope_id, generation_id).
	// Every row in candidate_work already has stage = 'reducer' and status IN
	// ('pending', 'retrying'), so the stale-generation exclusion depends only
	// on (scope_id, generation_id) and the scope's active generation. Guarding
	// the single LATERAL lookup with ws.generation_id IS DISTINCT FROM
	// scope.active_generation_id skips scope_generations altogether for
	// active-generation rows (relying on fact_work_items.generation_id's FK to
	// scope_generations(generation_id) ON DELETE CASCADE and global uniqueness
	// of generation_id; active-generation rows intentionally omit a redundant
	// scope_generations existence check) while preserving identical row
	// semantics for superseded, newer-pending, and null-active generations.
	sourceClaimableActiveScopesBodySQL = `  LEFT JOIN LATERAL (
    SELECT stale_generation.generation_id,
           stale_generation.status,
           stale_generation.ingested_at,
           active_generation.generation_id AS active_gen_id,
           active_generation.ingested_at AS active_ingested_at
    FROM scope_generations AS stale_generation
    LEFT JOIN scope_generations AS active_generation
      ON active_generation.generation_id = scope.active_generation_id
     AND active_generation.scope_id = scope.scope_id
    WHERE ws.generation_id IS DISTINCT FROM scope.active_generation_id
      AND stale_generation.generation_id = ws.generation_id
      AND stale_generation.scope_id = ws.scope_id
    LIMIT 1
  ) AS gen_check ON TRUE
  WHERE ws.generation_id = scope.active_generation_id
     OR (
       gen_check.generation_id IS NOT NULL
       AND NOT (
         (
           gen_check.active_gen_id IS NOT NULL
           AND ws.generation_id <> scope.active_generation_id
           AND (
             gen_check.ingested_at < gen_check.active_ingested_at
             OR (
               gen_check.ingested_at = gen_check.active_ingested_at
               AND gen_check.generation_id < gen_check.active_gen_id
             )
           )
         )
         OR (
           scope.active_generation_id IS NULL
           AND gen_check.status = 'superseded'
         )
       )
     )`

	sourceClaimableFromSQL = `FROM candidate_work AS work
JOIN active_work_scopes AS scope
  ON scope.scope_id = work.scope_id
 AND scope.generation_id = work.generation_id
` + parkedWaitProbeSQL
)

// sourceClaimableAggregateColumnsSQL holds the four shared signal aggregate
// columns so the grouped publication read and the bounded consult probe
// evaluate the exact same readiness and parked-wait FILTER expressions.
var sourceClaimableAggregateColumnsSQL = "       COALESCE(EXTRACT(EPOCH FROM ($1 - MIN(COALESCE(work.reopened_at, work.created_at)) FILTER (WHERE " + claimableReadySQL + "))), 0) AS oldest_age_seconds,\n" +
	"       COUNT(*) FILTER (WHERE " + claimableReadySQL + ") AS claimable_depth,\n" +
	"       COUNT(*) FILTER (WHERE COALESCE(work.reopened_at, work.created_at) < $2 AND " + claimableReadySQL + ") AS rows_past_engage_age,\n" +
	"       COUNT(*) FILTER (WHERE COALESCE(work.reopened_at, work.created_at) < $3 AND " + claimableReadySQL + ") AS rows_past_release_age"

// buildSourceClaimableSignalQuery assembles either the grouped publication
// query (bounded=false) or the single-source consult probe (bounded=true) from
// the shared CTE, join, readiness-gate, and aggregate fragments.
func buildSourceClaimableSignalQuery(bounded bool) string {
	var candidateWork, distinctScopes, scopeJoin, selectHead, tail string
	if bounded {
		candidateWork = sourceClaimableCandidateColumnsSQL + "\n" +
			"         $4::text AS payload_source_system\n" +
			sourceClaimableCandidateFromWhereSQL + "\n" +
			"    AND $4 <> 'unknown'\n" +
			"    AND " + sourceClaimablePayloadSourceExpr + " = $4\n" +
			"  UNION ALL\n" +
			sourceClaimableCandidateColumnsSQL + "\n" +
			"         NULLIF(BTRIM(work.payload->>'source_system'), '') AS payload_source_system\n" +
			sourceClaimableCandidateFromWhereSQL + "\n" +
			"    AND " + sourceClaimablePayloadSourceExpr + " = 'unknown'"
		distinctScopes = `distinct_work_scopes AS MATERIALIZED (
  SELECT scope_id,
         generation_id,
         BOOL_OR(payload_source_system = $4) AS has_explicit_source
  FROM candidate_work
  GROUP BY scope_id, generation_id
)`
		scopeJoin = `  JOIN candidate_scopes AS scope
    ON scope.scope_id = ws.scope_id
   AND (ws.has_explicit_source OR COALESCE(NULLIF(BTRIM(scope.source_system), ''), 'unknown') = $4)`
		selectHead = "SELECT\n"
		tail = "WHERE " + sourceClaimableProjectedSourceExpr + " = $4\n"
	} else {
		candidateWork = sourceClaimableCandidateColumnsSQL + "\n" +
			"         NULLIF(BTRIM(work.payload->>'source_system'), '') AS payload_source_system\n" +
			sourceClaimableCandidateFromWhereSQL + "\n" +
			"    AND " + sourceClaimablePayloadSourceExpr + " >= ''"
		distinctScopes = `distinct_work_scopes AS MATERIALIZED (
  SELECT DISTINCT scope_id, generation_id
  FROM candidate_work
)`
		scopeJoin = `  JOIN candidate_scopes AS scope
    ON scope.scope_id = ws.scope_id`
		selectHead = sourceClaimableProjectedSelectHead + "\n"
		tail = boundedSourceSignalGroupTail + "\n"
	}
	return "\nWITH candidate_work AS MATERIALIZED (\n" +
		candidateWork + "\n),\n" +
		distinctScopes + ",\n" +
		sourceClaimableCandidateScopesCTE + ",\n" +
		"active_work_scopes AS MATERIALIZED (\n" +
		"  SELECT ws.scope_id,\n" +
		"         ws.generation_id,\n" +
		"         scope.source_system\n" +
		"  FROM distinct_work_scopes AS ws\n" +
		scopeJoin + "\n" +
		sourceClaimableActiveScopesBodySQL + "\n),\n" +
		// claimableReadySQL enumerates gated domains from
		// reducer_claim_readiness_domains, the same list the claim gate
		// composes (#12918, #12919); the per-keyspace requirements list is
		// not needed here.
		reducerClaimReadinessCTEs() + "\n" +
		selectHead +
		sourceClaimableAggregateColumnsSQL + "\n" +
		sourceClaimableFromSQL +
		tail
}

// unpreparedSignalArgs prefixes a signal query's arguments with
// pgx.QueryExecModeExec (#11187 R4-3). pgx's default mode caches prepared
// statements, and under plan_cache_mode=auto a generic plan made while
// reducer_waiting_items is analyzed empty keeps its sequential scan of the wait
// table after the table fills, until a statistics update forces a re-plan:
// measured on the 10x seed, the bounded probe went from about 95 ms to 160 ms at
// 1,000 wait rows and 3.9 s at 50,000, the grouped query from about 300 ms to
// 19 s. Planning each run costs 1-2 ms. pgx consumes the mode before binding,
// so the placeholders stay $1... Precedent: internal/query entity search page.
func unpreparedSignalArgs(args ...any) []any {
	return append([]any{pgx.QueryExecModeExec}, args...)
}

// sourceClaimableSignalForSource reads one source's claimable reducer
// signal through the bounded probe, reusing a cached observation younger
// than the configured TTL. A zero TTL reads every time, which is what
// the proofs use for determinism.
