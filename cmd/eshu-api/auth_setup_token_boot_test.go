// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// openSetupBootStore reports setup as still needed, so the setup-state
// lane derives claim_mode from the boot-wired token flag.
type openSetupBootStore struct{}

func (openSetupBootStore) ListLoginProviders(context.Context, string) ([]coreserve.AuthProviderItem, error) {
	return []coreserve.AuthProviderItem{}, nil
}

func (openSetupBootStore) SetupNeeded(context.Context) (bool, error) { return true, nil }

// TestAuthComputeBootWiresSetupToken pins the boot read of
// ESHU_SETUP_TOKEN (core #12776): with the compute flag on, a valid token
// makes an open setup-state answer claim_mode=setup_token, no token keeps
// generated_credential, and a short token refuses the boot as core does.
func TestAuthComputeBootWiresSetupToken(t *testing.T) {
	for _, tc := range []struct {
		name  string
		token string
		want  string
	}{
		{"token", strings.Repeat("t", 32), "setup_token"},
		{"no token", "", "generated_credential"},
	} {
		env := map[string]string{api.AuthComputeEnvVar: "true"}
		if tc.token != "" {
			env[api.SetupTokenEnvVar] = tc.token
		}
		srv, _, _, err := g2Apply(t, env, nil)
		if err != nil {
			t.Fatalf("%s: applyAuthComputeWith() = %v", tc.name, err)
		}
		srv.WithAuthProviderStore(openSetupBootStore{})
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
		var body struct {
			ClaimMode string `json:"claim_mode"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.ClaimMode != tc.want {
			t.Fatalf("%s: setup-state = %d %q, want 200 claim_mode=%s", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if _, _, _, err := g2Apply(t, map[string]string{
		api.AuthComputeEnvVar: "true",
		api.SetupTokenEnvVar:  "too-short",
	}, nil); err == nil || strings.Contains(err.Error(), "too-short") {
		t.Fatalf("short token boot = %v, want a refusal that does not echo the token", err)
	}
}
