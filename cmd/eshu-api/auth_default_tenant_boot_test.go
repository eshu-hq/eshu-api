// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// defaultTenantBootStore records the tenant the providers lane gates
// and lists, so the boot test can prove ESHU_DEFAULT_TENANT_ID reaches
// the lane.
type defaultTenantBootStore struct {
	mu          sync.Mutex
	listTenants []string
	gateTenants []string
}

func (s *defaultTenantBootStore) ListLoginProviders(_ context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listTenants = append(s.listTenants, tenantID)
	return []coreserve.AuthProviderItem{}, nil
}

func (s *defaultTenantBootStore) GetSignInPolicy(_ context.Context, tenantID string) (coreserve.SignInPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gateTenants = append(s.gateTenants, tenantID)
	return coreserve.SignInPolicy{}, nil
}

// TestAuthComputeBootWiresDefaultTenant pins the boot read of
// ESHU_DEFAULT_TENANT_ID: with the compute flag on, an empty-tenant
// providers GET gates and lists the configured default (trimmed), the
// tenant core's own providers handler would list for the same
// environment.
func TestAuthComputeBootWiresDefaultTenant(t *testing.T) {
	srv, _, _, err := g2Apply(t, map[string]string{
		api.AuthComputeEnvVar:       "true",
		api.AuthDefaultTenantEnvVar: " acme ",
	}, nil)
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	store := &defaultTenantBootStore{}
	srv.WithAuthProviderStore(store)
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("providers status = %d %q, want 200", rec.Code, rec.Body.String())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if want := []string{"acme"}; !slices.Equal(store.listTenants, want) || !slices.Equal(store.gateTenants, want) {
		t.Fatalf("list tenants = %v, gate tenants = %v, want both %v", store.listTenants, store.gateTenants, want)
	}
}
