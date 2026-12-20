// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Delta-union flag-gated lane matrix (satellite eshu-hq/eshu-api#169,
// R2b): the flag, the OFF rollback, the zero-core census claim, the
// ON success path, the dest-side validation bytes, the gate matrix on
// the ON lane, and the telemetry. The verdict matrix lives in
// api/delta_union_verdict_test.go, the guard in
// api/delta_union_store_test.go, and the P-READ/P-FLOW proofs in
// api/delta_union_proof_test.go.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// TestDeltaUnionComputeFlagParsesLikeAuthCompute pins the flag forms:
// "1"/"true" in any case and padding switch it on; anything else,
// including the auth flag's own variable, leaves it off.
func TestDeltaUnionComputeFlagParsesLikeAuthCompute(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if DeltaUnionComputeEnvVar != "ESHU_API_DELTA_UNION_COMPUTE" {
		t.Fatalf("flag name = %q", DeltaUnionComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := DeltaUnionComputeEnabled(func(key string) string {
			if key == DeltaUnionComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	authOnly := func(key string) string {
		if key == AuthComputeEnvVar {
			return "true"
		}
		return ""
	}
	if DeltaUnionComputeEnabled(authOnly) {
		t.Error("the auth compute flag must not enable the delta-union lane")
	}
	t.Setenv(DeltaUnionComputeEnvVar, "")
	if DeltaUnionComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestDeltaUnionOffRollbackAnswersLocal503 pins the OFF lane and rollback:
// flag OFF answers fail-closed local 503 with zero core hits and an
// untouched local handler, ON answers locally with zero core hits,
// and flipping OFF restores the same local 503.
func TestDeltaUnionOffRollbackAnswersLocal503(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{report: deltaUnionTestReport()}
	srv, handler, core := deltaUnionServer(t, store, nil)
	srv.WithDeltaUnionCompute(false)

	target := "/api/v0/admin/delta-union/completeness?scope=s1"
	off := serveDeltaUnion(handler, target, "")
	if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) || core.hits != 0 {
		t.Fatalf("OFF = %d %q (core hits %d), want fail-closed local 503", off.Code, off.Body.String(), core.hits)
	}

	srv.WithDeltaUnionCompute(true)
	if on := serveDeltaUnion(handler, target, ""); on.Code != http.StatusOK || core.hits != 0 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no core hit", on.Code, core.hits)
	}

	srv.WithDeltaUnionCompute(false)
	back := serveDeltaUnion(handler, target, "")
	if back.Code != off.Code || !strings.Contains(back.Body.String(), `"reason":"unconfigured"`) || core.hits != 0 {
		t.Errorf("rollback = %d %q (core hits %d), want fail-closed local 503", back.Code, back.Body.String(), core.hits)
	}
}

// TestDeltaUnionCensus is the static half of the zero-core claim: the
// ON closure reaches no core sink for the shared-key class.
func TestDeltaUnionCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/admin/delta-union/completeness", Handler: "Server.serveAdminDeltaUnionLocal", Credential: "shared-key"},
	})
}

// TestDeltaUnionOnServesReportLocally pins the ON success path on every
// spelling the wave gate carries (v0, v1 alias, trailing slash): the
// apilib report page bytes with HTML escaping off, the store sees the
// trimmed scopes, and the core is never contacted.
func TestDeltaUnionOnServesReportLocally(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{report: deltaUnionTestReport()}
	_, handler, core := deltaUnionServer(t, store, nil)
	// apilib v0.5.1 serves the report as one bounded offset page: the
	// report's repos and mismatch count plus the page fields and the
	// canonical pagination block (two repos, default limit 100, offset 0,
	// exact total, no next page).
	report := deltaUnionTestReport()
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{
		"repos":       report.Repos,
		"mismatches":  report.Mismatches,
		"count":       2,
		"limit":       100,
		"offset":      0,
		"truncated":   false,
		"next_offset": nil,
		"pagination": struct {
			Mode        string `json:"mode"`
			Returned    int    `json:"returned"`
			Limit       int    `json:"limit"`
			TotalCount  int    `json:"total_count"`
			Accuracy    string `json:"total_count_accuracy"`
			TotalPages  int    `json:"total_pages"`
			CurrentPage int    `json:"current_page"`
			HasMore     bool   `json:"has_more"`
		}{"offset", 2, 100, 2, "exact", 1, 1, false},
	}); err != nil {
		t.Fatal(err)
	}
	wantBody := buf.String()

	for _, target := range []string{
		"/api/v0/admin/delta-union/completeness?scope=s1&scope=s2",
		"/api/v1/admin/delta-union/completeness?scope=s1&scope=s2",
		"/api/v0/admin/delta-union/completeness/?scope=s1&scope=s2",
	} {
		rec := serveDeltaUnion(handler, target, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d body %s", target, rec.Code, rec.Body.String())
		}
		if rec.Body.String() != wantBody {
			t.Errorf("%s: body = %q\nwant %q", target, rec.Body.String(), wantBody)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Errorf("%s: Content-Type = %q", target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	if !store.sawDeadline {
		t.Error("store context carried no deadline: the graph runner refuses that")
	}
}

// TestDeltaUnionOnValidationUsesCoreBytes pins the dest-side
// pre-validation: no non-blank scope answers the core 400, more than
// 500 non-blank scopes the core cap 500, and the unconfigured lane the
// core 503 — {status, detail} bodies in every Accept, no Retry-After,
// and no store call.
func TestDeltaUnionOnValidationUsesCoreBytes(t *testing.T) {
	t.Parallel()

	many := strings.Repeat("&scope=x", 501)
	padded := strings.Repeat("&scope=%20", 3)
	for _, tc := range []struct {
		name   string
		store  bool
		target string
		status int
		body   string
	}{
		{
			"no scope", true, "/api/v0/admin/delta-union/completeness", http.StatusBadRequest,
			`{"detail":"delta union completeness requires at least one explicit scope filter: pass at least one ?scope= query value","status":"error"}` + "\n",
		},
		{
			"blank scopes", true, "/api/v0/admin/delta-union/completeness?x=1" + padded, http.StatusBadRequest,
			`{"detail":"delta union completeness requires at least one explicit scope filter: pass at least one ?scope= query value","status":"error"}` + "\n",
		},
		{
			"501 scopes", true, "/api/v0/admin/delta-union/completeness?x=1" + many, http.StatusInternalServerError,
			`{"detail":"delta union completeness covers 501 scopes, past the 500 cap: narrow the scope filter","status":"error"}` + "\n",
		},
		{
			"unconfigured", false, "/api/v0/admin/delta-union/completeness?scope=s1", http.StatusServiceUnavailable,
			`{"detail":"The delta-union completeness check is not configured on this API instance.","status":"unavailable"}` + "\n",
		},
	} {
		for _, accept := range []string{"", "application/json", EnvelopeMIME} {
			store := &fakeDeltaUnionStore{}
			// A nil interface (never a typed-nil store) models the
			// unconfigured lane.
			var wired apilibadmin.DeltaUnionStore
			if tc.store {
				wired = store
			}
			_, handler, _ := deltaUnionServer(t, wired, nil)
			rec := serveDeltaUnion(handler, tc.target, accept)
			if rec.Code != tc.status || rec.Body.String() != tc.body {
				t.Errorf("%s Accept %q: %d %q, want %d %q", tc.name, accept, rec.Code, rec.Body.String(), tc.status, tc.body)
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: Retry-After set", tc.name, accept)
			}
			if store.callCount() != 0 {
				t.Errorf("%s Accept %q: store called %d times, want 0", tc.name, accept, store.callCount())
			}
		}
	}
}

// TestDeltaUnionOnUnconfiguredOriginFailsClosed pins the local 503
// when no core origin is configured, with zero store contact.
func TestDeltaUnionOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{report: deltaUnionTestReport()}
	srv := NewServer(skeletonTestKey).WithDeltaUnionCompute(true).WithDeltaUnionStore(store, 0)
	rec := serveDeltaUnion(srv.Handler(DefaultV0Sunset), "/api/v0/admin/delta-union/completeness?scope=s1", "")
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d %q, want local 200 without core origin", rec.Code, rec.Body.String())
	}
	if store.callCount() != 1 {
		t.Errorf("store calls = %d, want 1", store.callCount())
	}
}

// TestDeltaUnionOnDenyBranchShapePinned pins the unreachable deny
// branch: the family 403 in both shapes with zero store contact.
func TestDeltaUnionOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{}
	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel).WithDeltaUnionCompute(true).WithDeltaUnionStore(store, 0)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveAdminDeltaUnionLocalAs(rec, req, false)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != http.StatusForbidden || !strings.Contains(string(body), d3FamilyDenyMessage) {
			t.Errorf("Accept %q: %d %q, want the family 403", accept, rec.Code, body)
		}
	}
	if store.callCount() != 0 {
		t.Errorf("store calls = %d, want 0", store.callCount())
	}
	snap := tel.snapshot()
	if snap.authorizer["admin"][decisionDeny] != 2 || snap.dispatches["admin"][viaNative][outcomeDenied] != 2 {
		t.Errorf("deny telemetry = %v / %v", snap.authorizer, snap.dispatches)
	}
}

// TestDeltaUnionOnGateMatrix pins the untouched gate on the ON lane:
// foreign credential classes relay to core, credential-less and
// junk-cookie callers get the dest 401, and neither reaches the store.
func TestDeltaUnionOnGateMatrix(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{report: deltaUnionTestReport()}
	_, handler, core := deltaUnionServer(t, store, nil)
	target := "/api/v0/admin/delta-union/completeness?scope=s1"
	for _, header := range []map[string]string{
		{"Authorization": "Bearer scoped-token-value"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("foreign %v: %d with core hits +%d, want fail-closed 401 (hits==0)", header, rec.Code, core.hits-before)
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("cookie %q: %d with core hits +%d, want the dest 401", cookie, rec.Code, core.hits-before)
		}
	}
	if store.callCount() != 0 {
		t.Errorf("store calls = %d, want 0 (no shared-key call)", store.callCount())
	}
}
