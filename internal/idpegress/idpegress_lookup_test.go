// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package idpegress

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

// TestDefaultLookupLocalhost pins the production resolver seam:
// localhost resolves through the host table with no network, and
// every answer comes back unmapped and loopback.
func TestDefaultLookupLocalhost(t *testing.T) {
	addrs, err := defaultLookup(context.Background(), "localhost")
	if err != nil {
		t.Fatalf("defaultLookup(localhost) error = %v, want nil", err)
	}
	if len(addrs) == 0 {
		t.Fatal("defaultLookup(localhost) = no addresses, want at least one")
	}
	for _, addr := range addrs {
		if !addr.IsLoopback() {
			t.Errorf("defaultLookup(localhost) returned %s, want loopback only", addr)
		}
		if addr.Is4In6() {
			t.Errorf("defaultLookup(localhost) returned %s still 4-in-6 mapped, want unmapped", addr)
		}
	}
}

// TestDefaultLookupCanceledContext pins the resolver error path: a
// canceled context surfaces as a lookup error, never a partial answer.
func TestDefaultLookupCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if addrs, err := defaultLookup(ctx, "localhost"); err == nil {
		t.Fatalf("defaultLookup(canceled) = (%v, nil), want an error", addrs)
	}
}

// TestResolveValidatedLiteralIP pins the literal-IP fast path: a
// global literal is validated with no resolution at all.
func TestResolveValidatedLiteralIP(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		t.Fatal("lookup called for a literal-IP host")
		return nil, nil
	}
	addrs, err := resolveValidated(context.Background(), lookup, "8.8.8.8", errProbeDial)
	if err != nil {
		t.Fatalf("resolveValidated(8.8.8.8) error = %v, want nil", err)
	}
	if len(addrs) != 1 || addrs[0] != netip.MustParseAddr("8.8.8.8") {
		t.Fatalf("resolveValidated(8.8.8.8) = %v, want [8.8.8.8]", addrs)
	}
}

// TestResolveValidatedLookupFailure pins the refusal on a resolver
// failure: the calling policy's dial refusal, never the raw DNS error.
func TestResolveValidatedLookupFailure(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return nil, errors.New("dns exploded")
	}
	_, err := resolveValidated(context.Background(), lookup, "idp.example.com", errLoginDial)
	if !errors.Is(err, errLoginDial) {
		t.Fatalf("resolveValidated(lookup error) = %v, want the login dial refusal", err)
	}
}

// TestGuardDialerRejectsPortlessAddr pins the address-shape refusal:
// an addr with no port is refused before any resolution.
func TestGuardDialerRejectsPortlessAddr(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		t.Fatal("lookup called for a portless addr")
		return nil, nil
	}
	d := &guardDialer{lookup: lookup, dialErr: errBearerDial}
	if _, err := d.dialContext(context.Background(), "tcp", "idp.example.com"); !errors.Is(err, errBearerDial) {
		t.Fatalf("dialContext(no port) = %v, want the bearer dial refusal", err)
	}
}
