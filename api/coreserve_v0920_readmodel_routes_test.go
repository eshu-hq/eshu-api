// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestV0920ReadModelRoutes_FlagOffTerminates pins flag OFF: every route and
// its trailing-slash twin answers the terminated local 503
// (reason=unconfigured) without touching either library, and an
// unauthenticated caller takes the gate 401.
func TestV0920ReadModelRoutes_FlagOffTerminates(t *testing.T) {
	t.Parallel()

	var hits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	})
	h := NewServer(skeletonTestKey).
		WithSupplyChainCompute(false).
		WithSupplyChainLibrary(lib).
		WithSupplyChainStoreReady(true).
		WithCICDCompute(false).
		WithCICDLibrary(lib).
		WithCICDDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range v0920ReadModelReadSpecKeys {
		for _, suffix := range []string{"", "/"} {
			rec := v0912DoReq(h, http.MethodGet, target+suffix, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag-off GET %s%s = %d %s, want 503", target, suffix, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("flag-off GET %s%s body = %s, want reason=unconfigured", target, suffix, rec.Body.String())
			}
		}
		v1 := strings.Replace(target, "/api/v0/", "/api/v1/", 1)
		if rec := v0912DoReq(h, http.MethodGet, v1, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag-off GET %s = %d, want 503", v1, rec.Code)
		}
		if rec := v0912DoReq(h, http.MethodGet, target, "", "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth GET %s = %d, want 401", target, rec.Code)
		}
	}
	if hits != 0 {
		t.Fatalf("flag-off reached a library %d times, want 0", hits)
	}
}

// TestV0920ReadModelRoutes_FlagOnUnreadyLocal503 pins flag ON with the
// reader pool unready (or no library): the lane answers its own local 503
// without Retry-After and never reaches the library.
func TestV0920ReadModelRoutes_FlagOnUnreadyLocal503(t *testing.T) {
	t.Parallel()

	var hits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	})
	servers := map[string]http.Handler{
		"unready": NewServer(skeletonTestKey).
			WithSupplyChainCompute(true).WithSupplyChainLibrary(lib).WithSupplyChainStoreReady(false).
			WithCICDCompute(true).WithCICDLibrary(lib).WithCICDDBReady(false).
			Handler(DefaultV0Sunset),
		"no library": NewServer(skeletonTestKey).
			WithSupplyChainCompute(true).WithSupplyChainStoreReady(true).
			WithCICDCompute(true).WithCICDDBReady(true).
			Handler(DefaultV0Sunset),
	}
	for name, h := range servers {
		for _, target := range v0920ReadModelReadSpecKeys {
			rec := v0912DoReq(h, http.MethodGet, target, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s GET %s = %d %s, want local 503", name, target, rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Fatalf("%s GET %s Retry-After = %q, want none (configuration state)", name, target, got)
			}
			if !strings.Contains(rec.Body.String(), "compute is not configured") {
				t.Fatalf("%s GET %s body = %s, want the lane not-configured 503", name, target, rec.Body.String())
			}
		}
	}
	if hits != 0 {
		t.Fatalf("unready lanes reached a library %d times, want 0", hits)
	}
}

// TestV0920ReadModelRoutes_CoreserveParity pins flag ON with a ready
// library: each route serves locally through coreserve.NewCoreServeMux and
// answers byte-for-byte what the library answers directly.
func TestV0920ReadModelRoutes_CoreserveParity(t *testing.T) {
	t.Parallel()

	db := &readModelFakeDB{}
	coreMux, _ := newReadModelCoreMux(t, db, nil)
	handler := NewServer(skeletonTestKey).
		WithTelemetry(NewTelemetry(nil)).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(coreMux).WithSupplyChainStoreReady(true).
		WithCICDCompute(true).WithCICDLibrary(coreMux).WithCICDDBReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSubs   []string
	}{
		{name: "sbom components", target: supplyChainSBOMComponentsPath + "?ecosystem=npm", wantStatus: http.StatusOK, wantSubs: []string{`"left-pad"`, `"pkg:npm/left-pad@1.3.0"`, `"count":1`}},
		{name: "sbom components envelope v1", target: strings.Replace(supplyChainSBOMComponentsPath, "/api/v0/", "/api/v1/", 1), accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"left-pad"`, `"truth"`}},
		{name: "sbom components bad limit", target: supplyChainSBOMComponentsPath + "?limit=0", wantStatus: http.StatusBadRequest},
		{name: "code scanning alerts", target: supplyChainCodeScanningAlertsPath + "?state=open", wantStatus: http.StatusOK, wantSubs: []string{`"js/sql-injection"`, `"CodeQL"`}},
		{name: "code scanning alerts envelope v1", target: strings.Replace(supplyChainCodeScanningAlertsPath, "/api/v0/", "/api/v1/", 1), accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"cs-101"`, `"truth"`}},
		{name: "secret scanning alerts", target: supplyChainSecretScanningAlertsPath, wantStatus: http.StatusOK, wantSubs: []string{`"aws_access_key_id"`, `"metadata_only":true`}},
		{name: "secret scanning alerts envelope v1", target: strings.Replace(supplyChainSecretScanningAlertsPath, "/api/v0/", "/api/v1/", 1), accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"ss-7"`, `"metadata_only":true`, `"truth"`}},
		{name: "cicd runs", target: cicdRunsPath + "?environment=production", wantStatus: http.StatusOK, wantSubs: []string{`"run-9001"`, `"deploy"`}},
		{name: "cicd runs envelope v1", target: strings.Replace(cicdRunsPath, "/api/v0/", "/api/v1/", 1), accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"run-9001"`, `"truth"`}},
		{name: "cicd deployments", target: cicdDeploymentsPath, wantStatus: http.StatusOK, wantSubs: []string{`"dep-77"`, `"production"`}},
		{name: "cicd deployments bad cursor", target: cicdDeploymentsPath + "?cursor=not-a-cursor", wantStatus: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := v0919DoReq(handler, http.MethodGet, tc.target, "", skeletonTestKey, "", tc.accept)
			direct := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := v0919DoReq(coreMux, http.MethodGet, direct, "", skeletonTestKey, "", tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("GET %s = %d %s, want %d", tc.target, got.Code, got.Body.String(), tc.wantStatus)
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("GET %s ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", tc.target, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(got.Body.String(), sub) {
					t.Fatalf("GET %s missing %q in %s", tc.target, sub, got.Body.String())
				}
			}
		})
	}
}

// TestV0920ReadModelRoutes_SecretScanningMetadataOnly pins the
// metadata-only contract end to end: the response declares
// metadata_only, no alert row carries a raw secret, snippet, SARIF
// message, or comment field, and the executed SQL never references one.
func TestV0920ReadModelRoutes_SecretScanningMetadataOnly(t *testing.T) {
	t.Parallel()

	db := &readModelFakeDB{}
	coreMux, _ := newReadModelCoreMux(t, db, nil)
	handler := NewServer(skeletonTestKey).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(coreMux).WithSupplyChainStoreReady(true).
		Handler(DefaultV0Sunset)

	rec := v0912DoReq(handler, http.MethodGet, supplyChainSecretScanningAlertsPath, "", skeletonTestKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET secret scanning = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		MetadataOnly bool             `json:"metadata_only"`
		Alerts       []map[string]any `json:"alerts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode secret scanning body: %v", err)
	}
	if !body.MetadataOnly {
		t.Fatalf("metadata_only = false, want true: %s", rec.Body.String())
	}
	if len(body.Alerts) != 1 {
		t.Fatalf("alerts = %d, want 1: %s", len(body.Alerts), rec.Body.String())
	}
	for key := range body.Alerts[0] {
		for _, bad := range readModelForbiddenSecretColumns {
			if strings.Contains(strings.ToLower(key), bad) {
				t.Fatalf("secret scanning alert field %q matches forbidden %q", key, bad)
			}
		}
	}
	stmts := db.queriesWith("FROM security_scanning_alerts_current")
	if len(stmts) != 1 {
		t.Fatalf("secret scanning statements = %d, want 1", len(stmts))
	}
	for _, bad := range readModelForbiddenSecretColumns {
		if strings.Contains(strings.ToLower(stmts[0]), bad) {
			t.Fatalf("secret scanning SQL references forbidden %q:\n%s", bad, stmts[0])
		}
	}
}

// TestV0920ReadModelRoutes_ScopedTokenIsolation pins scoped-token
// isolation through unified auth: an empty grant answers 200 with zero
// database reads, an isolated-repository grant never sees the primary
// repository's rows, and a primary-repository grant does.
func TestV0920ReadModelRoutes_ScopedTokenIsolation(t *testing.T) {
	t.Parallel()

	db := &readModelFakeDB{}
	scoped := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		"tok-empty": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-empty",
		},
		"tok-isolated": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-iso",
			AllowedRepositoryIDs: []string{readModelIsolatedRepoID},
		},
		"tok-primary": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-primary",
			AllowedRepositoryIDs: []string{readModelPrimaryRepoID},
		},
	}}
	coreMux, authDeps := newReadModelCoreMux(t, db, scoped)
	handler := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(coreMux).WithSupplyChainStoreReady(true).
		WithCICDCompute(true).WithCICDLibrary(coreMux).WithCICDDBReady(true).
		Handler(DefaultV0Sunset)

	before := db.queries.Load()
	for _, target := range v0920ReadModelReadSpecKeys {
		rec := v0919DoReq(handler, http.MethodGet, target, "", "tok-empty", "", EnvelopeMIME)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"truth"`) {
			t.Fatalf("empty-grant GET %s = %d %s, want 200 with truth envelope", target, rec.Code, rec.Body.String())
		}
	}
	// Since eshu#12974, GET /ci-cd/runs and GET /ci-cd/deployments attach
	// collector_readiness (one collector_instances probe each) on empty
	// pages, including empty grants, while still executing zero reads
	// against any read-model data table.
	for _, table := range []string{
		"sbom_components_current",
		"security_scanning_alerts_current",
		"cicd_runs_current",
		"cicd_deployments_current",
	} {
		if stmts := db.queriesWith(table); len(stmts) != 0 {
			t.Fatalf("empty-grant queried read-model table %s (%d times), want 0", table, len(stmts))
		}
	}
	readinessProbes := db.queriesWith("FROM collector_instances")
	if delta := db.queries.Load() - before; delta != int64(len(readinessProbes)) || len(readinessProbes) != 2 {
		t.Fatalf("empty-grant executed %d database reads (%d collector_instances readiness probes), want exactly 2 readiness probes and 0 data reads", delta, len(readinessProbes))
	}

	primaryMarkers := []string{"comp-left-pad", "cs-101", "ss-7", "run-9001", "dep-77"}
	for _, target := range v0920ReadModelReadSpecKeys {
		rec := v0912DoReq(handler, http.MethodGet, target, "", "tok-isolated", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("isolated GET %s = %d %s, want 200", target, rec.Code, rec.Body.String())
		}
		for _, marker := range primaryMarkers {
			if strings.Contains(rec.Body.String(), marker) {
				t.Fatalf("isolated GET %s leaked primary-repository row %q: %s", target, marker, rec.Body.String())
			}
		}
	}

	for i, target := range v0920ReadModelReadSpecKeys {
		rec := v0912DoReq(handler, http.MethodGet, target, "", "tok-primary", "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), primaryMarkers[i]) {
			t.Fatalf("primary GET %s = %d %s, want 200 with %q", target, rec.Code, rec.Body.String(), primaryMarkers[i])
		}
	}
}

// TestZeroCore_V0920ReadModelClaim is the static zero-core proof for the
// three supply-chain read-model routes; the two CI/CD routes share
// serveCICDLocal, which TestZeroCore_CICDClaim already certifies.
func TestZeroCore_V0920ReadModelClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + supplyChainSBOMComponentsPath, Handler: "Server.serveSupplyChainReadModelLocal", Credential: "shared-key"},
		{Pattern: "GET " + supplyChainCodeScanningAlertsPath, Handler: "Server.serveSupplyChainReadModelLocal", Credential: "shared-key"},
		{Pattern: "GET " + supplyChainSecretScanningAlertsPath, Handler: "Server.serveSupplyChainReadModelLocal", Credential: "shared-key"},
		{Pattern: "GET " + cicdRunsPath, Handler: "Server.serveCICDLocal", Credential: "shared-key"},
		{Pattern: "GET " + cicdDeploymentsPath, Handler: "Server.serveCICDLocal", Credential: "shared-key"},
	})
}
