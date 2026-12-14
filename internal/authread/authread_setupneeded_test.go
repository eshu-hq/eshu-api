// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestStore_SetupNeededTrueAndFalse pins the consumer-port read for
// the flag-ON setup-state lane (Refs eshu-hq/eshu-api#195): the
// canned EXISTS bit comes back verbatim with the fixed
// [default default] bind args — never caller input, the route has no
// tenant param.
func TestStore_SetupNeededTrueAndFalse(t *testing.T) {
	t.Parallel()

	for _, want := range []bool{true, false} {
		pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: want}}
		got, err := NewStoreFromPool(pool).SetupNeeded(context.Background())
		if err != nil {
			t.Fatalf("want=%v: SetupNeeded = %v, want no error", want, err)
		}
		if got != want {
			t.Fatalf("want=%v: SetupNeeded = %v, want %v", want, got, want)
		}
		if len(pool.args) != 2 || pool.args[0] != "default" || pool.args[1] != "default" {
			t.Fatalf("want=%v: bind args = %v, want exactly [default default] (fixed slot, never caller input)", want, pool.args)
		}
	}
}

// TestStore_SetupNeededNoRowDefaultsFalse pins the no-row case: a
// missing (or consumed, or cleared — the SQL filters those to the
// same EXISTS-false) bootstrap row reads as false, never an error.
func TestStore_SetupNeededNoRowDefaultsFalse(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{}}
	got, err := NewStoreFromPool(pool).SetupNeeded(context.Background())
	if err != nil {
		t.Fatalf("SetupNeeded on no row = %v, want no error", err)
	}
	if got {
		t.Fatal("SetupNeeded on no row = true, want false (no retrievable credential)")
	}
}

// TestStore_SetupNeededQueryShapePinsGuardrails pins the SQL
// guardrails: the EXISTS form over identity_bootstrap_credentials,
// the fixed-slot predicates, the setup_completed_at seal predicate
// core's selectSetupNeededQuery uses since #12776, and the
// credential-value columns that must NEVER be selected (no
// sealed_credential, no key_id, no hashes, no DEK/keyring — the lane
// reads the seal signal only). consumed_at is no longer the seal: a
// deferred step-3 seal consumes the credential while setup stays open
// for the authenticated step 4, so a consumed_at predicate would
// report the wizard closed while core still reports it open.
func TestStore_SetupNeededQueryShapePinsGuardrails(t *testing.T) {
	t.Parallel()

	for _, clause := range []string{
		"SELECT EXISTS(SELECT 1",
		"FROM identity_bootstrap_credentials",
		"tenant_id = $1",
		"workspace_id = $2",
		"setup_completed_at IS NULL",
	} {
		if !strings.Contains(setupNeededQuery, clause) {
			t.Fatalf("store SQL missing %q:\n%s", clause, setupNeededQuery)
		}
	}
	if got := strings.Count(setupNeededQuery, "$"); got != 2 {
		t.Fatalf("store SQL has %d bind markers, want exactly 2 (fixed slot only)", got)
	}
	for _, forbidden := range []string{
		"consumed_at",
		"sealed_credential",
		"key_id",
		"password_hash",
		"recovery_code",
		"keyring",
	} {
		if strings.Contains(setupNeededQuery, forbidden) {
			t.Fatalf("store SQL contains %q: the seal read must never select credential material", forbidden)
		}
	}
}

// TestStore_SetupNeededEmitsExactlyOneSpan pins the P-READ
// evidence: one finished postgresql/read span named
// "auth setup state read" per successful seal read.
func TestStore_SetupNeededEmitsExactlyOneSpan(t *testing.T) {
	t.Parallel()

	pool := &fakeAuthPool{rows: &fakeAuthRows{ids: []string{"t"}, ssoMode: true, ssoVal: true}}
	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	if _, err := NewStoreFromPool(pool).SetupNeeded(ctx); err != nil {
		t.Fatalf("SetupNeeded = %v, want no error", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 {
		t.Fatalf("store spans = %v, want exactly one", spans)
	}
	if spans[0].System != storespans.StoreSystemPostgreSQL || spans[0].Operation != storespans.StoreOpRead {
		t.Fatalf("store span = %+v, want (postgresql, read)", spans[0])
	}
	if spans[0].Name != "auth setup state read" {
		t.Fatalf("store span name = %q, want %q", spans[0].Name, "auth setup state read")
	}
}

// TestStore_SetupNeededErrorEmitsNoSpan pins that every failure
// path — pool failure, scan failure, terminal rows error,
// unconfigured store — surfaces an error with span silence: a
// failed seal read must never file success evidence.
func TestStore_SetupNeededErrorEmitsNoSpan(t *testing.T) {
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
		if _, err := store.SetupNeeded(ctx); err == nil {
			t.Errorf("%s: SetupNeeded = nil, want an error", name)
		}
		if spans := rec.Snapshot(); len(spans) != 0 {
			t.Errorf("%s: store spans = %v, want none on the error path", name, spans)
		}
	}
}
