// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// GitHub-pair routes (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#72, P8 zero-relay cleanup): GET /api/v0/auth/github/login
// and GET /api/v0/auth/github/callback serve locally via the wired G7 auth
// compute lane (api/auth_g7_seam.go). When the local compute lane is OFF or
// unconfigured, the terminal handlers below fail closed locally with 503
// backend_unavailable (never relaying to any core origin).

const (
	githubLoginPath    = "/api/v0/auth/github/login"
	githubCallbackPath = "/api/v0/auth/github/callback"
)

func (s *Server) githubTerminatedHandler(route string) func(http.ResponseWriter, *http.Request) {
	if route == d9GitHubLogin {
		return s.serveGitHubLoginTerminated
	}
	return s.serveGitHubCallbackTerminated
}

func (s *Server) serveGitHubLoginTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveGitHubTerminated(w, r)
}

func (s *Server) serveGitHubCallbackTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveGitHubTerminated(w, r)
}

// serveGitHubTerminated fails closed locally when the local auth compute lane
// is unconfigured or disabled; zero outbound core relay exists.
func (s *Server) serveGitHubTerminated(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
