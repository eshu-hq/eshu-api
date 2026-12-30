// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package local

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func decodeResponseMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v; body = %s", err, rec.Body.String())
	}
	return body
}

func assertKeysAbsent(t *testing.T, body map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if val, has := body[key]; has {
			t.Errorf("response body unexpectedly contains key %q = %#v", key, val)
		}
	}
}

func assertNonZeroRFC3339Key(t *testing.T, body map[string]any, key string) time.Time {
	t.Helper()
	raw, has := body[key]
	if !has {
		t.Fatalf("response body lacks key %q: %#v", key, body)
	}
	text, ok := raw.(string)
	if !ok || text == "" {
		t.Fatalf("response key %q = %#v, want non-empty RFC3339 string", key, raw)
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatalf("response key %q = %q is not RFC3339: %v", key, text, err)
	}
	if parsed.IsZero() {
		t.Fatalf("response key %q = %q is zero time", key, text)
	}
	return parsed
}

// TestLoginUnauthenticatedOmitsZeroTimeFields proves unauthenticated login and
// password-rotation responses omit idle_expires_at, absolute_expires_at,
// locked_until, and auth keys from their JSON payloads, while a locked account
// reports only its real locked_until (eshu-hq/eshu#13594).
func TestLoginUnauthenticatedOmitsZeroTimeFields(t *testing.T) {
	t.Parallel()

	t.Run("invalid login 401 omits zero timestamps and auth", func(t *testing.T) {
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
		body := decodeResponseMap(t, rec)
		if body["status"] != string(IdentityAuthInvalid) {
			t.Fatalf("status field = %#v, want %q", body["status"], IdentityAuthInvalid)
		}
		assertKeysAbsent(t, body, "idle_expires_at", "absolute_expires_at", "locked_until", "auth")
	})

	t.Run("locked login 423 keeps non-zero locked_until and omits other zero fields", func(t *testing.T) {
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
		body := decodeResponseMap(t, rec)
		if body["status"] != string(IdentityAuthLocked) {
			t.Fatalf("status field = %#v, want %q", body["status"], IdentityAuthLocked)
		}
		assertKeysAbsent(t, body, "idle_expires_at", "absolute_expires_at", "auth")
		gotLocked := assertNonZeroRFC3339Key(t, body, "locked_until")
		if !gotLocked.Equal(lockedUntil) {
			t.Fatalf("locked_until = %s, want %s", gotLocked, lockedUntil)
		}
	})

	t.Run("invalid password rotation 401 omits zero timestamps and auth", func(t *testing.T) {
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
		body := decodeResponseMap(t, rec)
		if body["status"] != string(IdentityAuthInvalid) {
			t.Fatalf("status field = %#v, want %q", body["status"], IdentityAuthInvalid)
		}
		assertKeysAbsent(t, body, "idle_expires_at", "absolute_expires_at", "locked_until", "auth")
	})

	t.Run("mfa required 202 omits zero timestamps and auth", func(t *testing.T) {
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
		body := decodeResponseMap(t, rec)
		if body["status"] != string(IdentityAuthMFARequired) {
			t.Fatalf("status field = %#v, want %q", body["status"], IdentityAuthMFARequired)
		}
		assertKeysAbsent(t, body, "idle_expires_at", "absolute_expires_at", "locked_until", "auth")
	})

	t.Run("disabled login 403 omits zero timestamps and auth", func(t *testing.T) {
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
		body := decodeResponseMap(t, rec)
		if body["status"] != string(IdentityAuthDisabled) {
			t.Fatalf("status field = %#v, want %q", body["status"], IdentityAuthDisabled)
		}
		assertKeysAbsent(t, body, "idle_expires_at", "absolute_expires_at", "locked_until", "auth")
	})
}

// TestAuthenticatedSessionResponsesIncludeAuthAndExpiryFields proves that
// successful 200 OK login and password-rotation responses still include
// non-empty auth, idle_expires_at, and absolute_expires_at JSON fields while
// omitting locked_until (eshu-hq/eshu#13594).
func TestAuthenticatedSessionResponsesIncludeAuthAndExpiryFields(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)

	t.Run("authenticated login 200 includes auth and expiry timestamps", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{authResult: IdentityAuthenticationResult{
			Status:        IdentityAuthAuthenticated,
			Authenticated: true,
			Auth: IdentityAuthContext{
				TenantID:      "tenant-a",
				WorkspaceID:   "workspace-a",
				SubjectIDHash: "sha256:owner",
				SubjectClass:  "local_user",
			},
		}}
		handler := &IdentityHandler{
			Store:     store,
			Sessions:  &fakeSessions{},
			NewSecret: sequenceSecrets("session-secret", "csrf-secret"),
			Now:       func() time.Time { return now },
		}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/login", bytes.NewBufferString(
			`{"login_id":"owner","password":"hunter2hunter2"}`,
		))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		body := decodeResponseMap(t, rec)
		authObj, ok := body["auth"].(map[string]any)
		if !ok || len(authObj) == 0 {
			t.Fatalf("auth = %#v, want non-empty JSON object", body["auth"])
		}
		if authObj["mode"] != "browser_session" {
			t.Fatalf("auth.mode = %#v, want %q", authObj["mode"], "browser_session")
		}
		idleAt := assertNonZeroRFC3339Key(t, body, "idle_expires_at")
		absAt := assertNonZeroRFC3339Key(t, body, "absolute_expires_at")
		if !idleAt.After(now) {
			t.Fatalf("idle_expires_at = %s, want after %s", idleAt, now)
		}
		if !absAt.After(now) {
			t.Fatalf("absolute_expires_at = %s, want after %s", absAt, now)
		}
		assertKeysAbsent(t, body, "locked_until")
	})

	t.Run("authenticated password rotation 200 includes auth and expiry timestamps", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{rotationResult: IdentityAuthenticationResult{
			Status:        IdentityAuthAuthenticated,
			Authenticated: true,
			Auth: IdentityAuthContext{
				TenantID:      "tenant-a",
				WorkspaceID:   "workspace-a",
				SubjectIDHash: "sha256:owner",
				SubjectClass:  "local_user",
			},
		}}
		handler := &IdentityHandler{
			Store:     store,
			Sessions:  &fakeSessions{},
			NewSecret: sequenceSecrets("credential-2", "session-secret", "csrf-secret"),
			Now:       func() time.Time { return now },
		}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/password/rotate", bytes.NewBufferString(
			`{"login_id":"owner","current_password":"oldpass1234","new_password":"hunter2hunter2"}`,
		))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		body := decodeResponseMap(t, rec)
		authObj, ok := body["auth"].(map[string]any)
		if !ok || len(authObj) == 0 {
			t.Fatalf("auth = %#v, want non-empty JSON object", body["auth"])
		}
		if authObj["mode"] != "browser_session" {
			t.Fatalf("auth.mode = %#v, want %q", authObj["mode"], "browser_session")
		}
		idleAt := assertNonZeroRFC3339Key(t, body, "idle_expires_at")
		absAt := assertNonZeroRFC3339Key(t, body, "absolute_expires_at")
		if !idleAt.After(now) {
			t.Fatalf("idle_expires_at = %s, want after %s", idleAt, now)
		}
		if !absAt.After(now) {
			t.Fatalf("absolute_expires_at = %s, want after %s", absAt, now)
		}
		assertKeysAbsent(t, body, "locked_until")
	})
}
