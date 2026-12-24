// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// registerNativeSingles mounts the singleton AllScopes mutation routes:
// the suppression upsert, the sign-in-policy PATCH, the retirement trigger,
// and the terminal-failure acknowledgement. The blocks moved here verbatim
// from routes to hold the 500-line file cap; behavior is identical and every
// route registers ahead of the /api/ fallback (dispatch.go) with its
// trailing-slash twin. Under P8, requireAuthGate rejects unresolved or
// missing credentials locally with 401, and unconfigured lanes fail closed
// locally with 503 backend_unavailable (details.reason=unconfigured) and
// zero outbound core HTTP relay.
func (s *Server) registerNativeSingles(mux *http.ServeMux) {
	// Native-dispatch suppression upsert: explicit per-family route with
	// the AllScopes authorizer, registered ahead of the /api/ fallback. The
	// terminal is the L-SUPPRESS flag switch
	// (api/supplychain_suppression_compute.go): OFF fails closed locally
	// with 503 backend_unavailable (details.reason=unconfigured); ON hands
	// ONLY this route and its trailing-slash twin to the suppression-only
	// writer library mux — no other registration resolves to that mux (guard
	// test in api/supplychain_suppression_compute_test.go).
	mux.Handle(suppressionRoute, s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.serveSupplyChainSuppressionLocal))))
	// Keep both spellings on the native route so the family is never split
	// across dispatch paths.
	mux.Handle(suppressionRoute+"/", s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.serveSupplyChainSuppressionLocal))))
	// Native dispatch, SignInPolicyMutations (W7 writers): the admin
	// sign-in policy PATCH registers behind signInPolicyWriterGate
	// (requireAuthGate, which resolves configured credentials locally and
	// rejects unresolved/missing credentials locally with 401); when the
	// local compute lane is unconfigured it fails closed locally with 503
	// backend_unavailable (details.reason=unconfigured) and zero outbound
	// core HTTP relay. The trailing slash stays on the native route for the
	// same never-split reason. The auth-G6 seam (api/auth_g6_seam.go)
	// returns the gated chain unchanged while the PATCH is outside the G6
	// sets.
	gated := s.instrumented(viaNative, s.authG6Seam(signInPolicyRoute, s.signInPolicyWriterGate(http.HandlerFunc(s.signInPolicyWriteThrough))))
	mux.Handle(signInPolicyRoute, gated)
	mux.Handle(signInPolicyRoute+"/", gated)
	// Native dispatch, AdminRetirement: the operator retirement trigger
	// registers explicitly with the AllScopes authorizer, ahead of the /api/
	// fallback. The trailing slash stays on the native route for the same
	// never-split reason; unconfigured lanes fail closed locally with 503
	// backend_unavailable (zero outbound core HTTP relay).
	mux.Handle(retirementRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(retirementRoute, s.retirementWriteThrough))))
	mux.Handle(retirementRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(retirementRoute, s.retirementWriteThrough))))
	// Native dispatch, AdminTerminalFailure: the operator collector-failure
	// acknowledgement POST registers explicitly with the AllScopes
	// authorizer, ahead of the /api/ fallback. The trailing slash stays on
	// the native route for the same never-split reason; unconfigured lanes
	// fail closed locally with 503 backend_unavailable (zero outbound core
	// HTTP relay).
	mux.Handle(terminalFailureRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(terminalFailureRoute, s.terminalFailureWriteThrough))))
	mux.Handle(terminalFailureRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(terminalFailureRoute, s.terminalFailureWriteThrough))))
	// Native dispatch, AdminScopeRetirement: the scope-retirements POST
	// and its status GET register together on the one
	// AdminMutationScopeRetirements lane (the pinned mount registers the
	// pair together; the GET is never split onto a reader pool). The
	// trailing slashes stay on the native routes for the same
	// never-split reason; unconfigured lanes fail closed locally with
	// 503 backend_unavailable (zero outbound core HTTP relay).
	mux.Handle(scopeRetirementRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(scopeRetirementRoute, s.scopeRetirementWriteThrough))))
	mux.Handle(scopeRetirementRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(scopeRetirementRoute, s.scopeRetirementWriteThrough))))
	mux.Handle(scopeRetirementStatusRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminalForOp(AdminMutationScopeRetirements, s.scopeRetirementWriteThrough))))
	mux.Handle(scopeRetirementStatusRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminalForOp(AdminMutationScopeRetirements, s.scopeRetirementWriteThrough))))
	// Native dispatch, AdminNVDBaselineTripClose: the operator close
	// route for an open NVD baseline trip latch registers explicitly
	// with the AllScopes authorizer, ahead of the /api/ fallback,
	// behind the AdminMutationNVDBaselineTripClose lane. The trailing
	// slash stays on the native route for the same never-split reason;
	// unconfigured lanes fail closed locally with 503
	// backend_unavailable (zero outbound core HTTP relay).
	mux.Handle(nvdBaselineTripCloseRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(nvdBaselineTripCloseRoute, s.nvdBaselineTripCloseWriteThrough))))
	mux.Handle(nvdBaselineTripCloseRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(nvdBaselineTripCloseRoute, s.nvdBaselineTripCloseWriteThrough))))
}
