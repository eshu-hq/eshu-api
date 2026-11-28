// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// registerAdminLanes registers the promoted admin native-termination
// lane anchors on mux. Each lane owns its own anchor and its own
// termination file; this method only fixes their registration order.
// It is a pure move out of Server.routes (api/router.go) and is called
// from the same position: after the LeafB wave loop and ahead of the
// D3 wave loop, so the anchors stay ahead of the D3 loops and the
// registration order and mux patterns are unchanged. New promoted
// admin lanes register here, not in router.go.
func (s *Server) registerAdminLanes(mux *http.ServeMux) {
	// Native termination, AdminTuningReport (satellite
	// eshu-hq/eshu-api#171): own anchor ahead of the D3 loops.
	s.registerAdminTuningReport(mux)
	// Native termination, AdminWorkItemsQuery (satellite
	// eshu-hq/eshu-api#335): own anchor ahead of the D3 loops.
	s.registerAdminWorkItemsQuery(mux)
	// Native termination, AdminDeadLettersQuery (satellite
	// eshu-hq/eshu-api#324): own anchor ahead of the D3 loops.
	s.registerAdminDeadLettersQuery(mux)
	// Native termination, AdminDecisionsQuery (satellite
	// eshu-hq/eshu-api#325): own anchor ahead of the D3 loops.
	s.registerAdminDecisionsQuery(mux)
	// Native termination, AdminInputInvalidFactsQuery (satellite
	// eshu-hq/eshu-api#326): own anchor ahead of the D3 loops.
	s.registerAdminInputInvalidFactsQuery(mux)
	// Native termination, AdminPoisonedLinksQuery (satellite
	// eshu-hq/eshu-api#319): own anchor ahead of the D3 loops.
	s.registerAdminPoisonedLinksQuery(mux)
	// Native termination, AdminReplayEventsQuery (satellite
	// eshu-hq/eshu-api#332): own anchor ahead of the D3 loops.
	s.registerAdminReplayEventsQuery(mux)
	// Native termination, AdminReindexProgress (satellite
	// eshu-hq/eshu-api#170): own anchor ahead of the D3 loops.
	s.registerAdminReindexProgress(mux)
}
