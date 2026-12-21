// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// nvdBaselineTripCloseRoute is the native-dispatch route of the
// nvd-baseline-trip-close lane (core eshu#11135/#13131, coreserve
// v0.9.26): the operator close for an open durable NVD baseline trip
// latch. It registers explicitly inside RequireAuth, ahead of the
// generic /api/ proxy, behind AdminMutationNVDBaselineTripClose and
// ESHU_API_ADMIN_MUTATION_NVD_BASELINE_TRIP_CLOSE_COMPUTE, mounted via
// coreserve.MountAdminNVDBaselineTripClose over PG-only
// AdminMutationDeps.
const nvdBaselineTripCloseRoute = "POST /api/v0/admin/nvd-baseline-trip/close"

// nvdBaselineTripCloseWriteThrough is the legacy terminal for the NVD
// baseline trip close route while the lane flag is off: like every P8
// native single, it fails closed locally with the permanent 503 and
// zero outbound core contact. Dest adds no handler validation: request
// and response semantics stay core-owned behind the lane.
func (s *Server) nvdBaselineTripCloseWriteThrough(w http.ResponseWriter, r *http.Request) {
	if !authorizeRetirementAdmin(true) {
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			"all-scopes operator authorization is required")
		return
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
