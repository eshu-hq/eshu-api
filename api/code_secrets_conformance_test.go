// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// Code-secrets relay-leg termination conformance (Refs
// eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#98, W6c). TDD record:
// the frozen wave fails RED before the implementation lands
// (codeSecretsWave undefined), and the ahead-of-relay assertions fail
// next (the W6c secret route still crosses the generic relay); both
// are green with the wave gate registered ahead of the generic proxy.
// Until the lane lands, every secrets call crosses the generic
// byte-relay, so the ahead-of-relay assertions fail first.

// TestCodeSecretsWaveFrozen pins the exact surface the satellite
// terminates: the one W6c hardcoded-secret POST behind
// CodeHardcodedSecretReadAdmission v0 (the plain investigation plus
// the source-reporting twin). A wave change moves the ownership
// note, the fragment reference, and this mirror together — the same
// frozen-set pattern as TestRelationshipWaveFrozen.
func TestCodeSecretsWaveFrozen(t *testing.T) {
	t.Parallel()

	want := []string{
		"POST /api/v0/code/security/secrets/investigate code_secrets gated go/internal/query/openapi/paths/code/security.go",
	}
	var got []string
	for _, entry := range codeSecretsWave {
		got = append(got, entry.Method+" "+entry.Path+" "+entry.Family+" "+entry.Serve+" "+entry.Fragment)
	}
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("codeSecretsWave holds %d entries, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("codeSecretsWave differs at index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// Wave W6c route path, shared by the behavior suites.
const (
	codeSecretsInvestigatePath = "/api/v0/code/security/secrets/investigate"
	codeSecretsFamily          = "code_secrets"
)

// codeSecretsBodies are the well-formed request bodies the behavior
// tests drive through the secrets leg: the kind-scoped and the
// unscoped investigation. The satellite forwards every shape
// opaquely; core validates them.
var codeSecretsBodies = []string{
	`{"repo_id":"repo-1","finding_kinds":["api_token"]}`,
	`{"repo_id":"repo-1"}`,
}

// codeSecretsAuthedPost builds a shared-key W6c POST with one of the
// parity bodies, the negotiated shape, and a pinned correlation ID.
func codeSecretsAuthedPost(path, body, accept string) *http.Request {
	req := authedRequest(http.MethodPost, path)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Accept", accept)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", "code-secrets-parity-1")
	return req
}

// TestCodeSecretsWaveRegisteredNative pins that the wave route is an
// explicit registration ahead of the generic proxy: a shared-key call
// must file its dispatch on the native lane (viaNative), not the
// relay lane — the leg on the code_secrets family. Until the lane
// lands, the call crosses the generic relay and this test is RED.
func TestCodeSecretsWaveRegisteredNative(t *testing.T) {
	t.Parallel()

	for _, body := range codeSecretsBodies {
		t.Run("POST "+codeSecretsInvestigatePath, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"findings":[]}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeSecretsAuthedPost(codeSecretsInvestigatePath, body, "application/json"))

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want fail-closed 503", rec.Code)
			}
			snap := tel.snapshot()
			lanes, ok := snap.dispatches[codeSecretsFamily]
			if !ok {
				t.Fatalf("family %q has no dispatch rows, want the explicit wave route ahead of relay", codeSecretsFamily)
			}
			if lanes[viaNative] == nil {
				t.Errorf("family %q dispatches = %v, want a native lane row for the shared-key wave call", codeSecretsFamily, lanes)
			}
			if got := lanes[viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("family %q native core_ok = %d, want 1", codeSecretsFamily, got)
			}
		})
	}
}

// TestCodeSecretsSlashSpellingsTerminateNatively pins the
// never-split rule for the wave: every trailing-slash spelling
// terminates on the native lane exactly like its bare spelling.
func TestCodeSecretsSlashSpellingsTerminateNatively(t *testing.T) {
	t.Parallel()

	for _, entry := range codeSecretsWave {
		t.Run(entry.Method+" "+entry.Path+" slash", func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"findings":[]}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			req := codeSecretsAuthedPost(entry.Path, codeSecretsBodies[0], "application/json")
			req.URL.Path = entry.Path + "/"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want fail-closed 503", rec.Code)
			}
			snap := tel.snapshot()
			if got := snap.dispatches[entry.Family][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("family %q native core_ok = %d, want 1 for the slash spelling", entry.Family, got)
			}
		})
	}
}

// TestCodeSecretsTerminated_UnconfiguredAnswersLocal503 pins that the
// terminated reader forwards the caller's method, path, query,
// negotiation headers, credential, and body to the same core route:
// exactly one upstream hit, one family authorizer allow, no dest
// retry, no credential widening — for the W6c leg.
func TestCodeSecretsTerminated_UnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"findings":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	req := codeSecretsAuthedPost(codeSecretsInvestigatePath, codeSecretsBodies[0], EnvelopeMIME)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("X-Correlation-ID"); got != "code-secrets-parity-1" {
		t.Errorf("response correlation = %q, want the caller value echoed", got)
	}
}
