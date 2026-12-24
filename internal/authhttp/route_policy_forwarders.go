// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"net/http"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

// BrowserSessionRoutePolicy is the auth-owned tenant-bound all-scopes route
// policy. Its zero value is fail-closed.
type BrowserSessionRoutePolicy = auth.BrowserSessionRoutePolicy

// IsSharedKeyOnlyRoute reports whether r targets a shared-key/all-scope-only
// route. Single home: auth.IsSharedKeyOnlyRoute.
func IsSharedKeyOnlyRoute(r *http.Request) bool {
	return auth.IsSharedKeyOnlyRoute(r)
}

// IsPendingRowFilteringRoute reports whether r targets a route tracked as a
// pending row-filtering gap. Single home: auth.IsPendingRowFilteringRoute.
func IsPendingRowFilteringRoute(r *http.Request) bool {
	return auth.IsPendingRowFilteringRoute(r)
}

// ScopedHTTPRouteSupportsTenantFilter reports whether r is on the
// scoped-token tenant-filter allowlist.
func ScopedHTTPRouteSupportsTenantFilter(r *http.Request) bool {
	return auth.ScopedHTTPRouteSupportsTenantFilter(r)
}

// SharedKeyOnlyRouteSurfaces lists the MCP-reachable shared-key-only surfaces.
func SharedKeyOnlyRouteSurfaces() []string {
	return auth.SharedKeyOnlyRouteSurfaces()
}

// PendingRowFilteringRouteSurfaces lists the pending row-filtering surfaces.
func PendingRowFilteringRouteSurfaces() []string {
	return auth.PendingRowFilteringRouteSurfaces()
}

func scopedHTTPRouteSupportsTenantFilter(r *http.Request) bool {
	return auth.ScopedHTTPRouteSupportsTenantFilter(r)
}

func browserSessionRouteDenialReason(r *http.Request, authCtx AuthContext, policy BrowserSessionRoutePolicy) string {
	return auth.BrowserSessionRouteDenialReason(r, authCtx, policy)
}

func scopedBearerRouteDenialReason(r *http.Request, authCtx AuthContext, policy BrowserSessionRoutePolicy) string {
	return auth.ScopedBearerRouteDenialReason(r, authCtx, policy)
}

func scopedAuthProfileReadRoute(r *http.Request) bool {
	return auth.ScopedAuthProfileReadRoute(r)
}
