// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type goal69WaveSeamCase struct {
	lane          WaveComputeLane
	envVar        string
	method        string
	concretePath  string
	v1Path        string
	body          string
	authorize     func(bool) bool
	denyMessage   string
	unconfMessage string
}

var goal69WaveSeamCases = []goal69WaveSeamCase{
	{
		lane: WaveLaneCloudInventory, envVar: CloudInventoryComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/cloud/inventory", v1Path: "/api/v1/cloud/inventory",
		authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage,
		unconfMessage: "eshu-api: cloud inventory compute is not configured",
	},
	{
		lane: WaveLaneCloudResources, envVar: CloudResourcesComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/cloud/resources", v1Path: "/api/v1/cloud/resources",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: cloud resources compute is not configured",
	},
	{
		lane: WaveLaneCloudSSMHostInventory, envVar: CloudSSMHostInventoryComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/cloud/ssm-host-inventory", v1Path: "/api/v1/cloud/ssm-host-inventory",
		authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage,
		unconfMessage: "eshu-api: cloud ssm host inventory compute is not configured",
	},
	{
		lane: WaveLaneCloudRuntimeDrift, envVar: CloudRuntimeDriftComputeEnvVar,
		method: http.MethodPost, concretePath: "/api/v0/cloud/runtime-drift/findings", v1Path: "/api/v1/cloud/runtime-drift/findings",
		body: `{"provider":"aws"}`, authorize: authorizeDriftSharedKey, denyMessage: driftFamilyDenyMessage,
		unconfMessage: "eshu-api: cloud runtime drift compute is not configured",
	},
	{
		lane: WaveLaneEvidenceAdmissionDecisions, envVar: EvidenceAdmissionDecisionsComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/evidence/admission-decisions", v1Path: "/api/v1/evidence/admission-decisions",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: evidence admission decisions compute is not configured",
	},
	{
		lane: WaveLaneEvidenceBundle, envVar: EvidenceBundleComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/evidence/bundle", v1Path: "/api/v1/evidence/bundle",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: evidence bundle compute is not configured",
	},
	{
		lane: WaveLaneEvidenceRelationships, envVar: EvidenceRelationshipsComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/evidence/relationships/rel-42", v1Path: "/api/v1/evidence/relationships/rel-42",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: evidence relationships compute is not configured",
	},
	{
		lane: WaveLaneEvidenceCitations, envVar: EvidenceCitationsComputeEnvVar,
		method: http.MethodPost, concretePath: "/api/v0/evidence/citations", v1Path: "/api/v1/evidence/citations",
		body: `{"handles":[]}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: evidence citations compute is not configured",
	},
	{
		lane: WaveLaneInfraResourcesCount, envVar: InfraResourcesCountComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/infra/resources/count", v1Path: "/api/v1/infra/resources/count",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: infra resources count compute is not configured",
	},
	{
		lane: WaveLaneInfraResourcesInventory, envVar: InfraResourcesInventoryComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/infra/resources/inventory", v1Path: "/api/v1/infra/resources/inventory",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: infra resources inventory compute is not configured",
	},
	{
		lane: WaveLaneInfraRelationships, envVar: InfraRelationshipsComputeEnvVar,
		method: http.MethodPost, concretePath: "/api/v0/infra/relationships", v1Path: "/api/v1/infra/relationships",
		body: `{"repo_id":"r1"}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: infra relationships compute is not configured",
	},
	{
		lane: WaveLaneInfraResourcesSearch, envVar: InfraResourcesSearchComputeEnvVar,
		method: http.MethodPost, concretePath: "/api/v0/infra/resources/search", v1Path: "/api/v1/infra/resources/search",
		body: `{"query":"vpc"}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: infra resources search compute is not configured",
	},
	{
		lane: WaveLaneInvestigationsDeployableUnit, envVar: InvestigationsDeployableUnitComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/investigations/deployable-unit/packet", v1Path: "/api/v1/investigations/deployable-unit/packet",
		authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
		unconfMessage: "eshu-api: investigations deployable unit compute is not configured",
	},
	{
		lane: WaveLaneInvestigationsDrift, envVar: InvestigationsDriftComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/investigations/drift/packet", v1Path: "/api/v1/investigations/drift/packet",
		authorize: authorizeDriftSharedKey, denyMessage: driftFamilyDenyMessage,
		unconfMessage: "eshu-api: investigations drift compute is not configured",
	},
	{
		lane: WaveLaneInvestigationsServices, envVar: InvestigationsServicesComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/investigations/services/orders", v1Path: "/api/v1/investigations/services/orders",
		authorize: authorizeEntitySharedKey, denyMessage: entityFamilyDenyMessage,
		unconfMessage: "eshu-api: investigations services compute is not configured",
	},
	{
		lane: WaveLaneInvestigationsSupplyChainImpact, envVar: InvestigationsSupplyChainImpactComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/investigations/supply-chain/impact/packet", v1Path: "/api/v1/investigations/supply-chain/impact/packet",
		authorize: authorizePacketSharedKey, denyMessage: packetFamilyDenyMessage,
		unconfMessage: "eshu-api: investigations supply chain impact compute is not configured",
	},
}

func TestGoal69WaveSeams_FlagsAndParsing(t *testing.T) {
	t.Parallel()
	if len(goal69WaveSeamCases) != 16 {
		t.Fatalf("goal69WaveSeamCases len = %d, want 16", len(goal69WaveSeamCases))
	}
	for _, tc := range goal69WaveSeamCases {
		if got := WaveComputeEnvVar(tc.lane); got != tc.envVar {
			t.Errorf("lane %s envVar = %q, want %q", tc.lane, got, tc.envVar)
		}
		for val, want := range map[string]bool{
			"": false, "0": false, "false": false, "yes": false, "on": false,
			"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
		} {
			getenv := func(k string) string {
				if k == tc.envVar {
					return val
				}
				return ""
			}
			if got := WaveComputeEnabled(tc.lane, getenv); got != want {
				t.Errorf("%s=%q: WaveComputeEnabled = %v, want %v", tc.envVar, val, got, want)
			}
		}
		if WaveComputeEnabled(tc.lane, nil) {
			t.Errorf("%s with nil getenv must default OFF", tc.envVar)
		}
	}
}

func TestGoal69WaveSeams_FlagOffForwardsUnchanged(t *testing.T) {
	t.Parallel()
	for _, tc := range goal69WaveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			var localHits atomic.Int64
			local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				localHits.Add(1)
				w.WriteHeader(http.StatusTeapot)
			})
			tel := NewTelemetry(nil)
			srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel).
				WithWaveCompute(tc.lane, false).
				WithWaveComputeHandler(tc.lane, local).
				WithWaveComputeReady(tc.lane, true)
			h := srv.Handler(DefaultV0Sunset)

			for _, path := range []string{tc.concretePath, tc.concretePath + "/", tc.v1Path} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(tc.method, path, tc.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
					t.Fatalf("OFF %s: got %d %q, want 200 core forward", path, rec.Code, rec.Body.String())
				}
			}
			if coreHits.Load() != 3 || localHits.Load() != 0 {
				t.Fatalf("OFF hits core=%d local=%d, want 3 and 0", coreHits.Load(), localHits.Load())
			}
			fam := classifyFamily(tc.concretePath)
			if got := tel.snapshot().dispatches[fam][viaNative][outcomeCoreOK]; got != 3 {
				t.Errorf("OFF native core_ok (%s) = %d, want 3", fam, got)
			}
		})
	}
}

func TestGoal69WaveSeams_FlagOnUnwiredFailClosedAndAuthBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range goal69WaveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			tel := NewTelemetry(nil)
			srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel).
				WithWaveCompute(tc.lane, true)
			h := srv.Handler(DefaultV0Sunset)

			// 1. Keyless and junk cookie return 401 with zero core hits.
			for _, badReq := range []*http.Request{
				waveReq(tc.method, tc.concretePath, tc.body, "", ""),
				func() *http.Request {
					r := waveReq(tc.method, tc.concretePath, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
					return r
				}(),
			} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, badReq)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
				}
			}

			// 2. Shared-key fails closed local 503 (plain & envelope JSON), zero core hits.
			for _, accept := range []string{"application/json", EnvelopeMIME} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, accept))
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("ON unwired status = %d, want 503", rec.Code)
				}
				if got := rec.Header().Get("Retry-After"); got != "" {
					t.Errorf("ON unwired Retry-After = %q, want empty", got)
				}
				var decoded map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
					t.Fatalf("decode 503 body: %v", err)
				}
				if accept == EnvelopeMIME {
					errObj, _ := decoded["error"].(map[string]any)
					if errObj["code"] != backendUnavailableCode || errObj["message"] != tc.unconfMessage {
						t.Errorf("envelope 503 = %v, want code=%s message=%q", errObj, backendUnavailableCode, tc.unconfMessage)
					}
					details, _ := errObj["details"].(map[string]any)
					if details["reason"] != reasonUnconfigured {
						t.Errorf("envelope details = %v, want reason=unconfigured", details)
					}
				} else {
					if decoded["error_code"] != backendUnavailableCode || decoded["message"] != tc.unconfMessage {
						t.Errorf("plain 503 = %v, want error_code=%s message=%q", decoded, backendUnavailableCode, tc.unconfMessage)
					}
					details, _ := decoded["details"].(map[string]any)
					if details["reason"] != reasonUnconfigured {
						t.Errorf("plain details = %v, want reason=unconfigured", details)
					}
				}
			}
			for _, path := range []string{tc.concretePath + "/", tc.v1Path} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(tc.method, path, tc.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("ON unwired %s = %d, want 503", path, rec.Code)
				}
			}
			if coreHits.Load() != 0 {
				t.Fatalf("core hits = %d, want 0 (unwired ON lane must never fall back to core)", coreHits.Load())
			}

			// 3. Foreign bearer and session cookie explicitly relay to core.
			for _, relReq := range []*http.Request{
				waveReq(tc.method, tc.concretePath, tc.body, "Bearer foreign-scoped-token", ""),
				func() *http.Request {
					r := waveReq(tc.method, tc.concretePath, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess_1"})
					return r
				}(),
			} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, relReq)
				if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
					t.Fatalf("foreign credential relay = %d %q, want 200 core relay", rec.Code, rec.Body.String())
				}
			}
			if coreHits.Load() != 2 {
				t.Fatalf("core hits after foreign relays = %d, want 2", coreHits.Load())
			}

			fam := classifyFamily(tc.concretePath)
			snap := tel.snapshot()
			if got := snap.dispatches[fam][viaNative][outcomeLocal503]; got != 4 {
				t.Errorf("native local_503 (%s) = %d, want 4", fam, got)
			}
			if got := snap.dispatches[fam][viaRelay][outcomeCoreOK]; got != 2 {
				t.Errorf("relay core_ok (%s) = %d, want 2", fam, got)
			}
			if got := snap.authorizer[fam][decisionAllow]; got != 4 {
				t.Errorf("authorizer allow (%s) = %d, want 4", fam, got)
			}

			// 4. Empty apiKey still returns 401 when flag is ON.
			emptySrv := NewServer(core.URL, "").WithWaveCompute(tc.lane, true)
			rec := httptest.NewRecorder()
			emptySrv.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusUnauthorized || coreHits.Load() != 2 {
				t.Fatalf("empty apiKey status=%d hits=%d, want 401 and no core hit", rec.Code, coreHits.Load())
			}
		})
	}
}

func TestGoal69WaveSeams_WiredHandlerAndNonTargetSiblingsUnaffected(t *testing.T) {
	t.Parallel()

	for _, tc := range goal69WaveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			var localHits atomic.Int64
			local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				localHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"local":true}`))
			})

			srv := NewServer(core.URL, skeletonTestKey).
				WithWaveCompute(tc.lane, true).
				WithWaveComputeHandler(tc.lane, local)
			h := srv.Handler(DefaultV0Sunset)

			for _, path := range []string{tc.concretePath, tc.concretePath + "/", tc.v1Path} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(tc.method, path, tc.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
					t.Fatalf("wired %s = %d %q, want 200 local", path, rec.Code, rec.Body.String())
				}
			}
			if coreHits.Load() != 0 || localHits.Load() != 3 {
				t.Fatalf("wired hits core=%d local=%d, want 0 and 3", coreHits.Load(), localHits.Load())
			}

			// Unconfigured core origin and deny branch fail closed without touching handler.
			noOrigin := NewServer("", skeletonTestKey).WithWaveCompute(tc.lane, true).WithWaveComputeHandler(tc.lane, local)
			rec := httptest.NewRecorder()
			noOrigin.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
				t.Errorf("%s unset origin = %d %q, want core-unset 503", tc.lane, rec.Code, rec.Body.String())
			}

			idx := mustWaveComputeLaneIndex(tc.lane)
			denyRec := httptest.NewRecorder()
			srv.serveWaveComputeLocalAs(denyRec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""), false, idx, tc.authorize, tc.denyMessage)
			if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), tc.denyMessage) {
				t.Errorf("%s deny = %d %q, want 403 %q", tc.lane, denyRec.Code, denyRec.Body.String(), tc.denyMessage)
			}
			if localHits.Load() != 3 {
				t.Errorf("%s handler called on unset-origin/deny: hits=%d, want 3", tc.lane, localHits.Load())
			}
		})
	}

	// Non-target sibling routes across G2, D4, LeafB, and Entity waves
	// remain on their untouched core forwards even when all 39 Wave flags are ON.
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	allOn := NewServer(core.URL, skeletonTestKey)
	for _, lane := range WaveComputeLanes() {
		allOn.WithWaveCompute(lane, true)
	}
	handler := allOn.Handler(DefaultV0Sunset)
	siblings := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v0/ecosystem/overview", ""},
		{http.MethodPost, "/api/v0/ecosystem/graph-summary", `{}`},
		{http.MethodGet, "/api/v0/ci-cd/run-correlations", ""},
		{http.MethodGet, "/api/v0/collector-extraction-readiness", ""},
		{http.MethodPost, "/api/v0/answer-quality/score", `{}`},
		{http.MethodGet, "/api/v0/entities/ent-1/context", ""},
		{http.MethodPost, "/api/v0/entities/resolve", `{}`},
		{http.MethodGet, "/api/v0/services/orders/context", ""},
		{http.MethodGet, "/api/v0/services/orders/story", ""},
		{http.MethodGet, "/api/v0/services/orders/api-surface/endpoints", ""},
		{http.MethodGet, "/api/v0/services/orders/downstream-consumers", ""},
	}
	for _, sib := range siblings {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, waveReq(sib.method, sib.path, sib.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("sibling %s %s = %d %q, want untouched core forward", sib.method, sib.path, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != int64(len(siblings)) {
		t.Errorf("sibling core hits = %d, want %d", coreHits.Load(), len(siblings))
	}
}
