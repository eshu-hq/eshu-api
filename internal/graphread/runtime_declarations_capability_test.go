// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	runtimedeclaration "github.com/eshu-hq/eshu-api/internal/query/runtime/declaration"
)

func TestRuntimeDeclarationsCapabilityRegistered(t *testing.T) {
	t.Parallel()

	if querycontract.CapabilityUnsupported(querycontract.ProfileProduction, runtimedeclaration.Capability) {
		t.Errorf("CapabilityUnsupported(%q, %q) = true, want false (capability row must be registered)",
			querycontract.ProfileProduction, runtimedeclaration.Capability)
	}
	if !querycontract.CapabilityUnsupported(querycontract.ProfileLocalLightweight, runtimedeclaration.Capability) {
		t.Errorf("CapabilityUnsupported(%q, %q) = false, want true",
			querycontract.ProfileLocalLightweight, runtimedeclaration.Capability)
	}

	mux := http.NewServeMux()
	(&runtimedeclaration.Handler{
		Profile: querycontract.ProfileProduction,
	}).Mount(mux)

	badReq := httptest.NewRequest(http.MethodPost, "/api/v0/runtime-declarations/query", strings.NewReader("{"))
	badReq.Header.Set("Content-Type", "application/json")
	if querycontract.RepositoryAccessFilterFromContext(badReq.Context()).Empty() {
		t.Fatal("RepositoryAccessFilterFromContext(fresh request).Empty() = true, want false")
	}

	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON POST status = %d body = %s, want %d", badRec.Code, badRec.Body.String(), http.StatusBadRequest)
	}

	// A valid JSON body with nil Neo4j must pass both capability gating and
	// access filtering (not short-circuit to an empty 200) and reach the graph
	// backend unavailable check (503).
	validReq := httptest.NewRequest(http.MethodPost, "/api/v0/runtime-declarations/query", strings.NewReader(`{}`))
	validReq.Header.Set("Content-Type", "application/json")
	validRec := httptest.NewRecorder()
	mux.ServeHTTP(validRec, validReq)
	if validRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("valid JSON POST with nil Neo4j status = %d body = %s, want %d",
			validRec.Code, validRec.Body.String(), http.StatusServiceUnavailable)
	}
}
