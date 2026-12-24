// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// GitHub-pair route paths (GET /api/v0/auth/github/login and
// GET /api/v0/auth/github/callback). Both routes serve locally through the
// wired G7 auth compute lane (api/auth_g7_seam.go).

const (
	githubLoginPath    = "/api/v0/auth/github/login"
	githubCallbackPath = "/api/v0/auth/github/callback"
)
