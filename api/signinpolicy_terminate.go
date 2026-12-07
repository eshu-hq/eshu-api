// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
)

// Sign-in policy and providers public routes (Refs eshu-hq/eshu#9669, P8
// zero-relay cleanup): GET /api/v0/auth/sign-in-policy and GET
// /api/v0/auth/providers serve locally via the wired G1 auth compute lane
// (api/signinpolicy_compute.go, api/auth_providers_compute.go). When the
// local compute lane is OFF or unconfigured, both fail closed locally with
// 503 backend_unavailable (never relaying to any core origin).

type signInPolicy struct {
	RequireSSO bool `json:"require_sso"`
}

type signInPolicyReadPort interface {
	GetSignInPolicy(ctx context.Context, tenantID string) (signInPolicy, error)
}

func (s *Server) servePublicSignInPolicy(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

func (s *Server) serveProviders(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
