// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// #857 providers-lane policy and default-tenant legs (core #12774
// parity at the coreserve v0.9.22 pin). The lane hands the library
// the tenant sign-in policy, so require_sso shapes the 200 body
// instead of closing the lane, while every policy failure still
// closes to the permanent local 503: the library fails OPEN on a
// policy read error and the satellite must not.

// serveProvidersOnce runs one GET through srv and returns the
// recorder.
func serveProvidersOnce(t *testing.T, srv *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

// TestProvidersCompute_DefaultTenantResolution pins the tenant the
// no-tenant request is scoped to: ESHU_DEFAULT_TENANT_ID trimmed,
// "default" when it is blank, and a present tenant_id (trimmed, as
// core's QueryParam trims) always wins over the default.
func TestProvidersCompute_DefaultTenantResolution(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		defaultTenant string
		target        string
		want          string
	}{
		{"unset default", "", "/api/v0/auth/providers", "default"},
		{"blank default", "   ", "/api/v0/auth/providers", "default"},
		{"custom default trimmed", " acme ", "/api/v0/auth/providers", "acme"},
		{"blank tenant_id uses default", "acme", "/api/v0/auth/providers?tenant_id=%20%20", "acme"},
		{"explicit tenant wins", "acme", "/api/v0/auth/providers?tenant_id=t1", "t1"},
		{"explicit tenant trimmed", "acme", "/api/v0/auth/providers?tenant_id=%20t1%20", "t1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seededComputeStore(parityProviderItem)
			srv := NewServer(skeletonTestKey)
			srv.WithAuthCompute(true).WithAuthProviderStore(store).WithAuthDefaultTenantID(tc.defaultTenant)

			rec := serveProvidersOnce(t, srv, tc.target)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d %q, want 200", rec.Code, rec.Body.String())
			}
			list, gate := store.Tenants()
			if len(list) != 1 || list[0] != tc.want || len(gate) != 1 || gate[0] != tc.want {
				t.Fatalf("reads list=%v policy=%v, want one each for %q", list, gate, tc.want)
			}
		})
	}
}

// TestProvidersCompute_RequireSSOListsProvidersNoLocalLogin pins the
// acceptance leg on the no-tenant path: a require_sso=true default
// tenant answers 200 with its providers and local_login_offered=false,
// with exactly one P-READ span (the list; the policy read is
// span-silent).
func TestProvidersCompute_RequireSSOListsProvidersNoLocalLogin(t *testing.T) {
	t.Parallel()

	store := seededComputeStore(parityProviderItem)
	store.requireSSO = true
	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	spans := &RecordingStoreSpans{}
	rec := httptest.NewRecorder()
	withStoreSpanRecorder(spans, srv.Handler(DefaultV0Sunset)).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %q, want 200", rec.Code, rec.Body.String())
	}
	body := decodeProvidersBody(t, rec.Body.Bytes())
	if body["local_login_offered"] != false {
		t.Fatalf("local_login_offered = %v, want false", body["local_login_offered"])
	}
	if providers, _ := body["providers"].([]any); len(providers) != 1 {
		t.Fatalf("providers = %v, want the one active provider", body["providers"])
	}
	AssertStoreSpans(t, spans, []StoreSpanExpectation{
		{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
	})
}

// TestProvidersCompute_PolicyFailureFailsClosed pins the fail-closed
// policy legs on both tenant paths: a policy read error and a store
// that cannot answer the policy both close to the permanent local
// 503 with no Retry-After and never a local_login_offered body.
func TestProvidersCompute_PolicyFailureFailsClosed(t *testing.T) {
	t.Parallel()

	for _, target := range []string{"/api/v0/auth/providers", "/api/v0/auth/providers?tenant_id=t1"} {
		errStore := seededComputeStore(parityProviderItem)
		errStore.gateErr = errors.New("pool: connection refused")
		errSrv := NewServer(skeletonTestKey)
		errSrv.WithAuthCompute(true).WithAuthProviderStore(errStore)

		listOnly := &listOnlyStore{items: []coreserve.AuthProviderItem{parityProviderItem}}
		missingSrv := NewServer(skeletonTestKey)
		missingSrv.WithAuthCompute(true).WithAuthProviderStore(listOnly)

		for name, srv := range map[string]*Server{"policy error": errSrv, "policy port missing": missingSrv} {
			rec := serveProvidersOnce(t, srv, target)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s status = %d, want the permanent local 503", name, target, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Fatalf("%s %s Retry-After = %q, want absent", name, target, got)
			}
			if strings.Contains(rec.Body.String(), "local_login_offered") {
				t.Fatalf("%s %s body leaks a posture: %q", name, target, rec.Body.String())
			}
			assertBackendUnavailable(t, rec)
		}
		if got := listOnly.calls; got != 0 {
			t.Fatalf("policy-port-missing %s list calls = %d, want 0 (refused before the library runs)", target, got)
		}
	}
}

// TestProvidersCompute_PageParamValidationRelays pins the library's
// pagination validation (coreserve v0.9.22): a bad limit or offset
// relays the library 400 with zero store and policy reads, while an
// in-range page answers 200.
func TestProvidersCompute_PageParamValidationRelays(t *testing.T) {
	t.Parallel()

	cases := []struct {
		query string
		want  int
	}{
		{"limit=0", http.StatusBadRequest},
		{"limit=501", http.StatusBadRequest},
		{"limit=abc", http.StatusBadRequest},
		{"offset=-1", http.StatusBadRequest},
		{"offset=10001", http.StatusBadRequest},
		{"limit=500&offset=10000", http.StatusOK},
	}
	for _, tc := range cases {
		store := seededComputeStore(parityProviderItem)
		tel := NewTelemetry(discardLogger())
		srv := NewServer(skeletonTestKey)
		srv.WithTelemetry(tel).WithAuthCompute(true).WithAuthProviderStore(store)

		rec := serveProvidersOnce(t, srv, "/api/v0/auth/providers?tenant_id=t1&"+tc.query)
		if rec.Code != tc.want {
			t.Fatalf("%s status = %d %q, want %d", tc.query, rec.Code, rec.Body.String(), tc.want)
		}
		snap := tel.snapshot()
		if got := snap.dispatches["auth_providers"]["native"][outcomeLocalOK]; got != 1 {
			t.Errorf("%s dispatches[auth_providers][native][local_ok] = %d, want 1", tc.query, got)
		}
		if got := snap.dispatches["auth_providers"]["native"][outcomeLocal503]; got != 0 {
			t.Errorf("%s dispatches[auth_providers][native][local_503] = %d, want 0", tc.query, got)
		}
		if tc.want != http.StatusBadRequest {
			continue
		}
		if !strings.Contains(rec.Body.String(), "must be an integer between") {
			t.Fatalf("%s body = %q, want the library validation message", tc.query, rec.Body.String())
		}
		if store.Calls() != 0 || store.GateCalls() != 0 {
			t.Fatalf("%s reads list=%d policy=%d, want 0 on a rejected page", tc.query, store.Calls(), store.GateCalls())
		}
	}
}

// pagedComputeStore adds the library's optional paged listing to
// computeFakeStore, so the lane is proven on the paged handler path
// the production authread store takes.
type pagedComputeStore struct {
	*computeFakeStore
	pageArgs [][2]int
}

func (p *pagedComputeStore) ListLoginProvidersPage(ctx context.Context, tenantID string, limit, offset int) ([]coreserve.AuthProviderItem, bool, error) {
	items, err := p.ListLoginProviders(ctx, tenantID)
	p.pageArgs = append(p.pageArgs, [2]int{limit, offset})
	if err != nil {
		return nil, false, err
	}
	if offset >= len(items) {
		return []coreserve.AuthProviderItem{}, false, nil
	}
	end := min(offset+limit, len(items))
	return items[offset:end], end < len(items), nil
}

// TestProvidersCompute_PagedStorePath pins the paged handler path:
// the lane forwards limit/offset to the store, keeps the policy
// fail-closed, and relays the truncation envelope.
func TestProvidersCompute_PagedStorePath(t *testing.T) {
	t.Parallel()

	second := parityProviderItem
	second.ProviderConfigID = "prov_2"
	store := &pagedComputeStore{computeFakeStore: seededComputeStore(parityProviderItem, second)}
	store.requireSSO = true
	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := serveProvidersOnce(t, srv, "/api/v0/auth/providers?limit=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("paged status = %d %q, want 200", rec.Code, rec.Body.String())
	}
	body := decodeProvidersBody(t, rec.Body.Bytes())
	if body["truncated"] != true || body["next_offset"] != float64(1) || body["local_login_offered"] != false {
		t.Fatalf("paged body = %v, want truncated, next_offset 1, no local login", body)
	}
	if len(store.pageArgs) != 1 || store.pageArgs[0] != [2]int{1, 0} {
		t.Fatalf("page args = %v, want [[1 0]]", store.pageArgs)
	}

	store.gateErr = errors.New("pool: connection refused")
	if rec := serveProvidersOnce(t, srv, "/api/v0/auth/providers?limit=1"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("paged policy-error status = %d, want the local 503", rec.Code)
	}
}
