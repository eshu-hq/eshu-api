// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
)

// TestAuthMiddlewareDenialsClassifyByMethod proves unauthenticated mutating
// requests are audited as api_mcp_authentication denials, not
// read_authorization, while reads keep read_authorization
// (eshu-hq/eshu#13594).
func TestAuthMiddlewareDenialsClassifyByMethod(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		method string
		want   governanceaudit.EventType
	}{
		{method: http.MethodGet, want: governanceaudit.EventTypeReadAuthorization},
		{method: http.MethodHead, want: governanceaudit.EventTypeReadAuthorization},
		{method: http.MethodPost, want: governanceaudit.EventTypeAPIMCPAuthentication},
		{method: http.MethodPut, want: governanceaudit.EventTypeAPIMCPAuthentication},
		{method: http.MethodPatch, want: governanceaudit.EventTypeAPIMCPAuthentication},
		{method: http.MethodDelete, want: governanceaudit.EventTypeAPIMCPAuthentication},
	} {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()

			audit := &fakeGovernanceAuditAppender{}
			handler := AuthMiddlewareWithGovernanceAudit("valid-secret-token", mockHandler(), audit)
			req := httptest.NewRequest(tc.method, "/api/v0/auth/admin/role-assignments", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
			}
			if len(audit.events) != 1 {
				t.Fatalf("audit events = %d, want 1", len(audit.events))
			}
			event := audit.events[0]
			if event.Type != tc.want {
				t.Fatalf("event.Type = %q, want %q", event.Type, tc.want)
			}
			if event.Decision != governanceaudit.DecisionDenied {
				t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionDenied)
			}
			if _, err := governanceaudit.NormalizeEvent(event); err != nil {
				t.Fatalf("audit event does not normalize: %v", err)
			}
		})
	}
}
