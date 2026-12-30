// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package local

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const zeroTimeText = "0001-01-01T00:00:00Z"

// TestLoginUnauthenticatedOmitsZeroTimeFields proves a 401 login response
// carries no raw Go zero timestamps, while a locked account still reports
// its real locked_until (eshu-hq/eshu#13594).
func TestLoginUnauthenticatedOmitsZeroTimeFields(t *testing.T) {
	t.Parallel()

	t.Run("invalid login 401 has no zero times", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{authResult: IdentityAuthenticationResult{Status: IdentityAuthInvalid}}
		handler := &IdentityHandler{Store: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/login", bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), zeroTimeText) {
			t.Fatalf("401 body contains a zero timestamp: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"auth"`) {
			t.Fatalf("401 body contains a zero auth object: %s", rec.Body.String())
		}
	})

	t.Run("locked login keeps a real locked_until only", func(t *testing.T) {
		t.Parallel()
		lockedUntil := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		store := &fakeStore{authResult: IdentityAuthenticationResult{Status: IdentityAuthLocked, LockedUntil: lockedUntil}}
		handler := &IdentityHandler{Store: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/login", bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusLocked {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusLocked, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"locked_until":"2026-12-30T12:00:00Z"`) {
			t.Fatalf("locked body lacks the real locked_until: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), zeroTimeText) {
			t.Fatalf("locked body contains a zero timestamp: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"auth"`) {
			t.Fatalf("locked body contains a zero auth object: %s", rec.Body.String())
		}
	})

	t.Run("invalid password rotation 401 has no zero times", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{rotationResult: IdentityAuthenticationResult{Status: IdentityAuthInvalid}}
		handler := &IdentityHandler{Store: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/password/rotate", bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), zeroTimeText) {
			t.Fatalf("401 rotation body contains a zero timestamp: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"auth"`) {
			t.Fatalf("401 rotation body contains a zero auth object: %s", rec.Body.String())
		}
	})

	t.Run("mfa required 202 has no zero times or zero auth", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{authResult: IdentityAuthenticationResult{Status: IdentityAuthMFARequired}}
		handler := &IdentityHandler{Store: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/login", bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusAccepted, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), zeroTimeText) {
			t.Fatalf("202 body contains a zero timestamp: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"auth"`) {
			t.Fatalf("202 body contains a zero auth object: %s", rec.Body.String())
		}
	})

	t.Run("disabled login 403 has no zero times or zero auth", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{authResult: IdentityAuthenticationResult{Status: IdentityAuthDisabled}}
		handler := &IdentityHandler{Store: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/login", bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), zeroTimeText) {
			t.Fatalf("403 body contains a zero timestamp: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"auth"`) {
			t.Fatalf("403 body contains a zero auth object: %s", rec.Body.String())
		}
	})
}
