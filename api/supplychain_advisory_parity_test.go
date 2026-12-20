// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-ADV differential parity (eshu-hq/eshu-api#295,
// #296, #310): the dest seam's flag-ON store-ready answer must be
// byte-identical to the pinned coreserve library mux served
// standalone on identical inputs, and byte-identical to the
// flag-OFF answer relayed from a core origin that IS that same
// library mux (today's core-served behavior). Both muxes here are
// built DB nil, so the store-touching legs answer the library's
// store-down 500 identically on both sides — this suite proves the
// seam adds no byte; data parity over a least-privilege reader
// role is the live proof in
// cmd/eshu-api/supplychain_advisory_live_test.go. The matrix covers
// the pre-store legs core judges first (400s, the anchorless-
// evidence refusal), the store legs, both negotiated shapes, the
// trailing-slash spellings, and the v1 aliases through the
// production v1 rewrite on both sides.

import (
	"net/http"
	"testing"
)

// advisoryParityInputs is the outcome matrix. Limit and scope
// validation run ahead of the store in every handler, so the 400
// legs are real handler answers even with no database; the store
// legs pin seam transparency over the library's store-down answer.
var advisoryParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"catalog plain", "/api/v0/supply-chain/advisories?limit=10", ""},
	{"catalog envelope", "/api/v0/supply-chain/advisories?limit=10", EnvelopeMIME},
	{"catalog missing limit", "/api/v0/supply-chain/advisories", ""},
	{"catalog bad limit", "/api/v0/supply-chain/advisories?limit=abc", ""},
	{"catalog limit over bound", "/api/v0/supply-chain/advisories?limit=100000", ""},
	{"catalog bad kev", "/api/v0/supply-chain/advisories?limit=10&kev_only=maybe", ""},
	{"catalog cursor half", "/api/v0/supply-chain/advisories?limit=10&after_advisory_key=CVE-2024-0001", ""},
	{"catalog filtered", "/api/v0/supply-chain/advisories?limit=10&severity=high&ecosystem=npm&q=CVE&kev_only=true", ""},
	{"catalog trailing slash", "/api/v0/supply-chain/advisories/?limit=10", ""},
	{"catalog v1 alias", "/api/v1/supply-chain/advisories?limit=10", ""},
	{"evidence cve", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", ""},
	{"evidence envelope", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", EnvelopeMIME},
	{"evidence anchorless", "/api/v0/supply-chain/advisories/evidence?limit=10", ""},
	{"evidence missing limit", "/api/v0/supply-chain/advisories/evidence?cve_id=CVE-2024-0001", ""},
	{"evidence package", "/api/v0/supply-chain/advisories/evidence?limit=10&package_id=npm:lodash", ""},
	{"evidence repository", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/widgets", ""},
	{"evidence source filter", "/api/v0/supply-chain/advisories/evidence?limit=10&advisory_id=GHSA-1234-5678-abcd&source=ghsa", ""},
	{"evidence detail summary", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=summary", ""},
	{"evidence detail handles", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=handles", ""},
	{"evidence detail full", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=full", ""},
	{"evidence detail invalid", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=bogus", ""},
	{"evidence trailing slash", "/api/v0/supply-chain/advisories/evidence/?limit=10&cve_id=CVE-2024-0001", ""},
	{"evidence v1 alias", "/api/v1/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", ""},
	{"detail cve", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001", ""},
	{"detail ghsa", "/api/v0/supply-chain/vulnerabilities/GHSA-1234-5678-abcd", ""},
	{"detail envelope", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001", EnvelopeMIME},
	{"detail trailing slash", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001/", ""},
	{"detail v1 alias", "/api/v1/supply-chain/vulnerabilities/CVE-2024-0001", ""},
}

// TestSupplyChainAdvisoryParityVsLibraryStandalone is the hermetic
// differential proof: dest seam (flag ON, store ready, real
// library) vs the same library mux standalone, identical inputs,
// byte-identical answers, zero core contact on the dest side.
func TestSupplyChainAdvisoryParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := advisoryServer(t, library, true, nil)

	// The standalone reference rides the same production outer stack
	// as the scanner suite's (v1 rewrite inside the deprecation
	// headers, plus the instrumented correlation echo), so the
	// comparison proves the lane itself adds no byte.
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range advisoryParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestSupplyChainAdvisoryParityVsStandaloneMux proves the flag flip
// is byte-neutral against today's behavior: a core origin running
// the same library mux answers the flag-OFF forward, and the
// flag-ON local lane must match it byte for byte on every input.
func TestSupplyChainAdvisoryParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)

	srv := NewServer(skeletonTestKey).WithSupplyChainLibrary(library).WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	for _, in := range advisoryParityInputs {
		srv.WithSupplyChainCompute(false)
		off := serveScannerIdentical(handler, in.target, in.accept)
		if off.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
		}
		assertBackendUnavailable(t, off)
		want := serveScannerIdentical(standalone, in.target, in.accept)
		srv.WithSupplyChainCompute(true)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}

// TestSupplyChainAdvisoryOnUsesNoDefaultClient pins the full
// zero-core claim on the real library serve: with the stub
// DefaultTransport installed, flag-ON store-ready advisory reads
// answer with zero default-client calls, zero core hits, and a
// clean CoreCallCounter. Not parallel: it swaps the process-wide
// http.DefaultTransport (see
// TestSupplyChainScannerOnUsesNoDefaultClient).
func TestSupplyChainAdvisoryOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := advisoryServer(t, library, true, nil)

	for _, in := range advisoryParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0 (library-side dial would pass CoreCallCounter)", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
