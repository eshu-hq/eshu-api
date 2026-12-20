// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Capabilities #197 differential parity (docs/decisions/capabilities-census.md):
// the dest seam's flag-ON answer must be byte-identical to the pinned
// coreserve library mux served standalone on identical inputs, and
// byte-identical to the flag-OFF answer relayed from a core origin
// that IS that same library mux. The matrix covers plain JSON and
// application/eshu.envelope+json, all query parameters (limit, offset,
// view=compact/full, include_authorization=true/false, maturity,
// owner, invalid 400s), the trailing-slash twin /api/v0/capabilities/,
// the /api/v1/capabilities alias, and request-budget expiry.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// capabilitiesLibraryMux builds the pinned store-free library mux the
// way cmd/eshu-api/capabilities_boot.go does: DB nil, Graph nil,
// Getenv nil, GovernanceAudit nil, Profile production, shared key with
// enforcement configured.
func capabilitiesLibraryMux(t testing.TB) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    nil,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// capabilitiesServer builds a flag-toggled Server over a stub core
// origin and installs the transport-level CoreCallCounter.
func capabilitiesServer(t testing.TB, library http.Handler, on bool, tel *Telemetry) (*Server, http.Handler, *stubCore) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	srv := NewServer(skeletonTestKey).
		WithCapabilitiesCompute(on).
		WithCapabilitiesLibrary(library)
	if tel != nil {
		srv.WithTelemetry(tel)
	}
	return srv, srv.Handler(DefaultV0Sunset), core
}

var capabilitiesParityInputs = []struct {
	name       string
	target     string
	accept     string
	wantStatus int
}{
	{"default compact plain", "/api/v0/capabilities", "", http.StatusOK},
	{"default compact envelope", "/api/v0/capabilities", EnvelopeMIME, http.StatusOK},
	{"compact explicit plain", "/api/v0/capabilities?view=compact&include_authorization=false&limit=12&offset=0", "", http.StatusOK},
	{"full with authz plain", "/api/v0/capabilities?view=full&include_authorization=true&limit=500", "", http.StatusOK},
	{"full with authz envelope", "/api/v0/capabilities?view=full&include_authorization=true&limit=500", EnvelopeMIME, http.StatusOK},
	{"filtered maturity owner paging", "/api/v0/capabilities?maturity=ga&owner=query&limit=5&offset=2", "", http.StatusOK},
	{"filtered maturity envelope", "/api/v0/capabilities?maturity=ga&limit=5&offset=0", EnvelopeMIME, http.StatusOK},
	{"unrecognized maturity owner empty 200", "/api/v0/capabilities?maturity=no_such_maturity&owner=no_such_owner", "", http.StatusOK},
	{"past-end offset empty 200", "/api/v0/capabilities?offset=99999", "", http.StatusOK},
	{"invalid limit zero plain", "/api/v0/capabilities?limit=0", "", http.StatusBadRequest},
	{"invalid limit over max plain", "/api/v0/capabilities?limit=501", "", http.StatusBadRequest},
	{"invalid limit non-int envelope", "/api/v0/capabilities?limit=abc", EnvelopeMIME, http.StatusBadRequest},
	{"invalid offset negative plain", "/api/v0/capabilities?offset=-1", "", http.StatusBadRequest},
	{"invalid view plain", "/api/v0/capabilities?view=bogus", "", http.StatusBadRequest},
	{"invalid view envelope", "/api/v0/capabilities?view=bogus", EnvelopeMIME, http.StatusBadRequest},
	{"invalid include_authorization plain", "/api/v0/capabilities?include_authorization=yes", "", http.StatusBadRequest},
	{"invalid include_authorization envelope", "/api/v0/capabilities?include_authorization=yes", EnvelopeMIME, http.StatusBadRequest},
	{"trailing slash 404", "/api/v0/capabilities/", "", http.StatusNotFound},
	{"v1 alias plain", "/api/v1/capabilities", "", http.StatusOK},
	{"v1 alias envelope", "/api/v1/capabilities", EnvelopeMIME, http.StatusOK},
	{"v1 alias full authz", "/api/v1/capabilities?view=full&include_authorization=true&limit=500", "", http.StatusOK},
	{"v1 trailing slash 404", "/api/v1/capabilities/", "", http.StatusNotFound},
}

func serveCapabilitiesIdentical(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "capabilities-parity-corr")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

var capabilitiesParitySkipHeaders = map[string]bool{"Date": true, "Content-Length": true}

func assertCapabilitiesParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || capabilitiesParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

// TestCapabilitiesParityVsLibraryStandalone compares the flag-ON local
// lane against the standalone coreserve mux wrapped in the shared
// outer middleware (deprecation, v1 rewrite, instrumented) across the
// full parameter and negotiation matrix, proving byte identity with
// zero core calls.
func TestCapabilitiesParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := capabilitiesLibraryMux(t)
	srv, handler, core := capabilitiesServer(t, library, true, NewTelemetry(nil))

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	for _, in := range capabilitiesParityInputs {
		want := serveCapabilitiesIdentical(standalone, in.target, in.accept)
		got := serveCapabilitiesIdentical(handler, in.target, in.accept)
		if got.Code != in.wantStatus {
			t.Errorf("%s: status = %d, want %d (body=%q)", in.name, got.Code, in.wantStatus, got.Body.String())
		}
		assertCapabilitiesParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core.hits = %d, want 0", core.hits)
	}

	// Confirm the embedded catalog really served (not a stub) and the
	// envelope reports truth.profile == "production".
	plain := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", "")
	var plainPayload struct {
		Version      string            `json:"version"`
		Capabilities []json.RawMessage `json:"capabilities"`
		Total        int               `json:"total"`
		Limit        int               `json:"limit"`
		Offset       int               `json:"offset"`
	}
	if err := json.Unmarshal(plain.Body.Bytes(), &plainPayload); err != nil {
		t.Fatalf("unmarshal plain capabilities: %v", err)
	}
	if plainPayload.Version == "" || plainPayload.Total <= 0 || plainPayload.Limit != 12 || len(plainPayload.Capabilities) == 0 {
		t.Errorf("unexpected catalog payload: version=%q total=%d limit=%d len=%d",
			plainPayload.Version, plainPayload.Total, plainPayload.Limit, len(plainPayload.Capabilities))
	}

	env := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", EnvelopeMIME)
	var envPayload struct {
		Truth struct {
			Profile string `json:"profile"`
			Basis   string `json:"basis"`
		} `json:"truth"`
	}
	if err := json.Unmarshal(env.Body.Bytes(), &envPayload); err != nil {
		t.Fatalf("unmarshal envelope capabilities: %v", err)
	}
	if envPayload.Truth.Profile != "production" || envPayload.Truth.Basis != "runtime_state" {
		t.Errorf("envelope truth = %+v, want profile=production basis=runtime_state", envPayload.Truth)
	}
}

// TestCapabilitiesParityVsStandaloneMux proves the flag flip is
// byte-neutral against today's core forward: a core origin running the
// same library mux answers the flag-OFF forward, and flag-ON local
// compute matches it byte for byte on every matrix input.
func TestCapabilitiesParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := capabilitiesLibraryMux(t)
	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)

	srv := NewServer(skeletonTestKey).WithCapabilitiesLibrary(library)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	for _, in := range capabilitiesParityInputs {
		srv.WithCapabilitiesCompute(false)
		off := serveCapabilitiesIdentical(handler, in.target, in.accept)
		if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s off: status = %d %q, want local 503 unconfigured", in.name, off.Code, off.Body.String())
		}
		want := serveCapabilitiesIdentical(standalone, in.target, in.accept)
		srv.WithCapabilitiesCompute(true)
		got := serveCapabilitiesIdentical(handler, in.target, in.accept)
		assertCapabilitiesParity(t, in.name, got, want)
	}
}

// TestCapabilitiesBudgetExpiryAnswersRetryable503 pins the request
// budget guard: when the attached library returns without writing
// after the budget expires, the local lane writes a retryable 503 with
// Retry-After: 1 and files outcomeLocalRetryable on viaNative.
func TestCapabilitiesBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})

	for _, tc := range []struct {
		name   string
		accept string
	}{
		{"plain", ""},
		{"envelope", EnvelopeMIME},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tel := NewTelemetry(nil)
			srv, handler, core := capabilitiesServer(t, slow, true, tel)
			srv.WithCapabilitiesBudget(10 * time.Millisecond)

			rec := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", tc.accept)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503 (body=%q)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != capabilitiesBudgetRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, capabilitiesBudgetRetryAfter)
			}
			if !strings.Contains(rec.Body.String(), capabilitiesBudgetMessage) {
				t.Errorf("body = %q, want %q", rec.Body.String(), capabilitiesBudgetMessage)
			}
			if core.hits != 0 {
				t.Errorf("core.hits = %d, want 0", core.hits)
			}
			snap := tel.snapshot()
			if got := snap.dispatches["capabilities"][viaNative][outcomeLocalRetryable]; got != 1 {
				t.Errorf("native local_retryable_503 = %d, want 1 (dispatches=%v)", got, snap.dispatches["capabilities"])
			}
		})
	}
}

// TestCapabilitiesComputeEnabled pins flag parsing: default OFF,
// trimmed case-insensitive "1" and "true" ON, everything else OFF.
func TestCapabilitiesComputeEnabled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw  string
		want bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"FALSE", false},
		{"yes", false},
		{"on", false},
		{"1", true},
		{" 1 ", true},
		{"true", true},
		{"TRUE", true},
		{" True\t", true},
	}
	for _, tc := range cases {
		got := CapabilitiesComputeEnabled(func(k string) string {
			if k == CapabilitiesComputeEnvVar {
				return tc.raw
			}
			return "1"
		})
		if got != tc.want {
			t.Errorf("CapabilitiesComputeEnabled(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
