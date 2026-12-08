// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// W3 IaC-6 native routes (Refs eshu-hq/eshu-api#102, part of
// eshu-hq/eshu#9669): the four POST legs cleared on IaCReadAdmission v0
// (eshu-hq/eshu#10455, recorded in contracts/iac-read-admission.md),
// the resources candidate page cleared on
// IaCInventorySearchAdmission v0 (eshu-hq/eshu#10578, recorded beside
// it), and POST /api/v0/iac/dead cleared on the supplemental
// IaCDeadContentAdmission v0 dual pin (eshu-hq/eshu#10642, recorded
// beside them). Each route is registered explicitly inside RequireAuth,
// ahead of the generic /api/ proxy, and terminates locally: flipped
// patterns hand to their routed terminal (local library ON, iacForward
// local 503 OFF) and every unflipped pattern terminates at iacForward
// below (the local 503), so no IaC read leaves dest. The remaining
// IaC 5 ride W8a on the same pin.
const (
	iacUnmanagedResourcesRoute            = "POST /api/v0/iac/unmanaged-resources"
	iacManagementStatusRoute              = "POST /api/v0/iac/management-status"
	iacManagementStatusExplainRoute       = "POST /api/v0/iac/management-status/explain"
	iacTerraformImportPlanCandidatesRoute = "POST /api/v0/iac/terraform-import-plan/candidates"
	iacDeadRoute                          = "POST /api/v0/iac/dead"
	iacResourcesRoute                     = "GET /api/v0/iac/resources"
)

// iacNativeRoutes is the W3 IaC-6 termination slice: the four POST legs
// cleared on IaCReadAdmission v0 plus the dead POST leg cleared on
// the supplemental IaCDeadContentAdmission v0 dual pin. The router
// registers each with its trailing-slash twin; the resources leg rides
// iacResourcesRoutes below on its own supplemental pin.
var iacNativeRoutes = []string{
	iacUnmanagedResourcesRoute,
	iacManagementStatusRoute,
	iacManagementStatusExplainRoute,
	iacTerraformImportPlanCandidatesRoute,
	iacDeadRoute,
}

// iacResourcesRoutes is the W3 IaC-6 resources termination slice: the
// single candidate-page GET cleared on IaCInventorySearchAdmission v0.
// Kept separate from iacNativeRoutes so the four POST legs keep their
// pin-uniform dispatch-test table and the supplemental pin stays
// visibly its own coverage. The router registers it with its
// trailing-slash twin on the same write-through handler.
var iacResourcesRoutes = []string{
	iacResourcesRoute,
}

// iacWriteThrough is the W3 IaC-6 native dispatch for the six cleared
// read legs (the four IaCReadAdmission v0 POSTs, the dead POST on the
// supplemental IaCDeadContentAdmission v0 dual pin, plus the resources
// candidate-page GET on the supplemental IaCInventorySearchAdmission
// v0 pin): each leg answers from its routed terminal (the flag-ON
// local lane, else the terminated local 503) — post-P8 no request
// crosses to a core route and no core bytes come back.
//
// Trust model, binding (post-P8): dest's only credential is the shared
// key; foreign credential classes fail closed locally at RequireAuth
// with zero core contact, so dest carries no family authorizer on
// these read legs and adds no handler validation. Dest never parses
// credential bodies and injects no Authorization of its own. No audit
// fires on these legs — neither handler emits any — so there is no
// audit gap on these routes.
//
// The findings IaC lane (ESHU_API_IAC_COMPUTE and
// ESHU_API_IAC_DEAD_COMPUTE, api/findings_iac.go) hooks in here, on the
// pattern the router matched: a flipped route's pattern (or its slash
// twin) hands the request to that route's routed terminal, whose OFF
// branch is iacForward below. Every unflipped pattern terminates at
// iacForward below (the local 503). The router and RequireAuth are
// unchanged.
func (s *Server) iacWriteThrough(w http.ResponseWriter, r *http.Request) {
	if h := s.iacPatternTerminal(r.Pattern); h != nil {
		h(w, r)
		return
	}
	s.iacForward(w, r)
}

// iacForward is the terminated reader: it fails closed locally with
// 503 backend_unavailable. No request crosses anywhere; the caller
// bytes stay dest-side.
func (s *Server) iacForward(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
