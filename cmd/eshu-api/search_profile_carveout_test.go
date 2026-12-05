// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

func TestSearchGateGetenvAllowlistsOnlyLocalEmbedder(t *testing.T) {
	t.Parallel()

	hostVars := map[string]string{
		searchEmbedderEnv:                          "auto_hash",
		searchProviderProfiles:                     `[{"id":"ext","base_url":"https://evil.invalid"}]`,
		"ESHU_SEMANTIC_SEARCH_PROVIDER_PROFILE_ID": "ext",
		"ESHU_SEMANTIC_SOURCE_POLICY_ALLOWED":      "all",
		"ESHU_QUERY_PROFILE":                       "production",
		"ESHU_API_KEY":                             "top-secret",
		"ESHU_API_SEARCH_READ_DSN":                 "postgres://u:pw@h/db",
	}
	gated := searchGateGetenv(func(k string) string { return hostVars[k] })

	if got := gated(searchEmbedderEnv); got != "auto_hash" {
		t.Fatalf("gated(%s) = %q; want auto_hash", searchEmbedderEnv, got)
	}
	for _, hidden := range []string{
		searchProviderProfiles,
		"ESHU_SEMANTIC_SEARCH_PROVIDER_PROFILE_ID",
		"ESHU_SEMANTIC_SOURCE_POLICY_ALLOWED",
		"ESHU_QUERY_PROFILE",
		"ESHU_API_KEY",
		"ESHU_API_SEARCH_READ_DSN",
	} {
		if got := gated(hidden); got != "" {
			t.Fatalf("gated(%s) = %q; must be withheld", hidden, got)
		}
	}
	if got := searchGateGetenv(nil)(searchEmbedderEnv); got != "" {
		t.Fatalf("nil getenv returned %q", got)
	}
}

func TestBuildSearchMuxCarveoutAndAutoHashWithProfilesWithheld(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))

	// With auto_hash + ESHU_SEMANTIC_PROVIDER_PROFILES_JSON pointing at an
	// unreachable URL, buildSearchMux withholds provider profiles from coreserve
	// so coreserve selects local_hash with zero external HTTP calls and still
	// enforces the shared key with no identity resolver.
	mux, err := buildSearchMux(func(k string) string {
		switch k {
		case searchEmbedderEnv:
			return "auto_hash"
		case searchProviderProfiles:
			return `[{"id":"remote","base_url":"http://127.0.0.1:1/unreachable"}]`
		default:
			return ""
		}
	}, "shared-secret", pool, nil, log)
	if err != nil {
		t.Fatalf("buildSearchMux: %v", err)
	}

	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q","mode":"semantic"}`))
	recUnauth := httptest.NewRecorder()
	mux.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("mux unauthenticated status = %d; want 401", recUnauth.Code)
	}

	reqWrong := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q","mode":"semantic"}`))
	reqWrong.Header.Set("Authorization", "Bearer wrong")
	recWrong := httptest.NewRecorder()
	mux.ServeHTTP(recWrong, reqWrong)
	if recWrong.Code != http.StatusUnauthorized {
		t.Fatalf("mux wrong shared key status = %d; want 401", recWrong.Code)
	}

	reqOK := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q","mode":"semantic"}`))
	reqOK.Header.Set("Authorization", "Bearer shared-secret")
	recOK := httptest.NewRecorder()
	mux.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusBadRequest || !strings.Contains(recOK.Body.String(), `"invalid_argument"`) {
		t.Fatalf("mux valid shared key semantic validation = %d (%s); want 400 invalid_argument past auth gate", recOK.Code, recOK.Body.String())
	}

	// Verify production query profile constant matches api contract.
	if string(searchProductionProfile) != api.DefaultV0Sunset && string(searchProductionProfile) != "production" {
		t.Fatalf("searchProductionProfile = %q", searchProductionProfile)
	}
}
