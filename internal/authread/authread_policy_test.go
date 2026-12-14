// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestStore_GetPublicRequireSSOTrueAndFalse pins the consumer-port
// read for the flag-ON sign-in-policy lane: the canned require_sso
// flag comes back verbatim over the same requireSSOQuery the gate
// uses, with the tenant as the only bind arg.
func TestStore_GetPublicRequireSSOTrueAndFalse(t *testing.T) {
	t.Parallel()

	for _, want := range []bool{true, false} {
		pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: want}}
		got, err := NewStoreFromPool(pool).GetPublicRequireSSO(context.Background(), "tenant_a")
		if err != nil {
			t.Fatalf("GetPublicRequireSSO = %v, want no error", err)
		}
		if got != want {
			t.Fatalf("GetPublicRequireSSO = %v, want %v", got, want)
		}
		if pool.args[0] != "tenant_a" {
			t.Fatalf("bind arg = %v, want the tenant only", pool.args)
		}
	}
}

// TestStore_GetPublicRequireSSONoRowDefaultsFalse pins the no-row
// case: a tenant with no sign-in-policy row reads as
// require_sso=false (the core default), never an error.
func TestStore_GetPublicRequireSSONoRowDefaultsFalse(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ssoMode: true}}
	got, err := NewStoreFromPool(pool).GetPublicRequireSSO(context.Background(), "tenant_new")
	if err != nil {
		t.Fatalf("GetPublicRequireSSO on no row = %v, want no error", err)
	}
	if got {
		t.Fatal("GetPublicRequireSSO on no row = true, want false (core default)")
	}
}

// TestStore_PublicRequireSSOSharesGateSQL pins the one-SQL-source
// contract: the public read issues exactly the gate query text —
// the single-column point lookup over requireSSOQuery — so the two
// readers can never drift to different projections.
func TestStore_PublicRequireSSOSharesGateSQL(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: true}}
	if _, err := NewStoreFromPool(pool).GetPublicRequireSSO(context.Background(), "tenant_a"); err != nil {
		t.Fatalf("GetPublicRequireSSO = %v, want no error", err)
	}
	if pool.query != requireSSOQuery {
		t.Fatalf("public read SQL differs from the gate SQL:\n got: %q\nwant: %q", pool.query, requireSSOQuery)
	}
}

// TestStore_GetPublicRequireSSOEmitsExactlyOneSpan pins the P-READ
// evidence: one finished postgresql/read span named
// "auth sign-in policy read" per successful public read.
func TestStore_GetPublicRequireSSOEmitsExactlyOneSpan(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: true}}
	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	if _, err := NewStoreFromPool(pool).GetPublicRequireSSO(ctx, "tenant_a"); err != nil {
		t.Fatalf("GetPublicRequireSSO = %v, want no error", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 {
		t.Fatalf("store spans = %v, want exactly one", spans)
	}
	if spans[0].System != storespans.StoreSystemPostgreSQL || spans[0].Operation != storespans.StoreOpRead {
		t.Fatalf("store span = %+v, want (postgresql, read)", spans[0])
	}
	if spans[0].Name != "auth sign-in policy read" {
		t.Fatalf("store span name = %q, want %q", spans[0].Name, "auth sign-in policy read")
	}
}

// TestStore_GetPublicRequireSSOErrorEmitsNoSpan pins that every
// failure path — pool failure, scan failure, terminal rows error,
// empty tenant, unconfigured store — surfaces an error with span
// silence: a failed read must never file success evidence.
func TestStore_GetPublicRequireSSOErrorEmitsNoSpan(t *testing.T) {
	t.Parallel()

	cases := map[string]*Store{
		"query": NewStoreFromPool(&fakeAuthPool{err: errors.New("pool: connection refused")}),
		"scan": NewStoreFromPool(&fakeAuthPool{rows: &fakeAuthRows{
			ids: []string{"t"}, ssoMode: true, scanErr: errors.New("fake scan boom"),
		}}),
		"rows": NewStoreFromPool(&fakeAuthPool{rows: &fakeAuthRows{
			ids: []string{"t"}, ssoMode: true, ssoVal: true, rowsErr: errors.New("fake rows boom"),
		}}),
		"nil-store": nil,
		"nil-pool":  NewStoreFromPool(nil),
	}
	for name, store := range cases {
		rec := &storespans.RecordingStoreSpans{}
		ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
		if _, err := store.GetPublicRequireSSO(ctx, "tenant_a"); err == nil {
			t.Errorf("%s: GetPublicRequireSSO = nil, want an error", name)
		}
		if spans := rec.Snapshot(); len(spans) != 0 {
			t.Errorf("%s: store spans = %v, want none on the error path", name, spans)
		}
	}

	// Empty tenant never reaches the pool: usage error, zero
	// contact, span silence.
	pool := &fakeAuthPool{rows: &fakeAuthRows{ssoMode: true}}
	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	if _, err := NewStoreFromPool(pool).GetPublicRequireSSO(ctx, "  "); err == nil {
		t.Fatal("GetPublicRequireSSO with blank tenant = nil, want a usage error")
	}
	if pool.query != "" {
		t.Fatalf("pool queried %q on blank tenant, want zero contact", pool.query)
	}
	if spans := rec.Snapshot(); len(spans) != 0 {
		t.Fatalf("store spans = %v, want none on the empty-tenant path", spans)
	}
}

// TestStore_GetSignInPolicyStaysSpanSilent pins the gate's existing
// silence: the per-tenant SSO gate the providers lane consults
// emits no span, so the per-request P-READ evidence on that lane
// stays exactly-one even after the public reader lands beside it.
func TestStore_GetSignInPolicyStaysSpanSilent(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: true}}
	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	got, err := NewStoreFromPool(pool).requireSSOViaPolicy(ctx, "tenant_a")
	if err != nil {
		t.Fatalf("GetSignInPolicy = %v, want no error", err)
	}
	if !got {
		t.Fatal("GetSignInPolicy = false, want the canned true")
	}
	if spans := rec.Snapshot(); len(spans) != 0 {
		t.Fatalf("gate spans = %v, want none (gate stays span-silent)", spans)
	}
}
