// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "context"

// Setup-state route types (Refs eshu-hq/eshu#9669, P8 zero-relay cleanup):
// GET /api/v0/auth/setup-state serves locally via the G1 auth compute lane
// (api/setupstate_compute.go).

type setupNeededPort interface {
	SetupNeeded(ctx context.Context) (bool, error)
}

type setupStateBody struct {
	NeedsSetup    bool   `json:"needs_setup"`
	BootstrapMode string `json:"bootstrap_mode"`
	ClaimMode     string `json:"claim_mode"`
}
