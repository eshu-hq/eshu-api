// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// g6dBase is the provider-config route prefix.
const g6dBase = "/api/v0/auth/admin/provider-configs/"

// g6dTestPath and g6dEnablePath are the two G6d routes on one config.
func g6dTestPath(id string) string   { return g6dBase + id + "/test-connection" }
func g6dEnablePath(id string) string { return g6dBase + id + "/enable" }

// g6dRoutes are the two routes the credential matrix drives, on g6dOIDC:
// test-connection first (it changes no row), then enable (the matrix's
// last credential, the t-active admin, flips the config active).
func g6dRoutes() []string {
	return []string{g6dTestPath(g6dOIDC), g6dEnablePath(g6dOIDC)}
}

// g6dEdgeCase is one probe beyond the credential matrix, with the status
// it must answer on both sides and, for a test-connection, the ok flag.
type g6dEdgeCase struct {
	name   string
	c      g4Case
	status int
	ok     string
}

// g6dEdgeCases are the library's own probe outcomes across every provider
// kind and refusal: an OIDC config without redirect_url (probe passes,
// enable 400 on login readiness), an issuer on the closed port (probe
// fails, enable 400), a SAML metadata_url config (fetched; enable 400, no
// inline metadata for login), a SAML inline-metadata config (no fetch;
// enable 200), a GitHub config (the mock API root; enable 200),
// cross-tenant targets both ways (no active secret / test did not pass),
// an unknown id, G3's seeded revision-less config, and a repeat enable of
// an active config (200).
func g6dEdgeCases() []g6dEdgeCase {
	other := csrfCookie(g3CookieOther, "csrf-"+g3CookieOther)
	post := func(path string, apply func(*http.Request)) g4Case {
		return g6bCase(path, `{}`, g4Case{apply: apply})
	}
	return []g6dEdgeCase{
		{"test_noredirect", post(g6dTestPath(g6dNoRedirect), g6dAdmin), http.StatusOK, "true"},
		{"enable_noredirect", post(g6dEnablePath(g6dNoRedirect), g6dAdmin), http.StatusBadRequest, ""},
		{"test_issuer_down", post(g6dTestPath(g6dDown), g6dAdmin), http.StatusOK, "false"},
		{"enable_issuer_down", post(g6dEnablePath(g6dDown), g6dAdmin), http.StatusBadRequest, ""},
		{"test_saml_url", post(g6dTestPath(g6dSAMLURL), g6dAdmin), http.StatusOK, "true"},
		{"enable_saml_url", post(g6dEnablePath(g6dSAMLURL), g6dAdmin), http.StatusBadRequest, ""},
		{"test_saml_inline", post(g6dTestPath(g6dSAMLInline), g6dAdmin), http.StatusOK, "true"},
		{"enable_saml_inline", post(g6dEnablePath(g6dSAMLInline), g6dAdmin), http.StatusOK, ""},
		{"test_github", post(g6dTestPath(g6dGitHub), g6dAdmin), http.StatusOK, "true"},
		{"enable_github", post(g6dEnablePath(g6dGitHub), g6dAdmin), http.StatusOK, ""},
		{"test_xtn_by_active", post(g6dTestPath("pc-xtn"), g6dAdmin), http.StatusOK, "false"},
		{"enable_xtn_by_active", post(g6dEnablePath("pc-xtn"), g6dAdmin), http.StatusBadRequest, ""},
		{"test_active_by_xtn", post(g6dTestPath(g6dOIDC), other), http.StatusOK, "false"},
		{"enable_active_by_xtn", post(g6dEnablePath(g6dRace), other), http.StatusBadRequest, ""},
		{"test_unknown", post(g6dTestPath("pc-g6d-none"), g6dAdmin), http.StatusOK, "false"},
		{"test_revisionless", post(g6dTestPath("pc-act"), g6dAdmin), http.StatusOK, "false"},
		{"enable_again", post(g6dEnablePath(g6dOIDC), g6dAdmin), http.StatusOK, ""},
	}
}

// g6dProbeResult is the decoded test-connection answer.
type g6dProbeResult struct {
	ProviderConfigID string `json:"provider_config_id"`
	OK               bool   `json:"ok"`
	Detail           string `json:"detail"`
}

// g6dProbe runs test-connection on id through h as the t-active admin and
// requires a 200 answer.
func g6dProbe(t *testing.T, h http.Handler, id string) g6dProbeResult {
	t.Helper()
	rec := g4Raw(h, g6bCase(g6dTestPath(id), `{}`, g4Case{apply: g6dAdmin}))
	var out g6dProbeResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("test-connection %s = %d (decode err %v), want 200", id, rec.Code, err)
	}
	return out
}

// g6dEnable runs enable on id through h as the t-active admin.
func g6dEnable(h http.Handler, id string) *httptest.ResponseRecorder {
	return g4Raw(h, g6bCase(g6dEnablePath(id), `{}`, g4Case{apply: g6dAdmin}))
}

// g6dOKFlag is the test-connection ok flag of a 200 body, or "" when the
// body is not a probe answer.
func g6dOKFlag(body string) string {
	var out struct {
		OK *bool `json:"ok"`
	}
	if json.Unmarshal([]byte(body), &out) != nil || out.OK == nil {
		return ""
	}
	if *out.OK {
		return "true"
	}
	return "false"
}
