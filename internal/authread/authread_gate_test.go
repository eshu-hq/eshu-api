// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestStore_RequireSSOTrueAndFalse pins the per-tenant SSO gate
// read: the canned require_sso flag comes back verbatim.
func TestStore_RequireSSOTrueAndFalse(t *testing.T) {
	t.Parallel()

	for _, want := range []bool{true, false} {
		// ssoMode rows need one ids entry to yield the single
		// policy row; the (id, kind) pair itself is unread.
		pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: want}}
		got, err := NewStoreFromPool(pool).requireSSOViaPolicy(context.Background(), "tenant_a")
		if err != nil {
			t.Fatalf("GetSignInPolicy = %v, want no error", err)
		}
		if got != want {
			t.Fatalf("GetSignInPolicy = %v, want %v", got, want)
		}
		if pool.args[0] != "tenant_a" {
			t.Fatalf("gate bind arg = %v, want the tenant only", pool.args)
		}
	}
}

// TestStore_RequireSSONoRowDefaultsFalse pins the no-row case: a
// tenant with no sign-in-policy row reads as require_sso=false,
// matching the core defaultSignInPolicy (RequireSSO=false) — the
// gate stays open, it never errors on a missing row.
func TestStore_RequireSSONoRowDefaultsFalse(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ssoMode: true}}
	got, err := NewStoreFromPool(pool).requireSSOViaPolicy(context.Background(), "tenant_new")
	if err != nil {
		t.Fatalf("GetSignInPolicy on no row = %v, want no error", err)
	}
	if got {
		t.Fatal("GetSignInPolicy on no row = true, want false (core default)")
	}
}

// TestStore_RequireSSOQueryShapePinsGuardrails pins the gate SQL:
// one SELECT-only read of the core require_sso column from the
// core identity_sign_in_policies table, scoped to one tenant —
// mirroring the core selectSignInPolicyQuery projection
// (identity_sign_in_policy_sql.go: SELECT require_sso ... FROM
// identity_sign_in_policies WHERE tenant_id = $1).
func TestStore_RequireSSOQueryShapePinsGuardrails(t *testing.T) {
	t.Parallel()

	for _, clause := range []string{
		"SELECT require_sso",
		"FROM identity_sign_in_policies",
		"tenant_id = $1",
	} {
		if !strings.Contains(requireSSOQuery, clause) {
			t.Fatalf("gate SQL missing %q:\n%s", clause, requireSSOQuery)
		}
	}
	if got := strings.Count(requireSSOQuery, "$"); got != 1 {
		t.Fatalf("gate SQL has %d bind markers, want exactly 1 (tenant only)", got)
	}
	if strings.Contains(strings.ToUpper(requireSSOQuery), "INSERT") ||
		strings.Contains(strings.ToUpper(requireSSOQuery), "UPDATE") ||
		strings.Contains(strings.ToUpper(requireSSOQuery), "DELETE") ||
		strings.Contains(strings.ToUpper(requireSSOQuery), "FOR UPDATE") {
		t.Fatalf("gate SQL is not SELECT-only:\n%s", requireSSOQuery)
	}
}

// TestStore_RequireSSOEmptyTenantFailsClosed pins that an empty
// tenant never reaches the pool: the call fails before any query.
func TestStore_RequireSSOEmptyTenantFailsClosed(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ssoMode: true}}
	if _, err := NewStoreFromPool(pool).requireSSOViaPolicy(context.Background(), "  "); err == nil {
		t.Fatal("GetSignInPolicy with blank tenant = nil, want a usage error")
	}
	if pool.query != "" {
		t.Fatalf("pool queried %q on blank tenant, want zero contact", pool.query)
	}
}

// TestStore_RequireSSONilPoolFailsClosed pins the unconfigured
// gate: a Store with no pool answers an error, never a nil
// dereference.
func TestStore_RequireSSONilPoolFailsClosed(t *testing.T) {
	t.Parallel()

	var store *Store
	if _, err := store.requireSSOViaPolicy(context.Background(), "tenant_a"); err == nil {
		t.Fatal("nil Store GetSignInPolicy = nil, want the not-configured error")
	}
	if _, err := NewStoreFromPool(nil).requireSSOViaPolicy(context.Background(), "tenant_a"); err == nil {
		t.Fatal("nil-pool Store GetSignInPolicy = nil, want the not-configured error")
	}
}

// TestStore_RequireSSOQueryErrorFailsClosed pins that a pool failure
// surfaces as an error: the consumer maps it to the local 503
// (fail-closed, explicitly stricter than the core fail-open
// default).
func TestStore_RequireSSOQueryErrorFailsClosed(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{err: errors.New("pool: connection refused")}
	if _, err := NewStoreFromPool(pool).requireSSOViaPolicy(context.Background(), "tenant_a"); err == nil {
		t.Fatal("GetSignInPolicy on pool failure = nil, want an error")
	}
}

// TestStore_RequireSSOScanErrorFailsClosed pins that a mid-scan
// failure surfaces as an error, never as a partial open — both the
// Scan leg and the terminal rows.Err leg.
func TestStore_RequireSSOScanErrorFailsClosed(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, scanErr: errors.New("fake scan boom")}}
	if _, err := NewStoreFromPool(pool).requireSSOViaPolicy(context.Background(), "tenant_a"); err == nil {
		t.Fatal("GetSignInPolicy on scan failure = nil, want an error")
	}
	rowsFail := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: true, rowsErr: errors.New("fake rows boom")}}
	if _, err := NewStoreFromPool(rowsFail).requireSSOViaPolicy(context.Background(), "tenant_a"); err == nil {
		t.Fatal("GetSignInPolicy on rows error = nil, want an error")
	}
}

// requireSSOViaPolicy reads the tenant policy through the production
// GetSignInPolicy port and returns its RequireSSO bit, so the gate
// cases above drive the exact method the providers lane consults.
func (s *Store) requireSSOViaPolicy(ctx context.Context, tenantID string) (bool, error) {
	policy, err := s.GetSignInPolicy(ctx, tenantID)
	return policy.RequireSSO, err
}

// TestStore_GetSignInPolicyErrorIsNotAPolicy pins the fail-closed
// contract the providers lane relies on: a read error returns the
// zero policy with the error, never a silent default.
func TestStore_GetSignInPolicyErrorIsNotAPolicy(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{err: errors.New("pool: connection refused")}
	policy, err := NewStoreFromPool(pool).GetSignInPolicy(context.Background(), "tenant_a")
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("GetSignInPolicy on pool failure = (%+v, %v), want the wrapped pool error", policy, err)
	}
}
