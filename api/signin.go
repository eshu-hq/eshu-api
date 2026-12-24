// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// signInPolicyRoute is the admin sign-in policy partial update route
// served locally through the G6a auth lane.
const signInPolicyRoute = "PATCH /api/v0/auth/admin/sign-in-policy"

// authorizeSignInPolicyAdmin reports whether an identity carrying
// allScopes may call the admin sign-in policy family legs.
func authorizeSignInPolicyAdmin(allScopes bool) bool {
	return allScopes
}

// signInPolicyWriterGate fronts the admin sign-in-policy PATCH.
func (s *Server) signInPolicyWriterGate(next http.Handler) http.Handler {
	return s.requireAuthGate(next)
}
