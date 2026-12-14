// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "strings"

// AuthDefaultTenantEnvVar names the tenant pre-auth provider discovery
// lists when a request names no tenant_id. Core reads the same variable
// for its providers handler and its OIDC and GitHub login services
// (internal/core/auth wiring.go, #12774); cmd/eshu-api reads it once at
// boot so the flag-ON providers lane lists, and gates, the same tenant
// core would.
const AuthDefaultTenantEnvVar = "ESHU_DEFAULT_TENANT_ID"

// authFallbackTenantID is the tenant used when AuthDefaultTenantEnvVar
// is blank: core's query.DefaultAuthTenantID, the tenant the first-admin
// bootstrap creates. coreserve does not export the constant, so the
// value is mirrored here and pinned by the default-tenant tests.
const authFallbackTenantID = "default"

// resolveAuthDefaultTenantID mirrors core query.ResolveDefaultTenantID:
// the trimmed configured value, or "default" when it is blank.
func resolveAuthDefaultTenantID(raw string) string {
	if tenant := strings.TrimSpace(raw); tenant != "" {
		return tenant
	}
	return authFallbackTenantID
}

// WithAuthDefaultTenantID sets the raw AuthDefaultTenantEnvVar value
// the flag-ON providers lane resolves an empty tenant_id against, and
// returns the server for chaining. Blank (the zero value) keeps
// "default".
func (s *Server) WithAuthDefaultTenantID(raw string) *Server {
	s.authDefaultTenantID = raw
	return s
}
