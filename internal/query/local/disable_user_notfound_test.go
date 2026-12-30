// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package local

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
)

// TestDisableUserNotFoundReturns404WithoutAllowedAudit proves disabling a
// nonexistent user answers 404 and never writes a false allowed
// local_identity_disabled audit event (eshu-hq/eshu#13594).
func TestDisableUserNotFoundReturns404WithoutAllowedAudit(t *testing.T) {
	t.Parallel()

	store := &fakeStore{disableError: ErrIdentityUserNotFound}
	audit := &testutil.FakeGovernanceAuditAppender{}
	handler := &IdentityHandler{Store: store, Audit: audit}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/users/nonexistent-probe-000/disable", nil)
	req = allScopeContext(req)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	for _, event := range audit.Events {
		if event.Decision == governanceaudit.DecisionAllowed && event.ReasonCode == "local_identity_disabled" {
			t.Fatalf("allowed local_identity_disabled audit emitted for a nonexistent user: %#v", event)
		}
	}
}
