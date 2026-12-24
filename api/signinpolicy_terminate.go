// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "context"

// Sign-in policy and providers public route types (Refs eshu-hq/eshu#9669,
// P8 zero-relay cleanup): GET /api/v0/auth/sign-in-policy and GET
// /api/v0/auth/providers serve locally via the G1 auth compute lane
// (api/signinpolicy_compute.go, api/auth_providers_compute.go).

type signInPolicy struct {
	RequireSSO bool `json:"require_sso"`
}

type signInPolicyReadPort interface {
	GetSignInPolicy(ctx context.Context, tenantID string) (signInPolicy, error)
}
