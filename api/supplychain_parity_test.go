// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-SCAN differential parity (eshu-hq/eshu-api#311): the
// dest seam's flag-ON answer must be byte-identical to the pinned
// coreserve library mux served standalone on identical inputs, and
// byte-identical to the flag-OFF answer relayed from a core origin
// that IS that same library mux (today's core-served behavior).
// Empirical fork, settled by running this suite's probe first: the
// minimal CoreServeDeps that answer this route correctly are the
// shared APIKey plus AuthEnforcementConfigured — DB nil, no
// resolvers — because the handler is static (no store port). Empty
// deps answer anonymously (dev mode), so the boot must never attach
// a mux without an enforcement source (cmd/eshu-api/supplychain_boot.go).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// supplyChainLibraryMux builds the pinned library mux the way the
// boot does: shared key, enforcement configured, no stores.
func supplyChainLibraryMux(t *testing.T) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// scannerParityInputs is the outcome matrix: the plain read, the
// route-filtered read, the invalid-route 400, both negotiated
// shapes, and the trailing-slash spelling (core 404s it; the local
// lane must 404 identically).
var scannerParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"plain", scannerContractTarget, ""},
	{"envelope", scannerContractTarget, EnvelopeMIME},
	{"route filtered", scannerContractTarget + "?route=impact_findings", ""},
	{"route filtered envelope", scannerContractTarget + "?route=scanner_report", EnvelopeMIME},
	{"route invalid", scannerContractTarget + "?route=whole_graph", ""},
	{"trailing slash", scannerContractTarget + "/", ""},
}

// serveScannerIdentical issues one shared-key request with a pinned
// correlation ID, so any correlation-carrying error body is
// byte-comparable across the two serving paths.
func serveScannerIdentical(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func assertScannerParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	if gotCT, wantCT := got.Header().Get("Content-Type"), want.Header().Get("Content-Type"); gotCT != wantCT {
		t.Errorf("%s: Content-Type = %q, want %q", name, gotCT, wantCT)
	}
}

// TestSupplyChainScannerParityVsLibraryStandalone is the
// differential proof: dest seam (flag ON, real library) vs the same
// library mux standalone, identical inputs, byte-identical answers,
// zero core contact on the dest side.
func TestSupplyChainScannerParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	_, handler, core, counter := supplyChainServer(t, library, nil)

	for _, in := range scannerParityInputs {
		want := serveScannerIdentical(library, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain scanner parity")

	// The success leg really is the static contract, not a stub.
	rec := serveScannerIdentical(handler, scannerContractTarget, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "eshu.vulnerability_scanner_read_contract.v1") {
		t.Errorf("contract body = %d %.120q, want the v1 scanner contract", rec.Code, rec.Body.String())
	}
}

// TestSupplyChainScannerParityVsCoreForward proves the flag flip is
// byte-neutral against today's behavior: a core origin running the
// same library mux answers the flag-OFF forward, and the flag-ON
// local lane must match it byte for byte on every input.
func TestSupplyChainScannerParityVsCoreForward(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)

	srv := NewServer(coreServer.URL, skeletonTestKey).WithSupplyChainLibrary(library)
	handler := srv.Handler(DefaultV0Sunset)

	for _, in := range scannerParityInputs {
		srv.WithSupplyChainCompute(false)
		want := serveScannerIdentical(handler, in.target, in.accept)
		srv.WithSupplyChainCompute(true)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}
