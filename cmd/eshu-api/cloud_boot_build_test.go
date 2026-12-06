// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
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
		for _, flagVal := range []string{"1", "true"} {
			t.Run(string(tc.lane)+"="+flagVal, func(t *testing.T) {
				core := screamingCore(t)
				defer core.Close()
				clearCloudBinaryEnv(t)
				t.Setenv(api.WaveComputeEnvVar(tc.lane), flagVal)

				handler, err := testHandler(t, newServer(core.URL, "key", nil))
				if err != nil {
					t.Fatalf("build() error = %v", err)
				}

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s=%s shared-key = %d %q, want fail-closed 503",
						api.WaveComputeEnvVar(tc.lane), flagVal, rec.Code, rec.Body.String())
				}
				if ra := rec.Header().Get("Retry-After"); ra != "" {
					t.Errorf("%s=%s Retry-After = %q, want empty on unconfigured 503",
						api.WaveComputeEnvVar(tc.lane), flagVal, ra)
				}

				unauthRec := httptest.NewRecorder()
				handler.ServeHTTP(unauthRec, waveBootReq(tc.method, tc.path, tc.body, ""))
				if unauthRec.Code != http.StatusUnauthorized {
					t.Fatalf("%s=%s keyless = %d, want 401", api.WaveComputeEnvVar(tc.lane), flagVal, unauthRec.Code)
				}

				var foreignHits atomic.Int64
				relayCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					foreignHits.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, `{"relayed":true}`)
				}))
				defer relayCore.Close()
				relayH, err := testHandler(t, newServer(relayCore.URL, "key", nil))
				if err != nil {
					t.Fatalf("build(relayCore) error = %v", err)
				}
				foreignRec := httptest.NewRecorder()
				relayH.ServeHTTP(foreignRec, waveBootReq(tc.method, tc.path, tc.body, "Bearer foreign-scoped-token"))
				if foreignRec.Code != http.StatusOK || foreignRec.Body.String() != `{"relayed":true}` || foreignHits.Load() != 1 {
					t.Fatalf("%s=%s foreign bearer = %d %q hits=%d, want 200 core relay",
						api.WaveComputeEnvVar(tc.lane), flagVal, foreignRec.Code, foreignRec.Body.String(), foreignHits.Load())
				}
			})
		}
	}

	t.Run("all_off_forwards_byte_for_byte_to_core", func(t *testing.T) {
		clearCloudBinaryEnv(t)
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Cloud-Core", "yes")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"core_path":"`+r.URL.Path+`"}`)
		}))
		defer core.Close()

		handler, err := testHandler(t, newServer(core.URL, "key", nil))
		if err != nil {
			t.Fatalf("build() OFF error = %v", err)
		}
		for _, tc := range cloudBinaryRouteCases {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
			wantBody := `{"core_path":"` + tc.path + `"}`
			if rec.Code != http.StatusAccepted || rec.Body.String() != wantBody || rec.Header().Get("X-Cloud-Core") != "yes" {
				t.Fatalf("OFF %s %s = %d %q hdr=%q, want 202 %q",
					tc.method, tc.path, rec.Code, rec.Body.String(), rec.Header().Get("X-Cloud-Core"), wantBody)
			}
		}
		if coreHits.Load() != int64(len(cloudBinaryRouteCases)) {
			t.Fatalf("OFF coreHits = %d, want %d", coreHits.Load(), len(cloudBinaryRouteCases))
		}
	})

	t.Run("invalid_query_profile_refuses_binary_build", func(t *testing.T) {
		clearCloudBinaryEnv(t)
		t.Setenv(api.CloudInventoryComputeEnvVar, "1")
		t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
		if _, err := newServer("https://core:8443", "key", nil).build(); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("build() error = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
		}
	})
}

func TestCloudWireNilGetenvDefaultsToProcessEnv(t *testing.T) {
	clearCloudBinaryEnv(t)
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
	_, _, err := wireCloudInventoryWaveLane(waveLaneBootDeps{APIKey: "key"})
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("wireCloudInventoryWaveLane(nil Getenv) err = %v, want %s refusal via os.Getenv", err, g2PureQueryProfileEnv)
	}
}
