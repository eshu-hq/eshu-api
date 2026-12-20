// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// scopeRetirementRoute and scopeRetirementStatusRoute are the
// native-dispatch routes of the scope-retirements lane
// (eshu-hq/eshu-api#878, core eshu#12770/#13057): the operator
// standalone collector scope retirement POST and its status GET. Both
// register explicitly inside RequireAuth, ahead of the generic /api/
// proxy, and share the one AdminMutationScopeRetirements lane behind
// ESHU_API_ADMIN_MUTATION_SCOPE_RETIREMENTS_COMPUTE: the pinned
// coreserve MountAdminScopeRetirements registers the pair together on
// the lane mux (PG-only AdminMutationDeps, no graph handle), so the
// GET is never split onto a reader pool.
const (
	scopeRetirementRoute       = "POST /api/v0/admin/scope-retirements"
	scopeRetirementStatusRoute = "GET /api/v0/admin/scope-retirements/{id}"
)

// scopeRetirementWriteThrough is the legacy terminal for both scope
// retirement routes while the lane flag is off: like every P8 native
// single, it fails closed locally with the permanent 503 and zero
// outbound core contact, so the pair can never split across dispatch
// paths. Dest adds no handler validation: request and response
// semantics stay core-owned behind the lane.
func (s *Server) scopeRetirementWriteThrough(w http.ResponseWriter, r *http.Request) {
	if !authorizeRetirementAdmin(true) {
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			"all-scopes operator authorization is required")
		return
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
