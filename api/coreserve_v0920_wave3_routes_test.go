// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestV0920Wave3Routes_FlagOffAndUnreadyFailClosed(t *testing.T) {
	t.Parallel()

	var ssmHits, secHits int
	ssmLib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ssmHits++
		w.WriteHeader(http.StatusOK)
	})
	secLib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secHits++
		w.WriteHeader(http.StatusOK)
	})

	srvOff := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudSSMHostInventory, false).
		WithWaveComputeHandler(WaveLaneCloudSSMHostInventory, ssmLib).
		WithWaveComputeReady(WaveLaneCloudSSMHostInventory, true).
		WithSupplyChainCompute(false).
		WithSupplyChainLibrary(secLib).
		WithSupplyChainStoreReady(true)
	hOff := srvOff.Handler(DefaultV0Sunset)

	for _, target := range v0920Wave3ReadSpecKeys {
		for _, suffix := range []string{"", "/"} {
			rec := v0912DoReq(hOff, http.MethodGet, target+suffix, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag-off GET %s%s = %d %s, want 503", target, suffix, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("flag-off GET %s%s body = %s, want reason=unconfigured", target, suffix, rec.Body.String())
			}
		}
		v1Target := strings.Replace(target, "/api/v0/", "/api/v1/", 1)
		recV1 := v0912DoReq(hOff, http.MethodGet, v1Target, "", skeletonTestKey, "")
		if recV1.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag-off GET %s = %d, want 503", v1Target, recV1.Code)
		}
		recUnauth := v0912DoReq(hOff, http.MethodGet, target, "", "", "")
		if recUnauth.Code != http.StatusUnauthorized {
			t.Fatalf("unauth GET %s = %d, want 401", target, recUnauth.Code)
		}
	}
	if ssmHits != 0 || secHits != 0 {
		t.Fatalf("flag-off hit libraries: ssm=%d sec=%d, want 0", ssmHits, secHits)
	}

	srvUnready := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudSSMHostInventory, true).
		WithWaveComputeHandler(WaveLaneCloudSSMHostInventory, ssmLib).
		WithWaveComputeReady(WaveLaneCloudSSMHostInventory, false).
		WithSupplyChainCompute(true).
		WithSupplyChainLibrary(secLib).
		WithSupplyChainStoreReady(false)
	hUnready := srvUnready.Handler(DefaultV0Sunset)

	for _, target := range v0920Wave3ReadSpecKeys {
		rec := v0912DoReq(hUnready, http.MethodGet, target, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("unready GET %s = %d %s, want 503", target, rec.Code, rec.Body.String())
		}
	}
	if ssmHits != 0 || secHits != 0 {
		t.Fatalf("unready hit libraries: ssm=%d sec=%d, want 0", ssmHits, secHits)
	}
}

func TestV0920Wave3SecurityRoutes_CoreserveParity(t *testing.T) {
	t.Parallel()

	db := &wave3FakeDB{}
	coreMux, _ := newWave3SecurityCoreMux(t, db, nil)
	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithSupplyChainCompute(true).
		WithSupplyChainLibrary(coreMux).
		WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSubs   []string
	}{
		{
			name: "compute-posture summary plain", target: wave3ComputePostureSummary + "?group_by=platform",
			wantStatus: http.StatusOK, wantSubs: []string{`"total_resources":1`, `"eol_resources":1`, `"UBUNTU_18_04"`},
		},
		{
			name: "compute-posture summary envelope v1", target: strings.Replace(wave3ComputePostureSummary, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"total_resources":1`, `"truth"`},
		},
		{
			name: "compute-posture summary bad group_by 400", target: wave3ComputePostureSummary + "?group_by=bogus",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "compute-posture list plain", target: wave3ComputePostureList + "?eol_only=true",
			wantStatus: http.StatusOK, wantSubs: []string{`"i-0wave3prod01"`, `"UBUNTU_18_04"`, `"prod-app"`},
		},
		{
			name: "compute-posture list envelope v1", target: strings.Replace(wave3ComputePostureList, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"i-0wave3prod01"`, `"truth"`},
		},
		{
			name: "compute-posture list bad scan_status 400", target: wave3ComputePostureList + "?scan_status=BOGUS",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "remediation progress plain", target: wave3RemediationProgressPath + "?project_key=SEC",
			wantStatus: http.StatusOK, wantSubs: []string{`"delta_buckets"`, `"patched_on_active_resource":1`, `"CVE-2025-12345"`},
		},
		{
			name: "remediation progress envelope v1", target: strings.Replace(wave3RemediationProgressPath, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"delta_buckets"`, `"truth"`},
		},
		{
			name: "remediation progress bad baseline_date 400", target: wave3RemediationProgressPath + "?baseline_date=not-a-date",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "trusted-advisor checks summary plain", target: wave3TAChecksSummaryPath + "?group_by=status",
			wantStatus: http.StatusOK, wantSubs: []string{`"total_checks":1`, `"error_checks":1`, `"ERROR"`},
		},
		{
			name: "trusted-advisor checks summary envelope v1", target: strings.Replace(wave3TAChecksSummaryPath, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"total_checks":1`, `"truth"`},
		},
		{
			name: "trusted-advisor checks summary bad group_by 400", target: wave3TAChecksSummaryPath + "?group_by=bogus",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "trusted-advisor checks list plain", target: wave3TAChecksListPath + "?status=ERROR",
			wantStatus: http.StatusOK, wantSubs: []string{`"chk-sg-open"`, `"Security Groups - Unrestricted Access"`},
		},
		{
			name: "trusted-advisor checks list envelope v1", target: strings.Replace(wave3TAChecksListPath, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"chk-sg-open"`, `"truth"`},
		},
		{
			name: "trusted-advisor checks list bad status 400", target: wave3TAChecksListPath + "?status=BOGUS",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "trusted-advisor resources list plain", target: wave3TAResourcesListPath + "?check_id=chk-sg-open",
			wantStatus: http.StatusOK, wantSubs: []string{`"sg-0abc1234"`, `"aws_security_group"`},
		},
		{
			name: "trusted-advisor resources list envelope v1", target: strings.Replace(wave3TAResourcesListPath, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"sg-0abc1234"`, `"truth"`},
		},
		{
			name: "trusted-advisor resources list bad status 400", target: wave3TAResourcesListPath + "?status=BOGUS",
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := v0919DoReq(handler, http.MethodGet, tc.target, "", skeletonTestKey, "", tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := v0919DoReq(coreMux, http.MethodGet, directTarget, "", skeletonTestKey, "", tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("GET %s = %d %s, want %d", tc.target, got.Code, got.Body.String(), tc.wantStatus)
			}
			if got.Code != want.Code {
				t.Fatalf("GET %s status = %d, direct = %d", tc.target, got.Code, want.Code)
			}
			if !strings.HasPrefix(directTarget, wave3RemediationProgressPath) && got.Body.String() != want.Body.String() {
				t.Fatalf("GET %s body mismatch vs direct coreserve:\nON:     %s\ndirect: %s", tc.target, got.Body.String(), want.Body.String())
			}
			var gotJSON, wantJSON any
			if err := json.Unmarshal(got.Body.Bytes(), &gotJSON); err != nil {
				t.Fatalf("decode got JSON for %s: %v", tc.target, err)
			}
			if err := json.Unmarshal(want.Body.Bytes(), &wantJSON); err != nil {
				t.Fatalf("decode want JSON for %s: %v", tc.target, err)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(got.Body.String(), sub) {
					t.Fatalf("GET %s missing %q in %s", tc.target, sub, got.Body.String())
				}
			}
		})
	}
}

func TestV0920Wave3SecurityRoutes_ScopedTokenIsolation(t *testing.T) {
	t.Parallel()

	db := &wave3FakeDB{}
	scoped := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		"tok-empty": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-empty",
		},
		"tok-isolated": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-iso",
			AllowedRepositoryIDs: []string{wave3IsolatedScopeID},
		},
		"tok-prod": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-prod",
			AllowedRepositoryIDs: []string{wave3PrimaryScopeID},
		},
	}}
	coreMux, authDeps := newWave3SecurityCoreMux(t, db, scoped)
	srv := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithSupplyChainCompute(true).
		WithSupplyChainLibrary(coreMux).
		WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	secRoutes := []string{
		wave3ComputePostureSummary,
		wave3ComputePostureList,
		wave3RemediationProgressPath,
		wave3TAChecksSummaryPath,
		wave3TAChecksListPath,
		wave3TAResourcesListPath,
	}

	// Empty-grant token must short-circuit with 200 and ZERO DB queries.
	before := db.queries.Load()
	for _, target := range secRoutes {
		rec := v0919DoReq(handler, http.MethodGet, target, "", "tok-empty", "", EnvelopeMIME)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"truth"`) {
			t.Fatalf("empty-grant GET %s = %d %s, want 200 with truth envelope", target, rec.Code, rec.Body.String())
		}
	}
	if delta := db.queries.Load() - before; delta != 0 {
		t.Fatalf("empty-grant executed %d DB queries, want 0", delta)
	}

	// Isolated-scope token must never see primary-scope data.
	for _, target := range secRoutes {
		rec := v0912DoReq(handler, http.MethodGet, target, "", "tok-isolated", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("isolated-scope GET %s = %d %s, want 200", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "i-0wave3prod01") || strings.Contains(rec.Body.String(), "chk-sg-open") || strings.Contains(rec.Body.String(), "sg-0abc1234") {
			t.Fatalf("isolated-scope GET %s leaked primary-scope data: %s", target, rec.Body.String())
		}
	}

	// Prod-scope token sees primary-scope data.
	recProd := v0912DoReq(handler, http.MethodGet, wave3ComputePostureList, "", "tok-prod", "")
	if recProd.Code != http.StatusOK || !strings.Contains(recProd.Body.String(), "i-0wave3prod01") {
		t.Fatalf("prod-scope GET %s = %d %s, want 200 with i-0wave3prod01", wave3ComputePostureList, recProd.Code, recProd.Body.String())
	}
}

func TestV0920Wave3SSMHostSummaryAndFilters_CoreserveParity(t *testing.T) {
	t.Parallel()

	world := newWave3SSMWorldWithEOL()
	pgMux, dualMux, ssmMux := newCloudPopulatedMuxes(t, world)
	upstream := newLingerServer(t, ssmMux)
	t.Cleanup(upstream.Close)

	onHandler := newCloudParityServer(t, upstream.URL, true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	serve := func(h http.Handler, target, accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, accept))
		return rec
	}

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSubs   []string
		forbidSubs []string
	}{
		{
			name: "ssm summary plain grouped", target: wave3SSMHostSummaryPath + "?group_by=platform_name",
			wantStatus: http.StatusOK, wantSubs: []string{`"total_hosts":3`, `"eol_hosts":1`, `"supported_hosts":2`, `"Amazon Linux"`, `"Ubuntu"`},
		},
		{
			name: "ssm summary envelope v1", target: strings.Replace(wave3SSMHostSummaryPath, "/api/v0/", "/api/v1/", 1),
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"total_hosts":3`, `"eol_hosts":1`, `"truth"`},
		},
		{
			name: "ssm summary eol_only grouped", target: wave3SSMHostSummaryPath + "?eol_only=true&group_by=platform_version",
			wantStatus: http.StatusOK, wantSubs: []string{`"total_hosts":1`, `"eol_hosts":1`, `"Ubuntu 18.04"`},
		},
		{
			name: "ssm summary bad group_by 400", target: wave3SSMHostSummaryPath + "?group_by=bogus",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "ssm list platform_name filter", target: "/api/v0/cloud/ssm-host-inventory?platform_name=Ubuntu",
			wantStatus: http.StatusOK, wantSubs: []string{"i-0bbb2222", "i-0eol3333"}, forbidSubs: []string{"i-0aaa1111"},
		},
		{
			name: "ssm list platform_version filter", target: "/api/v0/cloud/ssm-host-inventory?platform_version=2023",
			wantStatus: http.StatusOK, wantSubs: []string{"i-0aaa1111"}, forbidSubs: []string{"i-0bbb2222", "i-0eol3333"},
		},
		{
			name: "ssm list eol_only filter v1", target: "/api/v1/cloud/ssm-host-inventory?eol_only=true",
			accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{"i-0eol3333"}, forbidSubs: []string{"i-0aaa1111", "i-0bbb2222"},
		},
		{
			name: "ssm list bad eol_only 400", target: "/api/v0/cloud/ssm-host-inventory?eol_only=maybe",
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := serve(onHandler, tc.target, tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := serve(ssmMux, directTarget, tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("GET %s = %d %s, want %d", tc.target, got.Code, got.Body.String(), tc.wantStatus)
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("ON vs direct mismatch for %s:\nON (%d):     %s\ndirect (%d): %s",
					tc.target, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(got.Body.String(), sub) {
					t.Fatalf("GET %s missing %q in %s", tc.target, sub, got.Body.String())
				}
			}
			for _, bad := range tc.forbidSubs {
				if strings.Contains(got.Body.String(), bad) {
					t.Fatalf("GET %s unexpectedly contains %q in %s", tc.target, bad, got.Body.String())
				}
			}
		})
	}
}

func TestZeroCore_V0920Wave3Claim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + securityComputePostureSummary, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityComputePosturePath, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityRemediationProgressPath, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityTrustedAdvisorSummary, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityTrustedAdvisorChecks, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityTrustedAdvisorResources, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
	})
}
