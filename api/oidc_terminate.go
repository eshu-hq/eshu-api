// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// OIDC-pair route paths (GET /api/v0/auth/oidc/login and
// GET /api/v0/auth/oidc/callback). Both routes serve locally through the
// wired G7 auth compute lane (api/auth_g7_seam.go).

const (
	oidcLoginPath    = "/api/v0/auth/oidc/login"
	oidcCallbackPath = "/api/v0/auth/oidc/callback"
)
