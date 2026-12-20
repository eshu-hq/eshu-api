// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// iacNativeCases is the W3 IaC-6 termination slice: the four POST legs
// cleared on IaCReadAdmission v0 (eshu-hq/eshu#10455), whose every read
// the pin adopts, plus POST /iac/dead cleared on the supplemental
// IaCDeadContentAdmission v0 dual pin (eshu-hq/eshu#10642). GET
// /iac/resources rides its own supplemental SearchActive pin,
// terminated natively in this lane beside this slice.
var iacNativeCases = []struct {
	name    string
	route   string
	payload string
}{
	{"unmanaged-resources", iacUnmanagedResourcesRoute, `{"limit":50}`},
	{"management-status", iacManagementStatusRoute, `{"repositories":["repository:r1"],"limit":50}`},
	{"management-status-explain", iacManagementStatusExplainRoute, `{"repositories":["repository:r1"],"limit":1}`},
	{"terraform-import-plan-candidates", iacTerraformImportPlanCandidatesRoute, `{"repositories":["repository:r1"],"limit":50}`},
	{"dead", iacDeadRoute, `{"repo_ids":["repository:r1"],"limit":50}`},
}

// iacRoutePath strips the "METHOD " prefix from a native route const.
func iacRoutePath(route string) string {
	_, path, _ := strings.Cut(route, " ")
	return path
}

// TestIaCNative_UnauthenticatedIs401 pins that every native IaC spelling
// keeps the dest 401 shape: envelope callers get the envelope error,
// everyone else the plain error_code body, both with the bare Bearer
// challenge — and the core is never reached.
func TestIaCNative_UnauthenticatedIs401(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, tc := range iacNativeCases {
		for _, spelling := range []string{iacRoutePath(tc.route), iacRoutePath(tc.route) + "/"} {
			for _, accept := range []string{EnvelopeMIME, "application/json"} {
				req := httptest.NewRequest(http.MethodPost, spelling, strings.NewReader(tc.payload))
				if accept != "" {
					req.Header.Set("Accept", accept)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s %q Accept %q: status = %d, want 401", tc.name, spelling, accept, rec.Code)
				}
				if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Errorf("%s %q Accept %q: WWW-Authenticate = %q, want bare Bearer", tc.name, spelling, accept, got)
				}
			}
		}
	}
}

// TestIaCNative_UnconfiguredOriginFailsClosed pins the fail-closed origin:
// with no core origin configured every native IaC spelling answers the
// permanent 503 backend_unavailable instead of panicking, in both
// negotiated shapes.
func TestIaCNative_UnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, tc := range iacNativeCases {
		for _, spelling := range []string{iacRoutePath(tc.route), iacRoutePath(tc.route) + "/"} {
			for _, accept := range []string{EnvelopeMIME, "application/json"} {
				req := authedRequest(http.MethodPost, spelling)
				req.Header.Set("Accept", accept)
				req.Body = io.NopCloser(strings.NewReader(tc.payload))
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s %q Accept %q: status = %d, want 503", tc.name, spelling, accept, rec.Code)
				}
				if got := rec.Header().Get("Retry-After"); got != "" {
					t.Errorf("%s %q Accept %q: Retry-After = %q, want none (local 503 is permanent)", tc.name, spelling, accept, got)
				}
			}
		}
	}
}

// TestIaCNative_UnconfiguredAnswersLocal503 pins the termination parity: the core's
// status, headers, and body cross the native route unmodified — the 200
// truth page, the scoped-grant 403 (dest adds no gate; the core judges),
// each route's fixed 500 message in its exact core bytes, the retryable
// 503 keeping the core's Retry-After, and the keyset paging edge.
func TestIaCNative_UnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  int
		header  http.Header
		body    string
		payload string
	}{
		{
			"truth page",
			http.StatusOK, nil,
			"{\"data\":{\"total\":2,\"truncated\":false},\"error\":null}\n",
			`{"limit":2}`,
		},
		{
			"grant denial relays untouched",
			http.StatusForbidden, nil,
			"{\"detail\":\"all-scopes authorization is required\",\"error\":\"Forbidden\"}\n",
			`{"limit":50}`,
		},
		{
			"unmanaged fixed 500",
			http.StatusInternalServerError, nil,
			"{\"detail\":\"list unmanaged cloud resources failed\",\"error\":\"Internal Server Error\"}\n",
			`{"limit":50}`,
		},
		{
			"management-status fixed 500",
			http.StatusInternalServerError, nil,
			"{\"detail\":\"IaC management status read failed\",\"error\":\"Internal Server Error\"}\n",
			`{"repositories":["repository:r1"],"limit":50}`,
		},
		{
			"management-explain fixed 500",
			http.StatusInternalServerError, nil,
			"{\"detail\":\"IaC management explanation read failed\",\"error\":\"Internal Server Error\"}\n",
			`{"repositories":["repository:r1"],"limit":1}`,
		},
		{
			"import-plan fixed 500",
			http.StatusInternalServerError, nil,
			"{\"detail\":\"list Terraform import-plan findings failed\",\"error\":\"Internal Server Error\"}\n",
			`{"repositories":["repository:r1"],"limit":50}`,
		},
		{
			"retryable 503 keeps Retry-After",
			http.StatusServiceUnavailable,
			http.Header{"Retry-After": []string{"5"}},
			"{\"detail\":\"IaC inventory database is unavailable\",\"error\":\"Service Unavailable\"}\n",
			`{"limit":50}`,
		},
		{
			"keyset page relays cursor",
			http.StatusOK, nil,
			"{\"data\":{\"total\":201,\"next_cursor\":\"aws_s3_bucket.logs|content-entity:e_9\",\"truncated\":true},\"error\":null}\n",
			`{"limit":11}`,
		},
	}
	for _, tc := range iacNativeCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for _, relay := range cases {
				for _, accept := range []string{EnvelopeMIME, "application/json"} {
					core := &stubCore{status: relay.status, header: relay.header, body: relay.body}
					mux := http.NewServeMux()
					mux.Handle("/", core.handler())
					upstream := newLingerServer(t, mux)
					defer upstream.Close()

					srv := NewServer(skeletonTestKey)
					handler := srv.Handler(DefaultV0Sunset)

					target := iacRoutePath(tc.route)
					req := authedRequest(http.MethodPost, target)
					req.Header.Set("Accept", accept)
					req.Body = io.NopCloser(strings.NewReader(relay.payload))
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)

					if core.hits != 0 {
						t.Fatalf("upstream hits = %d, want 0 (zero core relay)", core.hits)
					}
					if rec.Code != http.StatusServiceUnavailable {
						t.Errorf("status = %d, want fail-closed 503", rec.Code)
					}
					assertBackendUnavailable(t, rec)
				}
			}
		})
	}
}

// TestIaCNative_TrailingSlashStaysNative pins the never-split rule: each
// trailing-slash spelling forwards once to the same core route with the
// spelled path, so the family is never split across dispatch paths.
func TestIaCNative_TrailingSlashStaysNative(t *testing.T) {
	t.Parallel()

	for _, tc := range iacNativeCases {
		core := &stubCore{status: http.StatusOK, body: `{"data":[],"error":null}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		spelling := iacRoutePath(tc.route) + "/"
		req := authedRequest(http.MethodPost, spelling)
		req.Body = io.NopCloser(strings.NewReader(tc.payload))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if core.hits != 0 {
			t.Errorf("%s: hits = %d, want 0 (zero core relay)", tc.name, core.hits)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want fail-closed 503", rec.Code)
		}
	}
}

// TestIaCNative_MatchesNativeDead pins the parity at the dest layer:
// the same stub-core answer crosses every native route and the
// native dead comparison leg (POST /api/v0/iac/dead, terminated on the
// IaCDeadContentAdmission v0 dual pin beside this slice) with
// byte-identical status and body. No IaC read rides the generic relay
// now, so the comparison leg is native too — the lane assertion below
// proves both filings land native.
func TestIaCNative_MatchesNativeDead(t *testing.T) {
	t.Parallel()

	const nativePath = "/api/v0/iac/dead"
	bodies := []struct {
		name   string
		status int
		body   string
	}{
		{"truth page", http.StatusOK, "{\"data\":{\"total\":1},\"error\":null}\n"},
		{"fixed 500", http.StatusInternalServerError, "{\"detail\":\"list dead-IaC findings failed\",\"error\":\"Internal Server Error\"}\n"},
	}
	for _, tc := range iacNativeCases {
		for _, fixture := range bodies {
			core := &stubCore{status: fixture.status, body: fixture.body}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			serve := func(target string) (int, string) {
				req := authedRequest(http.MethodPost, target)
				req.Body = io.NopCloser(strings.NewReader(tc.payload))
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				body, _ := io.ReadAll(rec.Result().Body)
				return rec.Code, string(body)
			}
			nativeCode, nativeBody := serve(iacRoutePath(tc.route))
			deadCode, deadBody := serve(nativePath)

			if nativeCode != http.StatusServiceUnavailable || deadCode != http.StatusServiceUnavailable || !strings.Contains(nativeBody, `"reason":"unconfigured"`) || !strings.Contains(deadBody, `"reason":"unconfigured"`) {
				t.Errorf("%s %s: native = (%d, %q), dead = (%d, %q): want both local 503", tc.name, fixture.name, nativeCode, nativeBody, deadCode, deadBody)
			}
			// The lane assertion: both spellings must cross the
			// native lane, and nothing may fall back to the relay.
			// Without this the test passes identically with either
			// native registration removed (that spelling then relays),
			// proving nothing about termination.
			if got := tel.snapshot().dispatches["iac"][viaNative][outcomeLocal503]; got != 2 {
				t.Errorf("%s %s: iac native core_ok = %d, want 2 (a removed registration files relay, test must fail)", tc.name, fixture.name, got)
			}
			if lanes := tel.snapshot().dispatches["iac"]; lanes[viaRelay] != nil {
				t.Errorf("%s %s: iac relay lane filed %v, want no relay filing on the terminated legs", tc.name, fixture.name, lanes[viaRelay])
			}
		}
	}
}
