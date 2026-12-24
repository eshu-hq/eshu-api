// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// scopeRetirementRoute and scopeRetirementStatusRoute are the
// native-dispatch routes of the scope-retirements lane
// (eshu-hq/eshu-api#878, core eshu#12770/#13057): the operator
// standalone collector scope retirement POST and its status GET. Both
// register explicitly inside RequireAuth, ahead of the generic /api/
// proxy, and share the one AdminMutationScopeRetirements lane behind
// the local admin mutation lane: the pinned
// coreserve MountAdminScopeRetirements registers the pair together on
// the lane mux (PG-only AdminMutationDeps, no graph handle), so the
// GET is never split onto a reader pool.
const (
	scopeRetirementRoute       = "POST /api/v0/admin/scope-retirements"
	scopeRetirementStatusRoute = "GET /api/v0/admin/scope-retirements/{id}"
)
