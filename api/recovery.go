// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Admin recovery mutation routes (replay, reopen, refinalize,
// recover-generations) served locally via adminMutationTerminal.
const (
	recoveryReplayRoute             = "POST /api/v0/admin/replay"
	recoveryReopenRoute             = "POST /api/v0/admin/reopen"
	recoveryRefinalizeRoute         = "POST /api/v0/admin/refinalize"
	recoveryRecoverGenerationsRoute = "POST /api/v0/admin/recover-generations"
)

// recoveryRoutes lists every route of the admin recovery mutation family
// in registration order.
var recoveryRoutes = []string{
	recoveryReplayRoute,
	recoveryReopenRoute,
	recoveryRefinalizeRoute,
	recoveryRecoverGenerationsRoute,
}
