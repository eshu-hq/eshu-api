// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

const activeFactWorkItemsScopeJoinWhere = `
  JOIN active_fact_work_items_scope_state AS scope_state
    ON scope_state.scope_id = work.scope_id
  JOIN scope_generations AS stale_generation
    ON stale_generation.scope_id = work.scope_id
   AND stale_generation.generation_id = work.generation_id
  WHERE NOT (
    work.stage IN ('reducer', 'projector')
    AND work.status IN ('pending', 'retrying', 'failed', 'dead_letter')
    AND (
      (
        scope_state.present_active_generation_id IS NOT NULL
        AND work.generation_id <> scope_state.active_generation_id
        AND (
          stale_generation.ingested_at < scope_state.active_ingested_at
          OR (
            stale_generation.ingested_at = scope_state.active_ingested_at
            AND stale_generation.generation_id < scope_state.present_active_generation_id
          )
        )
      )
      OR (
        scope_state.active_generation_id IS NULL
        AND stale_generation.status = 'superseded'
      )
    )
  )`

// abandonedHistoricalFailedWorkItemsPredicateSQL identifies unleased terminal
// failed/dead-letter reducer or projector rows on never-activated failed
// generations older than the 7-day failed-generation retention window whose
// owning scope has no active generation, has no live work in progress, and is
// either a one-shot vulnerability_intelligence scope or a repository scope no
// longer selected upstream (#13681). Kept byte-identical to core eshu's
// pgshared.AbandonedHistoricalFailedWorkItemsPredicateSQL so
// ActiveWorkSummarySourceSHA256 matches across both repos.
const abandonedHistoricalFailedWorkItemsPredicateSQL = `work.stage IN ('reducer', 'projector')
    AND work.status IN ('failed', 'dead_letter')
    AND scope_state.active_generation_id IS NULL
    AND stale_generation.status = 'failed'
    AND stale_generation.activated_at IS NULL
    AND stale_generation.ingested_at < $1::timestamptz - INTERVAL '7 days'
    AND (
      scope_state.scope_kind = 'vulnerability_intelligence'
      OR (
        scope_state.scope_kind = 'repository'
        AND EXISTS (
          SELECT 1
          FROM repository_selection_observations AS sel
          WHERE sel.scope_id = work.scope_id
            AND sel.state <> 'selected'
        )
        AND NOT EXISTS (
          SELECT 1
          FROM repository_selection_observations AS sel
          WHERE sel.scope_id = work.scope_id
            AND sel.state = 'selected'
        )
      )
    )
    AND NOT EXISTS (
      SELECT 1
      FROM fact_work_items AS live
      WHERE live.generation_id = work.generation_id
        AND live.status IN ('pending', 'claimed', 'running', 'retrying')
    )`
