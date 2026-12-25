// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/wirecontract/httpwire"
)

const skeletonTestKey = "test-shared-key"

// decodeBody decodes a recorder body into a string map for shape assertions.
func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	body, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode body %q: %v", body, err)
	}
	return decoded
}

// TestWriteUnauthorized_PlainShape pins the default 401 wire shape: the
// bare Bearer [REDACTED] the error_code/message/correlation_id body the live
// path serves today to callers that did not negotiate the envelope.
func TestWriteUnauthorized_PlainShape(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest("GET", "/api/v0/status", nil)
	rec := httptest.NewRecorder()
	WriteUnauthorized(rec, req)

	resp := rec.Result()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := resp.Header.Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("WWW-Authenticate = %q, want bare 'Bearer'", got)
	}
	decoded := decodeBody(t, rec)
	if decoded["error_code"] != "unauthenticated" {
		t.Errorf("error_code = %v, want 'unauthenticated'", decoded["error_code"])
	}
	if decoded["message"] != "authentication is required" {
		t.Errorf("message = %v, want 'authentication is required'", decoded["message"])
	}
	correlation, _ := decoded["correlation_id"].(string)
	if correlation == "" {
		t.Errorf("correlation_id is empty, want a generated identifier")
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want JSON", ct)
	}
}

// decodeEnvelope decodes a recorder body once into both the generic map
// and the sorted top-level key set. A recorder body reads exactly once
// (Result caches the response), so envelope-shape tests take both views
// from this single read. The exact key set pins the envelope wire shape:
// adding, removing, or renaming a top-level field fails the caller.
func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (map[string]any, []string) {
	t.Helper()

	body, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode body %q: %v", body, err)
	}
	keys := make([]string, 0, len(decoded))
	for k := range decoded {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return decoded, keys
}

// TestWriteUnauthorized_EnvelopeShape pins the negotiated-envelope 401:
// the exact top-level key set (data, truth, error) plus an error section
// carrying code/message/correlation_id.
func TestWriteUnauthorized_EnvelopeShape(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest("GET", "/api/v0/status", nil)
	req.Header.Set("Accept", "application/eshu.envelope+json")
	rec := httptest.NewRecorder()
	WriteUnauthorized(rec, req)

	if rec.Result().StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Result().StatusCode)
	}
	decoded, keys := decodeEnvelope(t, rec)
	if !slices.Equal(keys, []string{"data", "error", "truth"}) {
		t.Fatalf("top-level keys = %v, want [data error truth]", keys)
	}
	errSection, ok := decoded["error"].(map[string]any)
	if !ok {
		t.Fatalf("body has no error section: %v", decoded)
	}
	if errSection["code"] != "unauthenticated" {
		t.Errorf("error.code = %v, want 'unauthenticated'", errSection["code"])
	}
	if errSection["message"] != "authentication is required" {
		t.Errorf("error.message = %v, want 'authentication is required'", errSection["message"])
	}
	if errSection["correlation_id"] == nil || errSection["correlation_id"] == "" {
		t.Errorf("error.correlation_id is empty, want a generated identifier")
	}
}

// TestCorrelationID_EchoesCallerHeaders pins correlation propagation: a
// caller-supplied ID round-trips, otherwise the server mints one. Two
// minted IDs must differ so they can actually correlate distinct calls.
func TestCorrelationID_EchoesCallerHeaders(t *testing.T) {
	t.Parallel()

	echo := func(header, value string) string {
		req := httptest.NewRequest("GET", "/api/v0/status", nil)
		if header != "" {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		WriteUnauthorized(rec, req)
		decoded := decodeBody(t, rec)
		correlation, _ := decoded["correlation_id"].(string)
		return correlation
	}

	if got := echo("X-Correlation-ID", "caller-1"); got != "caller-1" {
		t.Errorf("X-Correlation-ID echo = %q, want 'caller-1'", got)
	}
	if got := echo("X-Request-ID", "caller-2"); got != "caller-2" {
		t.Errorf("X-Request-ID echo = %q, want 'caller-2'", got)
	}
	first, second := echo("", ""), echo("", "")
	if first == "" || second == "" {
		t.Fatalf("minted IDs = %q, %q: want non-empty identifiers", first, second)
	}
	if first == second {
		t.Errorf("minted IDs are equal (%q): want distinct identifiers", first)
	}
}

// TestRequireAuth_Gate pins the gate: public probes pass without a key,
// /api/* passes only with the exact bearer key, everything else 401s.
// An empty configured key fails closed.
func TestRequireAuth_Gate(t *testing.T) {
	t.Parallel()

	downstream := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	call := func(apiKey, path, authHeader string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		rec := httptest.NewRecorder()
		RequireAuth(apiKey, downstream).ServeHTTP(rec, req)
		return rec
	}

	t.Run("gate carries no public-path exceptions", func(t *testing.T) {
		t.Parallel()

		// Probes stay public because the router registers them outside
		// the gate (pinned in router_test), not because the gate admits
		// them: the gate denies every path it wraps without a key.
		for _, path := range []string{"/health", "/readyz", "/api/v0/status"} {
			if rec := call(skeletonTestKey, path, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s without credential status = %d, want 401", path, rec.Code)
			}
		}
	})

	t.Run("api route without credential is 401", func(t *testing.T) {
		t.Parallel()

		rec := call(skeletonTestKey, "/api/v0/repositories", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Result().Header.Get("WWW-Authenticate"); got != "Bearer" {
			t.Fatalf("WWW-Authenticate = %q, want bare 'Bearer'", got)
		}
	})

	t.Run("api route with wrong key is 401", func(t *testing.T) {
		t.Parallel()

		rec := call(skeletonTestKey, "/api/v0/repositories", "Bearer wrong")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("api route with non-bearer scheme is 401", func(t *testing.T) {
		t.Parallel()

		rec := call(skeletonTestKey, "/api/v0/repositories", "Basic abc123")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("api route with empty bearer is 401", func(t *testing.T) {
		t.Parallel()

		rec := call(skeletonTestKey, "/api/v0/repositories", "Bearer ")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("api route with exact key passes", func(t *testing.T) {
		t.Parallel()

		rec := call(skeletonTestKey, "/api/v0/repositories", "Bearer "+skeletonTestKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("empty configured key fails closed", func(t *testing.T) {
		t.Parallel()

		rec := call("", "/api/v0/repositories", "Bearer "+skeletonTestKey)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401 with no key configured", rec.Code)
		}
	})

	t.Run("key comparison is exact", func(t *testing.T) {
		t.Parallel()

		for _, candidate := range []string{"Bearer " + skeletonTestKey + " ", "Bearer  " + skeletonTestKey} {
			rec := call(skeletonTestKey, "/api/v0/repositories", candidate)
			if rec.Code != http.StatusOK {
				t.Fatalf("auth %q status = %d, want 200 (surrounding whitespace is trimmed)", candidate, rec.Code)
			}
		}
		if rec := call(skeletonTestKey, "/api/v0/repositories", "Bearer "+strings.ToUpper(skeletonTestKey)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("uppercased key status = %d, want 401 (comparison is case-sensitive)", rec.Code)
		}
	})
}

// TestCorrelationID_HeaderPrecedenceAndFormat pins the lookup order and the
// minted shape: X-Correlation-ID wins over X-Request-ID, surrounding
// whitespace is trimmed, a blank header falls through, and a minted ID is
// 32 lowercase hex characters (16 random bytes).
func TestCorrelationID_HeaderPrecedenceAndFormat(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		headers map[string]string
		want    string // empty means "minted"
	}{
		{"correlation beats request id", map[string]string{"X-Correlation-ID": "c1", "X-Request-ID": "r1"}, "c1"},
		{"value is trimmed", map[string]string{"X-Correlation-ID": "  c2  "}, "c2"},
		{"blank correlation falls through", map[string]string{"X-Correlation-ID": "   ", "X-Request-ID": "r3"}, "r3"},
		{"no headers mints", nil, ""},
		{"all blank mints", map[string]string{"X-Correlation-ID": " ", "X-Request-ID": " "}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/api/v0/status", nil)
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			got := CorrelationID(req)
			if tt.want != "" {
				if got != tt.want {
					t.Errorf("CorrelationID() = %q, want %q", got, tt.want)
				}
				return
			}
			if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got) {
				t.Errorf("minted CorrelationID() = %q, want 32 lowercase hex characters", got)
			}
		})
	}
}

// TestWireHelpersMatchHTTPWire pins api's wire helpers to the shared
// httpwire contract: EnvelopeMIME, writeJSON (SetEscapeHTML(false) + trailing
// newline + unencodable-value status/body parity), acceptsEnvelope, and
// CorrelationID.
func TestWireHelpersMatchHTTPWire(t *testing.T) {
	t.Parallel()

	if EnvelopeMIME != httpwire.EnvelopeMIME {
		t.Fatalf("EnvelopeMIME = %q, want %q", EnvelopeMIME, httpwire.EnvelopeMIME)
	}

	payload := map[string]any{"msg": "a<b&c>d"}
	gotRec := httptest.NewRecorder()
	wantRec := httptest.NewRecorder()
	writeJSON(gotRec, http.StatusCreated, payload)
	httpwire.WriteJSON(wantRec, http.StatusCreated, payload)

	const wantContentType = "application/json; charset=utf-8"
	const wantBody = "{\"msg\":\"a<b&c>d\"}\n"

	if gotRec.Code != http.StatusCreated || gotRec.Code != wantRec.Code {
		t.Fatalf("writeJSON status = %d, want %d (httpwire=%d)", gotRec.Code, http.StatusCreated, wantRec.Code)
	}
	if got := gotRec.Header().Get("Content-Type"); got != wantContentType || got != wantRec.Header().Get("Content-Type") {
		t.Fatalf("writeJSON Content-Type = %q, want %q (httpwire=%q)", got, wantContentType, wantRec.Header().Get("Content-Type"))
	}
	if got := gotRec.Body.String(); got != wantBody || got != wantRec.Body.String() {
		t.Fatalf("writeJSON body = %q, want %q (httpwire=%q)", got, wantBody, wantRec.Body.String())
	}

	// Unencodable value parity with httpwire.WriteJSON / querycontract.WriteJSON:
	// the old json.Marshal 500 pre-buffer guard was deliberately retired to adopt
	// canonical httpwire.WriteJSON (all api callers pass static structs/maps), so
	// header and status are written before encoding, leaving an empty body.
	badGot := httptest.NewRecorder()
	badWant := httptest.NewRecorder()
	writeJSON(badGot, http.StatusOK, map[string]any{"bad": make(chan int)})
	httpwire.WriteJSON(badWant, http.StatusOK, map[string]any{"bad": make(chan int)})
	if badGot.Code != badWant.Code || badGot.Header().Get("Content-Type") != badWant.Header().Get("Content-Type") || badGot.Body.String() != badWant.Body.String() {
		t.Fatalf("unencodable writeJSON = (%d, %q, %q), want (%d, %q, %q)",
			badGot.Code, badGot.Header().Get("Content-Type"), badGot.Body.String(),
			badWant.Code, badWant.Header().Get("Content-Type"), badWant.Body.String())
	}

	acceptCases := []*http.Request{
		nil,
		httptest.NewRequest(http.MethodGet, "/api/v0/status", nil),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/api/v0/status", nil)
			r.Header.Set("Accept", "application/json")
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/api/v0/status", nil)
			r.Header.Set("Accept", httpwire.EnvelopeMIME)
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/api/v0/status", nil)
			r.Header.Set("Accept", "text/plain, "+httpwire.EnvelopeMIME+";q=0.9")
			return r
		}(),
	}
	for i, req := range acceptCases {
		if got, want := acceptsEnvelope(req), httpwire.AcceptsEnvelope(req); got != want {
			t.Errorf("acceptCases[%d]: acceptsEnvelope = %v, want %v", i, got, want)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/status", nil)
	req.Header.Set("X-Correlation-ID", "  corr-parity  ")
	if got, want := CorrelationID(req), httpwire.CorrelationID(req); got != want {
		t.Errorf("CorrelationID = %q, want %q", got, want)
	}
	if minted := CorrelationID(nil); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(minted) {
		t.Errorf("CorrelationID(nil) = %q, want 32 lowercase hex characters", minted)
	}
}
