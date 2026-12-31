# internal/pgstore/status

Read-only Postgres status, changed-, workflow/pacing telemetry, and snapshot-status readers.

Coordinator pending status queries (`work_item_status_counts`, `oldest_pending_age`, and `collector_backpressure`) exclude pending `workflow_work_items` owned by disabled, claims-disabled, or deactivated `collector_instances` rows, while retaining pending items on live enabled, claims-enabled instances at any age so genuine >7-day backlogs still trigger `stalled`. Pending rows with no matching `collector_instances` row stay visible for a 7-day startup grace window and are excluded once orphaned beyond 7 days.

Generation and active fact-work-item status queries (`generationCountsQuery` and `activeWorkSummaryQuery`) exclude superseded `failed` generations (where the scope has a newer `active_generation_id`) and abandoned never-activated `failed` generations older than 7 days on one-shot `vulnerability_intelligence` scopes or non-selected `repository` scopes with no live work in progress, while keeping recent (`<=7d`) failures, active selected repository failures at any age, and any failed generation with live work visible.
