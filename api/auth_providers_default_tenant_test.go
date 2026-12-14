// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestProvidersCompute_DefaultTenantGated pins the fail-closed SSO
// gate on the empty-tenant leg: the library now lists the default
// tenant there, so a default tenant with require_sso=true must close
// to the permanent local 503 exactly like a named gated tenant, and
// never reach the library (whose nil policy would offer local login).
func TestProvidersCompute_DefaultTenantGated(t *testing.T) {
	t.Parallel()

	store := seededComputeStore(fixtureProviderItem)
	store.requireSSO = true
	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)
	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("gated default tenant status = %d, want the permanent local 503", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), `"local_login_offered":true`) {
		t.Fatalf("gated default tenant body offers local login: %q", recorder.Body.String())
	}
	assertBackendUnavailable(t, recorder)
	list, gate := store.Tenants()
	if len(list) != 0 || !slices.Equal(gate, []string{"default"}) {
		t.Fatalf("list tenants = %v, gate tenants = %v, want no list and the gate on [default]", list, gate)
	}
}

// TestProvidersCompute_DefaultTenantOverride pins the
// ESHU_DEFAULT_TENANT_ID parity leg: a configured default (trimmed)
// replaces "default" for both the gate and the library list on the
// empty-tenant leg, a blank one keeps "default", and an explicit
// tenant_id still wins over either.
func TestProvidersCompute_DefaultTenantOverride(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, configured, path, want string
	}{
		{"configured default", "  acme ", "/api/v0/auth/providers", "acme"},
		{"blank default", "   ", "/api/v0/auth/providers", "default"},
		{"blank tenant_id uses the default", "acme", "/api/v0/auth/providers?tenant_id=%20", "acme"},
		{"explicit tenant wins", "acme", "/api/v0/auth/providers?tenant_id=t1", "t1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seededComputeStore(fixtureProviderItem)
			srv := NewServer(skeletonTestKey)
			srv.WithAuthCompute(true).WithAuthProviderStore(store).WithAuthDefaultTenantID(tc.configured)
			recorder := httptest.NewRecorder()
			srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d %q, want 200", recorder.Code, recorder.Body.String())
			}
			list, gate := store.Tenants()
			if want := []string{tc.want}; !slices.Equal(list, want) || !slices.Equal(gate, want) {
				t.Fatalf("list tenants = %v, gate tenants = %v, want both %v", list, gate, want)
			}
		})
	}
}
