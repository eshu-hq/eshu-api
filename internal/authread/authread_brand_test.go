// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// pagedProviderStore is the method set the pinned coreserve
// AuthProviderListHandler probes for (core query.PagedAuthProviderStore,
// not re-exported by coreserve): a store that has it serves the SQL-paged
// lower-bound page shape core serves, one without it falls back to the
// exact in-memory page shape.
type pagedProviderStore interface {
	ListLoginProvidersPage(ctx context.Context, tenantID string, limit, offset int) ([]coreserve.AuthProviderItem, bool, error)
}

var _ pagedProviderStore = (*Store)(nil)

// TestStore_ProjectsOperatorBranding pins the core #12774 projection: a
// stored display_label and brand_preset that pass the authbrand rules
// reach the item, a stored value that fails them falls back to the
// generic protocol label and icon, and an unknown kind stays skipped.
func TestStore_ProjectsOperatorBranding(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{
		ids:     []string{"p-oidc", "p-saml", "p-gh", "p-weird"},
		kinds:   []string{"external_oidc", "external_saml", "external_github", "external_ldap"},
		labels:  []string{"  Acme SSO  ", "<b>Corp</b>", "", "Anything"},
		presets: []string{"OKTA", "github", "", "okta"},
	}}
	items, _, err := NewStoreFromPool(pool).ListLoginProvidersPage(context.Background(), "tenant_a", 10, 0)
	if err != nil {
		t.Fatalf("ListLoginProvidersPage error = %v", err)
	}
	want := []coreserve.AuthProviderItem{
		{ProviderConfigID: "p-oidc", DisplayLabel: "Acme SSO", ProviderKind: "oidc", IconHint: "okta"},
		{ProviderConfigID: "p-saml", DisplayLabel: "Single sign-on (SAML)", ProviderKind: "saml", IconHint: "saml"},
		{ProviderConfigID: "p-gh", DisplayLabel: "GitHub", ProviderKind: "github", IconHint: "github"},
	}
	if len(items) != len(want) {
		t.Fatalf("providers = %+v, want %+v", items, want)
	}
	for i := range want {
		if items[i] != want[i] {
			t.Fatalf("provider %d = %+v, want %+v", i, items[i], want[i])
		}
	}
	for _, column := range []string{"COALESCE(display_label, '')", "COALESCE(brand_preset, '')"} {
		if !strings.Contains(pool.query, column) {
			t.Fatalf("store SQL missing %q:\n%s", column, pool.query)
		}
	}
}

// TestStore_PageProbesLimitPlusOne pins the core LIMIT+1/OFFSET probe: the
// store binds limit+1 and the offset, returns at most limit items, and
// reports truncation exactly when the probe row came back.
func TestStore_PageProbesLimitPlusOne(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		rows          int
		wantItems     int
		wantTruncated bool
	}{
		{name: "probe row present", rows: 3, wantItems: 2, wantTruncated: true},
		{name: "exact fit", rows: 2, wantItems: 2, wantTruncated: false},
		{name: "short page", rows: 1, wantItems: 1, wantTruncated: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rows := &fakeAuthRows{}
			for i := range tc.rows {
				rows.ids = append(rows.ids, "p-"+string(rune('a'+i)))
				rows.kinds = append(rows.kinds, "external_oidc")
			}
			pool := &fakeAuthPool{rows: rows}
			items, truncated, err := NewStoreFromPool(pool).ListLoginProvidersPage(context.Background(), "tenant_a", 2, 5)
			if err != nil {
				t.Fatalf("ListLoginProvidersPage error = %v", err)
			}
			if len(items) != tc.wantItems || truncated != tc.wantTruncated {
				t.Fatalf("page = %d items truncated %v, want %d items truncated %v", len(items), truncated, tc.wantItems, tc.wantTruncated)
			}
			if len(pool.args) != 3 || pool.args[0] != "tenant_a" || pool.args[1] != 3 || pool.args[2] != 5 {
				t.Fatalf("query args = %v, want [tenant_a 3 5]", pool.args)
			}
		})
	}
}

// TestStore_PageClampsLikeCore pins the core clamps: limit <= 0 is 100,
// limit > 500 is 500, offset is held to [0, 10000]; the legacy unpaged
// ListLoginProviders reads the core 500-row page from offset 0.
func TestStore_PageClampsLikeCore(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		limit, offset         int
		wantLimit, wantOffset int
	}{
		{limit: 0, offset: -3, wantLimit: 101, wantOffset: 0},
		{limit: 900, offset: 20000, wantLimit: 501, wantOffset: 10000},
		{limit: 500, offset: 10000, wantLimit: 501, wantOffset: 10000},
	} {
		pool := &fakeAuthPool{rows: &fakeAuthRows{}}
		if _, _, err := NewStoreFromPool(pool).ListLoginProvidersPage(context.Background(), "t", tc.limit, tc.offset); err != nil {
			t.Fatalf("ListLoginProvidersPage(%d, %d) error = %v", tc.limit, tc.offset, err)
		}
		if pool.args[1] != tc.wantLimit || pool.args[2] != tc.wantOffset {
			t.Fatalf("ListLoginProvidersPage(%d, %d) bound %v, want limit %d offset %d", tc.limit, tc.offset, pool.args, tc.wantLimit, tc.wantOffset)
		}
	}
	pool := &fakeAuthPool{rows: &fakeAuthRows{}}
	if _, err := NewStoreFromPool(pool).ListLoginProviders(context.Background(), "t"); err != nil {
		t.Fatalf("ListLoginProviders error = %v", err)
	}
	if len(pool.args) != 3 || pool.args[1] != 501 || pool.args[2] != 0 {
		t.Fatalf("ListLoginProviders bound %v, want [t 501 0]", pool.args)
	}
}

// TestStore_PageBlankTenantFailsClosed pins that the paged read refuses a
// blank tenant before any query, like the unpaged read.
func TestStore_PageBlankTenantFailsClosed(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{}}
	if _, _, err := NewStoreFromPool(pool).ListLoginProvidersPage(context.Background(), " ", 10, 0); err == nil {
		t.Fatal("ListLoginProvidersPage with blank tenant = nil error, want a usage error")
	}
	if pool.query != "" {
		t.Fatalf("pool queried %q on blank tenant, want zero contact", pool.query)
	}
}
