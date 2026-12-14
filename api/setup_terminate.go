// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
)

// Setup-state route (Refs eshu-hq/eshu#9669, P8 zero-relay cleanup):
// GET /api/v0/auth/setup-state serves locally via the wired G1 auth compute
// lane (api/setupstate_compute.go). When the local compute lane is OFF or
// unconfigured, serveSetupState fails closed locally with 503
// backend_unavailable (never relaying to any core origin).

type setupNeededPort interface {
	SetupNeeded(ctx context.Context) (bool, error)
}

type setupStateBody struct {
	NeedsSetup    bool   `json:"needs_setup"`
	BootstrapMode string `json:"bootstrap_mode"`
	ClaimMode     string `json:"claim_mode"`
}

func (s *Server) serveSetupState(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
