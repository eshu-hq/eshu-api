// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func seedComponentHomeFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	type testActivation struct {
		InstanceID    string    `json:"instance_id"`
		Mode          string    `json:"mode"`
		ClaimsEnabled bool      `json:"claims_enabled"`
		ConfigPath    string    `json:"config_path,omitempty"`
		EnabledAt     time.Time `json:"enabled_at"`
	}
	type testInstalled struct {
		ID             string           `json:"id"`
		Name           string           `json:"name"`
		Publisher      string           `json:"publisher"`
		Version        string           `json:"version"`
		ManifestPath   string           `json:"manifest_path"`
		ManifestDigest string           `json:"manifest_digest"`
		Verified       bool             `json:"verified"`
		TrustMode      string           `json:"trust_mode"`
		InstalledAt    time.Time        `json:"installed_at"`
		Activations    []testActivation `json:"activations,omitempty"`
	}
	type testRegistry struct {
		Components []testInstalled `json:"components"`
	}

	writePkg := func(id, name, version string, active bool) testInstalled {
		manifest := strings.NewReplacer(
			"COMPONENT_ID", id,
			"COMPONENT_NAME", name,
			"COMPONENT_VERSION", version,
		).Replace(`apiVersion: eshu.dev/v1alpha1
kind: ComponentPackage
metadata:
  id: COMPONENT_ID
  name: COMPONENT_NAME
  publisher: eshu-hq
  version: COMPONENT_VERSION
spec:
  compatibleCore: ">=0.0.1"
  componentType: collector
  collectorKinds:
    - scorecard
  runtime:
    sdkProtocol: collector-sdk/v1alpha1
    adapter: process
  artifacts:
    - platform: linux/amd64
      image: ghcr.io/eshu-hq/scorecard@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  emittedFacts:
    - kind: COMPONENT_ID.observation
      schemaVersions:
        - 1.0.0
      sourceConfidence:
        - reported
  consumerContracts:
    reducer:
      phases:
        - source_evidence_only:no_graph_truth
`)
		pkgDir := filepath.Join(home, "packages", id, version)
		if err := os.MkdirAll(pkgDir, 0o750); err != nil {
			t.Fatalf("MkdirAll(%s): %v", pkgDir, err)
		}
		manifestPath := filepath.Join(pkgDir, "manifest.yaml")
		if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", manifestPath, err)
		}
		sum := sha256.Sum256([]byte(manifest))
		row := testInstalled{
			ID:             id,
			Name:           name,
			Publisher:      "eshu-hq",
			Version:        version,
			ManifestPath:   manifestPath,
			ManifestDigest: hex.EncodeToString(sum[:]),
			Verified:       true,
			TrustMode:      "allowlist",
			InstalledAt:    time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		}
		if active {
			row.Activations = []testActivation{{
				InstanceID:    "primary",
				Mode:          "scheduled",
				ClaimsEnabled: true,
				ConfigPath:    filepath.Join(home, "private", "alpha.yaml"),
				EnabledAt:     time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC),
			}}
		}
		return row
	}

	reg := testRegistry{
		Components: []testInstalled{
			writePkg("dev.eshu.collector.alpha", "Alpha collector", "0.1.0", true),
			writePkg("dev.eshu.collector.beta", "Beta collector", "0.2.0", false),
		},
	}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatalf("json.Marshal(registry): %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "registry.json"), raw, 0o600); err != nil {
		t.Fatalf("WriteFile(registry.json): %v", err)
	}
	return home
}

func newRefCompextMux(t *testing.T, componentHome string) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		ComponentHome:             componentHome,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux(home=%q): %v", componentHome, err)
	}
	return mux
}

func TestComponentExtensionsDifferentialParity(t *testing.T) {
	t.Parallel()

	emptyHome := t.TempDir()
	populatedHome := seedComponentHomeFixture(t)

	type parityCase struct {
		name           string
		path           string
		refPath        string
		accept         string
		wantStatus     int
		wantSubstrings []string
	}

	modes := []struct {
		name  string
		home  string
		cases []parityCase
	}{
		{
			name: "unset_component_home",
			home: "",
			cases: []parityCase{
				{"list plain 503", compextListPath, compextListPath, "application/json", http.StatusServiceUnavailable, []string{"component extension registry is unavailable"}},
				{"list envelope 503", compextListPath, compextListPath, EnvelopeMIME, http.StatusServiceUnavailable, []string{"component_registry_unavailable", `"error":`}},
				{"diag plain 503", compextDiagPath, compextDiagPath, "application/json", http.StatusServiceUnavailable, []string{"component extension registry is unavailable"}},
				{"diag envelope 503", compextDiagPath, compextDiagPath, EnvelopeMIME, http.StatusServiceUnavailable, []string{"component_registry_unavailable", `"error":`}},
			},
		},
		{
			name: "empty_component_home",
			home: emptyHome,
			cases: []parityCase{
				{"list plain 200 empty", compextListPath, compextListPath, "application/json", http.StatusOK, []string{`"count":0`, `"total_count":0`, `"component_home_configured":true`}},
				{"list envelope 200 empty", compextListPath, compextListPath, EnvelopeMIME, http.StatusOK, []string{`"count":0`, `"data":`}},
				{"diag plain 404", compextDiagPath, compextDiagPath, "application/json", http.StatusNotFound, []string{"component extension is not installed"}},
				{"diag envelope 404", compextDiagPath, compextDiagPath, EnvelopeMIME, http.StatusNotFound, []string{"component extension is not installed"}},
			},
		},
		{
			name: "populated_component_home",
			home: populatedHome,
			cases: []parityCase{
				{"list plain 200", compextListPath, compextListPath, "application/json", http.StatusOK, []string{`"count":2`, `"total_count":2`, `"truncated":false`, "dev.eshu.collector.alpha", "dev.eshu.collector.beta"}},
				{"list envelope 200", compextListPath, compextListPath, EnvelopeMIME, http.StatusOK, []string{`"count":2`, `"truth":`, `"component_extensions.inventory"`}},
				{"list v1 alias 200", "/api/v1/component-extensions", compextListPath, "application/json", http.StatusOK, []string{`"count":2`}},
				{"list limit=1 truncation", compextListPath + "?limit=1", compextListPath + "?limit=1", "application/json", http.StatusOK, []string{`"count":1`, `"total_count":2`, `"limit":1`, `"truncated":true`}},
				{"list limit=0 invalid 400", compextListPath + "?limit=0", compextListPath + "?limit=0", "application/json", http.StatusBadRequest, []string{"limit must be between 1 and 500"}},
				{"list limit=501 invalid 400", compextListPath + "?limit=501", compextListPath + "?limit=501", "application/json", http.StatusBadRequest, []string{"limit must be between 1 and 500"}},
				{"diag installed plain 200", compextDiagPath, compextDiagPath, "application/json", http.StatusOK, []string{"dev.eshu.collector.alpha", `"config_handle":`}},
				{"diag installed envelope 200", compextDiagPath, compextDiagPath, EnvelopeMIME, http.StatusOK, []string{"dev.eshu.collector.alpha", `"component_extensions.diagnostics"`}},
				{"diag v1 alias 200", "/api/v1/component-extensions/dev.eshu.collector.alpha/diagnostics", compextDiagPath, "application/json", http.StatusOK, []string{"dev.eshu.collector.alpha"}},
				{"diag unknown 404", "/api/v0/component-extensions/dev.eshu.collector.missing/diagnostics", "/api/v0/component-extensions/dev.eshu.collector.missing/diagnostics", "application/json", http.StatusNotFound, []string{"component extension is not installed"}},
				{"diag blank %20 400", "/api/v0/component-extensions/%20/diagnostics", "/api/v0/component-extensions/%20/diagnostics", "application/json", http.StatusBadRequest, []string{"component_id is required"}},
				{"list trailing slash 404", compextListPath + "/", compextListPath + "/", "application/json", http.StatusNotFound, []string{"404 page not found"}},
				{"diag trailing slash 404", compextDiagPath + "/", compextDiagPath + "/", "application/json", http.StatusNotFound, []string{"404 page not found"}},
			},
		},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			core := &stubCore{status: http.StatusTeapot, body: `{"relayed":true}`}
			upstream := newLingerServer(t, core.handler())
			defer upstream.Close()

			refMux := newRefCompextMux(t, mode.home)
			localMux := newRefCompextMux(t, mode.home)
			h := NewServer(upstream.URL, skeletonTestKey).
				WithComponentExtensionsCompute(true).
				WithComponentExtensionsLibrary(localMux).
				Handler(DefaultV0Sunset)

			for _, tc := range mode.cases {
				t.Run(tc.name, func(t *testing.T) {
					gotReq := authedRequest(http.MethodGet, tc.path)
					gotReq.Header.Set("Accept", tc.accept)
					gotRec := httptest.NewRecorder()
					h.ServeHTTP(gotRec, gotReq)

					refReq := authedRequest(http.MethodGet, tc.refPath)
					refReq.Header.Set("Accept", tc.accept)
					refRec := httptest.NewRecorder()
					refMux.ServeHTTP(refRec, refReq)

					if gotRec.Code != tc.wantStatus || gotRec.Code != refRec.Code {
						t.Fatalf("status got=%d ref=%d want=%d; gotBody=%s", gotRec.Code, refRec.Code, tc.wantStatus, gotRec.Body.String())
					}
					if gotRec.Body.String() != refRec.Body.String() {
						t.Fatalf("body mismatch:\ngot: %s\nref: %s", gotRec.Body.String(), refRec.Body.String())
					}
					if gotRec.Header().Get("Retry-After") != refRec.Header().Get("Retry-After") {
						t.Errorf("Retry-After got=%q ref=%q", gotRec.Header().Get("Retry-After"), refRec.Header().Get("Retry-After"))
					}
					if mode.home == "" && gotRec.Header().Get("Retry-After") != "" {
						t.Errorf("unset component home must not emit Retry-After, got %q", gotRec.Header().Get("Retry-After"))
					}
					if strings.HasPrefix(tc.path, "/api/v1/") && gotRec.Header().Get("Deprecation") != "" {
						t.Errorf("v1 alias emitted Deprecation header %q", gotRec.Header().Get("Deprecation"))
					}
					for _, sub := range tc.wantSubstrings {
						if !strings.Contains(gotRec.Body.String(), sub) {
							t.Errorf("body missing %q: %s", sub, gotRec.Body.String())
						}
					}
					if mode.home != "" && strings.Contains(gotRec.Body.String(), mode.home) {
						t.Errorf("response leaked server-local component home path %q", mode.home)
					}
				})
			}
			if core.hits != 0 {
				t.Fatalf("core hits = %d, want 0", core.hits)
			}
		})
	}
}
