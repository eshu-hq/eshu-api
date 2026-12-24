// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/cloudread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type cloudBinaryRouteCase struct {
	lane   api.WaveComputeLane
	method string
	path   string
	body   string
}

var cloudBinaryRouteCases = []cloudBinaryRouteCase{
	{api.WaveLaneCloudInventory, http.MethodGet, "/api/v0/cloud/inventory", ""},
	{api.WaveLaneCloudResources, http.MethodGet, "/api/v0/cloud/resources", ""},
	{api.WaveLaneCloudSSMHostInventory, http.MethodGet, "/api/v0/cloud/ssm-host-inventory", ""},
	{api.WaveLaneCloudRuntimeDrift, http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`},
}

func clearCloudBinaryEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ESHU_API_ADMIN_READ_DSN",
		"ESHU_API_AUTH_READ_DSN",
		g2PureQueryProfileEnv,
		cloudread.DSNEnv,
		cloudread.MaxConnsEnv,
		graphread.EnvURI,
		graphread.EnvUsername,
		graphread.EnvPassword,
	} {
		t.Setenv(k, "")
	}
}

func TestCloudBinaryBuildOutcome(t *testing.T) {
	for _, tc := range cloudBinaryRouteCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			clearCloudBinaryEnv(t)

			handler, err := testHandler(t, newServer("key", nil))
			if err != nil {
				t.Fatalf("build() error = %v", err)
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("%s shared-key = %d %q, want fail-closed 503",
					tc.lane, rec.Code, rec.Body.String())
			}
			if ra := rec.Header().Get("Retry-After"); ra != "" {
				t.Errorf("%s Retry-After = %q, want empty on unconfigured 503", tc.lane, ra)
			}

			unauthRec := httptest.NewRecorder()
			handler.ServeHTTP(unauthRec, waveBootReq(tc.method, tc.path, tc.body, ""))
			if unauthRec.Code != http.StatusUnauthorized {
				t.Fatalf("%s keyless = %d, want 401", tc.lane, unauthRec.Code)
			}

			foreignRec := httptest.NewRecorder()
			handler.ServeHTTP(foreignRec, waveBootReq(tc.method, tc.path, tc.body, "Bearer foreign-scoped-token"))
			if foreignRec.Code != http.StatusUnauthorized {
				t.Fatalf("%s foreign bearer = %d %q, want fail-closed 401",
					tc.lane, foreignRec.Code, foreignRec.Body.String())
			}
		})
	}

	t.Run("invalid_query_profile_refuses_binary_build", func(t *testing.T) {
		clearCloudBinaryEnv(t)
		t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
		if _, err := newServer("key", nil).build(); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("build() error = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
		}
	})
}

func TestCloudWireNilGetenvDefaultsToProcessEnv(t *testing.T) {
	clearCloudBinaryEnv(t)
	t.Setenv(cloudread.DSNEnv, "postgres://cloud:pw@127.0.0.1:5432/eshu")
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
	_, _, err := wireCloudInventoryWaveLane(waveLaneBootDeps{APIKey: "key"})
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("wireCloudInventoryWaveLane(nil Getenv) err = %v, want %s refusal via os.Getenv", err, g2PureQueryProfileEnv)
	}
}
