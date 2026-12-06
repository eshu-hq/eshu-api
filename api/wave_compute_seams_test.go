// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type waveSeamCase struct {
	lane          WaveComputeLane
	envVar        string
	method        string
	concretePath  string
	v1Path        string
	body          string
	family        string
	enabledFn     func(func(string) string) bool
	withCompute   func(*Server, bool) *Server
	withHandler   func(*Server, http.Handler) *Server
	withReady     func(*Server, bool) *Server
	authorize     func(bool) bool
	denyMessage   string
	unconfMessage string
}

var waveSeamCases = []waveSeamCase{
	{
		lane: WaveLaneManifest, envVar: ManifestComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/repository/manifest-dependencies", v1Path: "/api/v1/repository/manifest-dependencies",
		family: "other", enabledFn: ManifestComputeEnabled,
		withCompute: (*Server).WithManifestCompute, withHandler: (*Server).WithManifestHandler, withReady: (*Server).WithManifestReady,
		authorize: authorizeG2SharedKey, denyMessage: g2FamilyDenyMessage, unconfMessage: "eshu-api: manifest compute is not configured",
	},
	{
		lane: WaveLaneRuntimeDeclarations, envVar: RuntimeDeclarationsComputeEnvVar,
		method: http.MethodPost, concretePath: "/api/v0/runtime-declarations/query", v1Path: "/api/v1/runtime-declarations/query",
		body: `{"repo_id":"r1"}`, family: "runtime_declarations", enabledFn: RuntimeDeclarationsComputeEnabled,
		withCompute: (*Server).WithRuntimeDeclarationsCompute, withHandler: (*Server).WithRuntimeDeclarationsHandler, withReady: (*Server).WithRuntimeDeclarationsReady,
		authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage, unconfMessage: "eshu-api: runtime declarations compute is not configured",
	},
	{
		lane: WaveLaneKubernetes, envVar: KubernetesComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/kubernetes/correlations", v1Path: "/api/v1/kubernetes/correlations",
		family: "kubernetes", enabledFn: KubernetesComputeEnabled,
		withCompute: (*Server).WithKubernetesCompute, withHandler: (*Server).WithKubernetesHandler, withReady: (*Server).WithKubernetesReady,
		authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage, unconfMessage: "eshu-api: kubernetes compute is not configured",
	},
	{
		lane: WaveLaneObservability, envVar: ObservabilityComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/observability/coverage/correlations", v1Path: "/api/v1/observability/coverage/correlations",
		family: "observability", enabledFn: ObservabilityComputeEnabled,
		withCompute: (*Server).WithObservabilityCompute, withHandler: (*Server).WithObservabilityHandler, withReady: (*Server).WithObservabilityReady,
		authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage, unconfMessage: "eshu-api: observability compute is not configured",
	},
	{
		lane: WaveLaneIncident, envVar: IncidentComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/incidents/inc-42/context", v1Path: "/api/v1/incidents/inc-42/context",
		family: "incidents", enabledFn: IncidentComputeEnabled,
		withCompute: (*Server).WithIncidentCompute, withHandler: (*Server).WithIncidentHandler, withReady: (*Server).WithIncidentReady,
		authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage, unconfMessage: "eshu-api: incident compute is not configured",
	},
	{
		lane: WaveLaneMetrics, envVar: MetricsComputeEnvVar,
		method: http.MethodGet, concretePath: "/api/v0/metrics/timeseries", v1Path: "/api/v1/metrics/timeseries",
		family: "metrics", enabledFn: MetricsComputeEnabled,
		withCompute: (*Server).WithMetricsCompute, withHandler: (*Server).WithMetricsHandler, withReady: (*Server).WithMetricsReady,
		authorize: authorizeW8aSharedKey, denyMessage: w8aFamilyDenyMessage, unconfMessage: "eshu-api: metrics compute is not configured",
	},
	{
		lane: WaveLaneInvestigationPacketRender, envVar: InvestigationPacketRenderComputeEnvVar,
		method: http.MethodPost, concretePath: "/api/v0/investigation/packet/render", v1Path: "/api/v1/investigation/packet/render",
		body: `{"incident_id":"inc-42"}`, family: "cli_support", enabledFn: InvestigationPacketRenderComputeEnabled,
		withCompute: (*Server).WithInvestigationPacketRenderCompute, withHandler: (*Server).WithInvestigationPacketRenderHandler, withReady: (*Server).WithInvestigationPacketRenderReady,
		authorize: authorizeLeafBSharedKey, denyMessage: leafbFamilyDenyMessage, unconfMessage: "eshu-api: investigation packet render compute is not configured",
	},
}

func newTripwireCore(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func waveReq(method, path, body, authHeader, accept string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		r.Header.Set("Authorization", authHeader)
	}
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	return r
}

func TestWaveComputeFlagsAndEnvVars(t *testing.T) {
	wantVars := map[WaveComputeLane]string{
		WaveLaneManifest:                          "ESHU_API_MANIFEST_COMPUTE",
		WaveLaneRuntimeDeclarations:               "ESHU_API_RUNTIME_DECLARATIONS_COMPUTE",
		WaveLaneKubernetes:                        "ESHU_API_KUBERNETES_COMPUTE",
		WaveLaneObservability:                     "ESHU_API_OBSERVABILITY_COMPUTE",
		WaveLaneIncident:                          "ESHU_API_INCIDENT_COMPUTE",
		WaveLaneMetrics:                           "ESHU_API_METRICS_COMPUTE",
		WaveLaneInvestigationPacketRender:         "ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE",
		WaveLaneCloudInventory:                    "ESHU_API_CLOUD_INVENTORY_COMPUTE",
		WaveLaneCloudResources:                    "ESHU_API_CLOUD_RESOURCES_COMPUTE",
		WaveLaneCloudSSMHostInventory:             "ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE",
		WaveLaneCloudRuntimeDrift:                 "ESHU_API_CLOUD_RUNTIME_DRIFT_COMPUTE",
		WaveLaneEvidenceAdmissionDecisions:        "ESHU_API_EVIDENCE_ADMISSION_DECISIONS_COMPUTE",
		WaveLaneEvidenceBundle:                    "ESHU_API_EVIDENCE_BUNDLE_COMPUTE",
		WaveLaneEvidenceRelationships:             "ESHU_API_EVIDENCE_RELATIONSHIPS_COMPUTE",
		WaveLaneEvidenceCitations:                 "ESHU_API_EVIDENCE_CITATIONS_COMPUTE",
		WaveLaneInfraResourcesCount:               "ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE",
		WaveLaneInfraResourcesInventory:           "ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE",
		WaveLaneInfraRelationships:                "ESHU_API_INFRA_RELATIONSHIPS_COMPUTE",
		WaveLaneInfraResourcesSearch:              "ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE",
		WaveLaneInvestigationsDeployableUnit:      "ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE",
		WaveLaneInvestigationsDrift:               "ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE",
		WaveLaneInvestigationsServices:            "ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE",
		WaveLaneInvestigationsSupplyChainImpact:   "ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE",
		WaveLaneFactSchemaVersions:                "ESHU_API_FACT_SCHEMA_VERSIONS_COMPUTE",
		WaveLaneFactSchemaVersionsKind:            "ESHU_API_FACT_SCHEMA_VERSIONS_KIND_COMPUTE",
		WaveLaneImages:                            "ESHU_API_IMAGES_COMPUTE",
		WaveLaneImagesTagHistory:                  "ESHU_API_IMAGES_TAG_HISTORY_COMPUTE",
		WaveLaneInvestigationWorkflows:            "ESHU_API_INVESTIGATION_WORKFLOWS_COMPUTE",
		WaveLaneInvestigationWorkflowsResolve:     "ESHU_API_INVESTIGATION_WORKFLOWS_RESOLVE_COMPUTE",
		WaveLaneQueryPlaybooks:                    "ESHU_API_QUERY_PLAYBOOKS_COMPUTE",
		WaveLaneQueryPlaybooksResolve:             "ESHU_API_QUERY_PLAYBOOKS_RESOLVE_COMPUTE",
		WaveLaneRelationshipsCatalog:              "ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE",
		WaveLaneRelationshipsEdges:                "ESHU_API_RELATIONSHIPS_EDGES_COMPUTE",
		WaveLaneReportBundleCapture:               "ESHU_API_REPORT_BUNDLE_CAPTURE_COMPUTE",
		WaveLaneReportBundleValidate:              "ESHU_API_REPORT_BUNDLE_VALIDATE_COMPUTE",
		WaveLaneSemanticCodeHints:                 "ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE",
		WaveLaneSemanticDocumentationObservations: "ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE",
		WaveLaneWorkloadsContext:                  "ESHU_API_WORKLOADS_CONTEXT_COMPUTE",
		WaveLaneWorkloadsStory:                    "ESHU_API_WORKLOADS_STORY_COMPUTE",
		WaveLaneAnswerQualityScore:                "ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE",
	}
	lanes := WaveComputeLanes()
	if len(lanes) != len(wantVars) {
		t.Fatalf("WaveComputeLanes len = %d, want %d", len(lanes), len(wantVars))
	}
	for _, lane := range lanes {
		want, ok := wantVars[lane]
		if !ok {
			t.Errorf("unexpected lane %q in WaveComputeLanes()", lane)
			continue
		}
		if got := WaveComputeEnvVar(lane); got != want {
			t.Errorf("lane %s envVar = %q, want %q", lane, got, want)
		}
	}
	if got := WaveComputeEnvVar("unknown"); got != "" {
		t.Errorf("WaveComputeEnvVar(unknown) = %q, want empty", got)
	}
	seenEnv := make(map[string]WaveComputeLane, len(waveComputeTable))
	seenRoute := make(map[string]WaveComputeLane, len(waveComputeTable))
	for _, spec := range waveComputeTable {
		if prev, dup := seenEnv[spec.envVar]; dup {
			t.Errorf("duplicate envVar %q on %s and %s", spec.envVar, prev, spec.lane)
		}
		seenEnv[spec.envVar] = spec.lane
		key := spec.method + " " + spec.path
		if prev, dup := seenRoute[key]; dup {
			t.Errorf("duplicate route %q on %s and %s", key, prev, spec.lane)
		}
		seenRoute[key] = spec.lane
	}
	if WaveComputeEnabled("unknown", func(string) string { return "1" }) {
		t.Error("WaveComputeEnabled(unknown) = true, want false")
	}
	if WaveComputeRequestBudget != 30*time.Second {
		t.Errorf("WaveComputeRequestBudget = %v, want 30s", WaveComputeRequestBudget)
	}
	for _, tc := range waveSeamCases {
		if got := WaveComputeEnvVar(tc.lane); got != wantVars[tc.lane] || got != tc.envVar {
			t.Errorf("lane %s envVar = %q, want %q", tc.lane, got, wantVars[tc.lane])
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
			if got := tc.enabledFn(getenv); got != want {
				t.Errorf("%s=%q: enabledFn = %v, want %v", tc.envVar, val, got, want)
			}
			if got := WaveComputeEnabled(tc.lane, getenv); got != want {
				t.Errorf("%s=%q: WaveComputeEnabled = %v, want %v", tc.envVar, val, got, want)
			}
		}
		if tc.enabledFn(nil) {
			t.Errorf("%s with nil getenv must default OFF", tc.envVar)
		}
	}
}

func TestWaveComputeSeam_FlagOffForwardsUnchanged(t *testing.T) {
	t.Parallel()
	for _, tc := range waveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			var localHits atomic.Int64
			local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				localHits.Add(1)
				w.WriteHeader(http.StatusTeapot)
			})
			tel := NewTelemetry(nil)
			srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel)
			tc.withCompute(srv, false)
			tc.withHandler(srv, local)
			tc.withReady(srv, true)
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
			if got := tel.snapshot().dispatches[tc.family][viaNative][outcomeCoreOK]; got != 3 {
				t.Errorf("OFF native core_ok = %d, want 3", got)
			}
		})
	}
}

func TestWaveComputeSeam_FlagOnUnwiredFailsClosed503(t *testing.T) {
	t.Parallel()
	for _, tc := range waveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			tel := NewTelemetry(nil)
			srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel)
			tc.withCompute(srv, true)
			h := srv.Handler(DefaultV0Sunset)

			// 1. Keyless and junk cookie keep 401 with zero core contact.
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

			// 2. Shared-key fails closed local 503 in plain & envelope JSON, zero core calls.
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
			// Slash twin + v1 alias also fail closed 503 without touching core.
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

			// 3. Foreign bearer and session cookie still relay explicitly to core.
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

			snap := tel.snapshot()
			if got := snap.dispatches[tc.family][viaNative][outcomeLocal503]; got != 4 {
				t.Errorf("native local_503 = %d, want 4", got)
			}
			if got := snap.dispatches[tc.family][viaRelay][outcomeCoreOK]; got != 2 {
				t.Errorf("relay core_ok = %d, want 2", got)
			}
			if got := snap.authorizer[tc.family][decisionAllow]; got != 4 {
				t.Errorf("authorizer allow = %d, want 4", got)
			}

			// 4. Empty configured apiKey still 401s even when flag is ON.
			emptySrv := NewServer(core.URL, "")
			tc.withCompute(emptySrv, true)
			rec := httptest.NewRecorder()
			emptySrv.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusUnauthorized || coreHits.Load() != 2 {
				t.Fatalf("empty apiKey status=%d hits=%d, want 401 and no core hit", rec.Code, coreHits.Load())
			}
		})
	}
}

func TestCompextAndFreshnessWaveTerminalDefaults(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"data":[],"error":null,"truth":null}`)
	tel := NewTelemetry(nil)
	srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel)
	h := srv.Handler(DefaultV0Sunset)

	wantCompextFn := runtime.FuncForPC(reflect.ValueOf(srv.serveComponentExtensionsRouted).Pointer()).Name()
	compextPaths := []string{
		"/api/v0/component-extensions",
		"/api/v0/component-extensions/comp-1/diagnostics",
	}
	for i, entry := range compextWave {
		fn := srv.compextWaveTerminal(entry)
		if fn == nil {
			t.Fatalf("compextWaveTerminal(%+v) = nil", entry)
		}
		if gotFn := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name(); gotFn != wantCompextFn {
			t.Fatalf("compextWaveTerminal(%+v) = %q, want %q", entry, gotFn, wantCompextFn)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(entry.Method, compextPaths[i], "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"data":[],"error":null,"truth":null}` {
			t.Fatalf("compext default %s = %d %q, want 200 core forward", compextPaths[i], rec.Code, rec.Body.String())
		}
	}

	wantFreshnessFn := runtime.FuncForPC(reflect.ValueOf(srv.serveFreshnessRouted).Pointer()).Name()
	for _, entry := range freshnessWave {
		fn := srv.freshnessWaveTerminal(entry)
		if fn == nil {
			t.Fatalf("freshnessWaveTerminal(%+v) = nil", entry)
		}
		if gotFn := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name(); gotFn != wantFreshnessFn {
			t.Fatalf("freshnessWaveTerminal(%+v) = %q, want %q", entry, gotFn, wantFreshnessFn)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(entry.Method, entry.Path, "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"data":[],"error":null,"truth":null}` {
			t.Fatalf("freshness default %s = %d %q, want 200 core forward", entry.Path, rec.Code, rec.Body.String())
		}
	}

	// Prove freshnessWaveTerminal delegates through freshnessTerminatedHandler
	// for non-wave paths too (distinct from a generic forwarder).
	wantUnknownFreshnessFn := runtime.FuncForPC(reflect.ValueOf(srv.serveFreshnessUnknownRouteTerminated).Pointer()).Name()
	unknownEntry := freshnessRoute{Method: http.MethodGet, Path: "/api/v0/freshness/unknown"}
	unknownFn := srv.freshnessWaveTerminal(unknownEntry)
	if gotFn := runtime.FuncForPC(reflect.ValueOf(unknownFn).Pointer()).Name(); gotFn != wantUnknownFreshnessFn {
		t.Fatalf("freshnessWaveTerminal(unknown) = %q, want %q", gotFn, wantUnknownFreshnessFn)
	}
	unknownRec := httptest.NewRecorder()
	unknownFn(unknownRec, waveReq(http.MethodGet, unknownEntry.Path, "", "Bearer "+skeletonTestKey, ""))
	if unknownRec.Code != http.StatusNotFound || !strings.Contains(unknownRec.Body.String(), "unknown Freshness terminated route") {
		t.Fatalf("freshnessWaveTerminal(unknown) = %d %q, want 404 unknown Freshness terminated route", unknownRec.Code, unknownRec.Body.String())
	}

	wantHits := int64(len(compextWave) + len(freshnessWave))
	if got := coreHits.Load(); got != wantHits {
		t.Fatalf("default core hits = %d, want %d", got, wantHits)
	}
	snap := tel.snapshot()
	if got := snap.dispatches["other"][viaNative][outcomeCoreOK]; got != uint64(len(compextWave)) {
		t.Errorf("compext native core_ok = %d, want %d", got, len(compextWave))
	}
	if got := snap.dispatches["freshness"][viaNative][outcomeCoreOK]; got != uint64(len(freshnessWave)) {
		t.Errorf("freshness native core_ok = %d, want %d", got, len(freshnessWave))
	}
}
