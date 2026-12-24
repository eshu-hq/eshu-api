// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Admin-four operator mutation routes (backfill, dead-letter, reindex,
// skip) served locally via adminMutationTerminal.
const (
	d7BackfillRoute   = "POST /api/v0/admin/backfill"
	d7DeadLetterRoute = "POST /api/v0/admin/dead-letter"
	d7ReindexRoute    = "POST /api/v0/admin/reindex"
	d7SkipRoute       = "POST /api/v0/admin/skip"
)

// d7Routes lists every route of the admin-four family in registration order.
var d7Routes = []string{
	d7BackfillRoute,
	d7DeadLetterRoute,
	d7ReindexRoute,
	d7SkipRoute,
}
