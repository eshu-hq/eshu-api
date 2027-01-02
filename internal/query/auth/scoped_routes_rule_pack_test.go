// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRulePackRouteCallerGrantPolicy(t *testing.T) {
	t.Parallel()

	listReq := httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs", nil)
	detailReq := httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs/ec2_uses_profile", nil)
	diffReq := httptest.NewRequest(http.MethodPost, "/api/v0/rule-packs/diff", nil)

	if !ScopedRouteNeedsNoCallerGrant(listReq) {
		t.Fatalf("GET /api/v0/rule-packs must be tenant-data-free (ScopedRouteNeedsNoCallerGrant=true)")
	}
	if ScopedRouteNeedsNoCallerGrant(detailReq) {
		t.Fatalf("GET /api/v0/rule-packs/{name} aggregates admission_decisions and must NOT bypass caller-grant policy")
	}
	if ScopedRouteNeedsNoCallerGrant(diffReq) {
		t.Fatalf("POST /api/v0/rule-packs/diff reads tenant facts and must NOT bypass caller-grant policy")
	}

	allScopeBearer := AuthContext{
		Mode:        AuthModeScoped,
		AllScopes:   true,
		TenantID:    "tenant-1",
		WorkspaceID: "ws-1",
	}
	failClosed := BrowserSessionRoutePolicy{}

	if reason := ScopedBearerRouteDenialReason(listReq, allScopeBearer, failClosed); reason != "" {
		t.Fatalf("list denial reason = %q, want admitted", reason)
	}
	if reason := ScopedBearerRouteDenialReason(detailReq, allScopeBearer, failClosed); reason != ScopedRouteAllScopeGrantRequiredReason {
		t.Fatalf("detail denial reason = %q, want %q", reason, ScopedRouteAllScopeGrantRequiredReason)
	}
	if reason := ScopedBearerRouteDenialReason(diffReq, allScopeBearer, failClosed); reason != ScopedRouteAllScopeGrantRequiredReason {
		t.Fatalf("diff denial reason = %q, want %q", reason, ScopedRouteAllScopeGrantRequiredReason)
	}

	restrictedBearer := AuthContext{
		Mode:            AuthModeScoped,
		AllowedScopeIDs: []string{"scope-a"},
	}
	for _, req := range []*http.Request{listReq, detailReq, diffReq} {
		if reason := ScopedBearerRouteDenialReason(req, restrictedBearer, failClosed); reason != "" {
			t.Fatalf("restricted bearer on %s %s denied: %q", req.Method, req.URL.Path, reason)
		}
	}
}
