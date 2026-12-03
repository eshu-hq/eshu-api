// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubLocalHandler counts calls and writes status.
type stubLocalHandler struct {
	calls int
	code  int
	body  string
}

func (h *stubLocalHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	h.calls++
	w.WriteHeader(h.code)
	_, _ = w.Write([]byte(h.body))
}

// codeStoresLocalServer builds a server with a configured core
// origin, so the generic core reaches the authorizer branch.
func codeStoresLocalServer(t *testing.T) *Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	return NewServer(upstream.URL, skeletonTestKey)
}

func TestServeCodeStoresLocalAsDenyBranch(t *testing.T) {
	t.Parallel()

	srv := codeStoresLocalServer(t)
	deny := func(allScopes bool) bool { return false }
	stub := &stubLocalHandler{code: http.StatusOK, body: "ok"}
	rec := httptest.NewRecorder()
	srv.serveCodeStoresLocalAs(rec, httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", nil),
		true, stub, deny, "test-family deny", "test budget", "test unconfigured")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "test-family deny") {
		t.Fatalf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if stub.calls != 0 {
		t.Fatalf("deny reached the library %d times, want 0", stub.calls)
	}
}

func TestServeCodeStoresLocalAsAllowBranch(t *testing.T) {
	t.Parallel()

	srv := codeStoresLocalServer(t)
	allow := func(allScopes bool) bool { return true }
	stub := &stubLocalHandler{code: http.StatusOK, body: "ok"}
	rec := httptest.NewRecorder()
	srv.serveCodeStoresLocalAs(rec, httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", nil),
		true, stub, allow, "test-family deny", "test budget", "test unconfigured")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("allow = %d %q, want the library answer", rec.Code, rec.Body.String())
	}
	if stub.calls != 1 {
		t.Fatalf("allow reached the library %d times, want 1", stub.calls)
	}
}

func TestServeCodeStoresLocalAsUnconfigured(t *testing.T) {
	t.Parallel()

	srv := codeStoresLocalServer(t)
	allow := func(allScopes bool) bool { return true }
	rec := httptest.NewRecorder()
	srv.serveCodeStoresLocalAs(rec, httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", nil),
		true, nil, allow, "test-family deny", "test budget", "test unconfigured")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "test unconfigured") {
		t.Fatalf("nil handler = %d %q, want the dest local 503", rec.Code, rec.Body.String())
	}
}

func TestServeCodeStoresLocalAsWithoutOrigin(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	allow := func(allScopes bool) bool { return true }
	stub := &stubLocalHandler{code: http.StatusOK, body: "ok"}
	rec := httptest.NewRecorder()
	srv.serveCodeStoresLocalAs(rec, httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", nil),
		true, stub, allow, "test-family deny", "test budget", "test unconfigured")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil origin = %d, want the backend-unavailable 503", rec.Code)
	}
	if stub.calls != 0 {
		t.Fatalf("nil origin reached the library %d times, want 0", stub.calls)
	}
}
