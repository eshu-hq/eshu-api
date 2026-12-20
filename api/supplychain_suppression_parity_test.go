// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-SUPPRESS differential parity (eshu-hq/eshu-api#443):
// the dest seam's flag-ON write-ready answer must be byte-identical
// to the pinned coreserve library mux served standalone on
// identical inputs, and byte-identical to the flag-OFF answer
// relayed from a core origin that IS that same library mux
// (today's core-served behavior). Both muxes here are built over a
// dead but non-nil DB, so the store-touching leg answers the
// library's fixed store-error body identically on both sides — a
// DB-nil mux is never used: settled while writing this suite, it
// panics in the store's Begin on a valid upsert, which is exactly
// why the boot builds the writer mux only over a probed pool. This
// suite proves the seam adds no byte and moves no judgment; data
// parity (201/200 generations) over a least-privilege writer role
// is the live proof in
// cmd/eshu-api/supplychain_suppressions_live_test.go. The matrix
// covers the pre-store legs core's handler judges first (the 400
// validation set), the store leg, both negotiated shapes, the
// trailing-slash spelling, and the v1 alias through the production
// v1 rewrite on both sides.

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// suppressionStoreMux builds the pinned library mux over a dead
// but non-nil DB: the suppression store's Begin fails at once
// (connection refused), so a valid upsert answers the library's
// fixed store-error body instead of touching a database — and
// instead of the nil-DB panic a DB-nil mux takes on this route.
func suppressionStoreMux(t *testing.T) http.Handler {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://parity:parity@127.0.0.1:1/parity?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open dead DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// suppressionParityInputs is the outcome matrix. Auth and body
// validation run ahead of the store in core's handler, so the 400
// legs are real handler answers even with no database; the valid
// leg pins seam transparency over the library's store answer.
var suppressionParityInputs = []struct {
	name   string
	target string
	body   string
	accept string
}{
	{"valid", "/api/v0/supply-chain/impact/suppressions", suppressionBody, ""},
	{"valid envelope", "/api/v0/supply-chain/impact/suppressions", suppressionBody, EnvelopeMIME},
	{"valid with expires", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s2","justification":"ignored","authored_at":"2026-01-01T00:00:00Z","expires_at":"2027-01-01T00:00:00Z","reason":"r","evidence_ref":"e","scope":{"purl":"pkg:npm/lodash@4.17.20"}}`, ""},
	{"unknown field", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"},"dry_run":true}`, ""},
	{"missing suppression id", "/api/v0/supply-chain/impact/suppressions", `{"justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"bad justification", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"whatever","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"bad authored at", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"yesterday","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"missing reason", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","scope":{"cve_id":"CVE-1"}}`, ""},
	{"undiscoverable scope", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"workload_id":"deploy/web"}}`, ""},
	{"ignored without expires", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"ignored","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"expires before authored", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","expires_at":"2025-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"malformed json", "/api/v0/supply-chain/impact/suppressions", `{"suppression_id":`, ""},
	{"trailing json value", "/api/v0/supply-chain/impact/suppressions", suppressionBody + ` {}`, ""},
	{"empty body", "/api/v0/supply-chain/impact/suppressions", ``, ""},
	{"trailing slash", "/api/v0/supply-chain/impact/suppressions/", suppressionBody, ""},
	{"v1 alias", "/api/v1/supply-chain/impact/suppressions", suppressionBody, ""},
	{"v1 trailing slash", "/api/v1/supply-chain/impact/suppressions/", suppressionBody, ""},
}

// serveSuppressionIdentical issues one shared-key suppression POST
// with a pinned correlation ID, so any correlation-carrying error
// body is byte-comparable across the two serving paths.
func serveSuppressionIdentical(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestSupplyChainSuppressionParityVsLibraryStandalone is the
// hermetic differential proof: dest seam (flag ON, write ready,
// real library) vs the same library mux standalone, identical
// inputs, byte-identical answers, zero core contact on the dest
// side.
func TestSupplyChainSuppressionParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := suppressionStoreMux(t)
	srv, handler, core := suppressionServer(t, library, true, nil)

	// The standalone reference rides the same production outer
	// stack as the advisory suite's (v1 rewrite inside the
	// deprecation headers, plus the instrumented correlation
	// echo), so the comparison proves the lane itself adds no byte.
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range suppressionParityInputs {
		want := serveSuppressionIdentical(standalone, in.target, in.body, in.accept)
		got := serveSuppressionIdentical(handler, in.target, in.body, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestSupplyChainSuppressionParityVsStandaloneMux proves the flag
// flip is byte-neutral against today's behavior: a core origin
// running the same library mux answers the flag-OFF write-through,
// and the flag-ON local lane must match it byte for byte on every
// input.
func TestSupplyChainSuppressionParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := suppressionStoreMux(t)

	srv := NewServer(skeletonTestKey).WithSupplyChainSuppressionLibrary(library).WithSupplyChainSuppressionWriteReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	for _, in := range suppressionParityInputs {
		srv.WithSupplyChainSuppressionCompute(false)
		off := serveSuppressionIdentical(handler, in.target, in.body, in.accept)
		if off.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
		}
		assertBackendUnavailable(t, off)
		want := serveSuppressionIdentical(standalone, in.target, in.body, in.accept)
		srv.WithSupplyChainSuppressionCompute(true)
		got := serveSuppressionIdentical(handler, in.target, in.body, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}
