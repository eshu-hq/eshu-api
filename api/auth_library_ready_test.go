// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// failingScopedResolver resolves every scoped token to an error so
// the unified gate fails closed without calling the next handler.
type failingScopedResolver struct{ err error }

func (r failingScopedResolver) ResolveScopedToken(context.Context, string) (localquery.AuthContext, bool, error) {
	return localquery.AuthContext{}, false, r.err
}

// TestAuthLibraryReadyUnifiedGateLegs pins the nil-library legs under
// unified auth: a caller the unified gate admits still receives the
// local 503 (no auth compute store is configured), while a caller the
// gate rejects never reaches that 503 because the gate answers first.
// A configured library reports ready without writing anything.
func TestAuthLibraryReadyUnifiedGateLegs(t *testing.T) {
	t.Parallel()

	deps := localquery.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		ScopedTokenResolver:       failingScopedResolver{err: errors.New("scoped resolver down")},
	}
	srv := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(deps)

	// Admitted by the unified gate: the readiness leg itself answers
	// the standing local 503.
	admitted := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil)
	admitted.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	admittedRec := httptest.NewRecorder()
	if ready := srv.authLibraryReady(admittedRec, admitted, nil, time.Now()); ready {
		t.Fatal("admitted nil-library call reported ready, want the local 503 leg")
	}
	if admittedRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("admitted nil-library status = %d %q, want the local 503", admittedRec.Code, admittedRec.Body.String())
	}
	if body := admittedRec.Body.String(); !strings.Contains(body, "auth compute store is not configured") {
		t.Errorf("admitted nil-library body = %q, want the not-configured message", body)
	}

	// Rejected by the unified gate: the gate's own refusal is the
	// answer, never the local 503.
	rejected := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	rejectedRec := httptest.NewRecorder()
	if ready := srv.authLibraryReady(rejectedRec, rejected, nil, time.Now()); ready {
		t.Fatal("rejected nil-library call reported ready, want the gate refusal")
	}
	if body := rejectedRec.Body.String(); strings.Contains(body, "auth compute store is not configured") {
		t.Errorf("rejected nil-library body = %q, want no not-configured 503 behind the gate refusal", body)
	}

	// A configured library is ready and the leg writes nothing.
	library := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	readyRec := httptest.NewRecorder()
	if ready := srv.authLibraryReady(readyRec, admitted, library, time.Now()); !ready {
		t.Fatal("configured library reported not ready, want ready")
	}
	if readyRec.Body.Len() != 0 {
		t.Errorf("configured library leg wrote %q, want no bytes", readyRec.Body.String())
	}
}

// hijackFakeWriter is a ResponseWriter that also implements
// http.Hijacker, returning a sentinel error so the forwarder's
// pass-through is observable.
type hijackFakeWriter struct {
	header http.Header
	err    error
}

func (w *hijackFakeWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *hijackFakeWriter) Write(p []byte) (int, error) { return len(p), nil }

func (w *hijackFakeWriter) WriteHeader(int) {}

func (w *hijackFakeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, w.err
}

// TestStatusWriterHijackLegs pins both hijack legs of the telemetry
// statusWriter: it forwards to an underlying http.Hijacker untouched,
// and refuses with the standing error when the underlying writer
// cannot hijack (so the relay abort fails loudly instead of silently
// no-oping behind the wrapper).
func TestStatusWriterHijackLegs(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("hijack sentinel")
	forwarding := &statusWriter{ResponseWriter: &hijackFakeWriter{err: sentinel}}
	conn, rw, err := forwarding.Hijack()
	if conn != nil || rw != nil || !errors.Is(err, sentinel) {
		t.Fatalf("forwarding Hijack = (%v, %v, %v), want the underlying sentinel error", conn, rw, err)
	}

	refusing := &statusWriter{ResponseWriter: httptest.NewRecorder()}
	conn, rw, err = refusing.Hijack()
	if conn != nil || rw != nil || err == nil || !strings.Contains(err.Error(), "does not support hijacking") {
		t.Fatalf("refusing Hijack = (%v, %v, %v), want the standing refusal", conn, rw, err)
	}
}

// TestWithCodeStoresHandlerAttaches pins the shared code-stores
// attach: the handler lands on the server slot the code lanes serve
// from, the same server returns for chaining, and a nil handler
// clears the slot back to the unconfigured local-503 posture.
func TestWithCodeStoresHandlerAttaches(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	if got := srv.WithCodeStoresHandler(handler); got != srv {
		t.Fatalf("WithCodeStoresHandler returned %p, want the same server %p for chaining", got, srv)
	}
	if srv.codeStoresHandler == nil {
		t.Fatal("WithCodeStoresHandler left the code-stores slot nil, want the attached handler")
	}
	srv.WithCodeStoresHandler(nil)
	if srv.codeStoresHandler != nil {
		t.Fatal("WithCodeStoresHandler(nil) kept a handler, want the unconfigured slot")
	}
}
