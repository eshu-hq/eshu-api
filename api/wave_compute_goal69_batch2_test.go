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
	"time"
)

type goal69Batch2Case struct {
	goal69WaveSeamCase
	budgetMessage string
}

var goal69Batch2WaveSeamCases = []goal69Batch2Case{
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneFactSchemaVersions, envVar: FactSchemaVersionsComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/fact-schema-versions", v1Path: "/api/v1/fact-schema-versions",
			authorize: authorizeG2SharedKey, denyMessage: g2FamilyDenyMessage,
			unconfMessage: "eshu-api: fact schema versions compute is not configured",
		},
		budgetMessage: "eshu-api: the fact schema versions compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneFactSchemaVersionsKind, envVar: FactSchemaVersionsKindComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/fact-schema-versions/file", v1Path: "/api/v1/fact-schema-versions/file",
			authorize: authorizeG2SharedKey, denyMessage: g2FamilyDenyMessage,
			unconfMessage: "eshu-api: fact schema versions kind compute is not configured",
		},
		budgetMessage: "eshu-api: the fact schema versions kind compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneImages, envVar: ImagesComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/images", v1Path: "/api/v1/images",
			authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage,
			unconfMessage: "eshu-api: images compute is not configured",
		},
		budgetMessage: "eshu-api: the images compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneImagesTagHistory, envVar: ImagesTagHistoryComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/images/tag-history", v1Path: "/api/v1/images/tag-history",
			authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage,
			unconfMessage: "eshu-api: images tag history compute is not configured",
		},
		budgetMessage: "eshu-api: the images tag history compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneInvestigationWorkflows, envVar: InvestigationWorkflowsComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/investigation-workflows", v1Path: "/api/v1/investigation-workflows",
			authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
			unconfMessage: "eshu-api: investigation workflows compute is not configured",
		},
		budgetMessage: "eshu-api: the investigation workflows compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneInvestigationWorkflowsResolve, envVar: InvestigationWorkflowsResolveComputeEnvVar,
			method: http.MethodPost, concretePath: "/api/v0/investigation-workflows/resolve", v1Path: "/api/v1/investigation-workflows/resolve",
			body: `{"workflow_id":"w1"}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
			unconfMessage: "eshu-api: investigation workflows resolve compute is not configured",
		},
		budgetMessage: "eshu-api: the investigation workflows resolve compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneQueryPlaybooks, envVar: QueryPlaybooksComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/query-playbooks", v1Path: "/api/v1/query-playbooks",
			authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
			unconfMessage: "eshu-api: query playbooks compute is not configured",
		},
		budgetMessage: "eshu-api: the query playbooks compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneQueryPlaybooksResolve, envVar: QueryPlaybooksResolveComputeEnvVar,
			method: http.MethodPost, concretePath: "/api/v0/query-playbooks/resolve", v1Path: "/api/v1/query-playbooks/resolve",
			body: `{"playbook_id":"p1"}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
			unconfMessage: "eshu-api: query playbooks resolve compute is not configured",
		},
		budgetMessage: "eshu-api: the query playbooks resolve compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneRelationshipsCatalog, envVar: RelationshipsCatalogComputeEnvVar,
			method: http.MethodPost, concretePath: "/api/v0/relationships/catalog", v1Path: "/api/v1/relationships/catalog",
			body: `{}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
			unconfMessage: "eshu-api: relationships catalog compute is not configured",
		},
		budgetMessage: "eshu-api: the relationships catalog compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneRelationshipsEdges, envVar: RelationshipsEdgesComputeEnvVar,
			method: http.MethodPost, concretePath: "/api/v0/relationships/edges", v1Path: "/api/v1/relationships/edges",
			body: `{"scope_id":"s1"}`, authorize: authorizeD4SharedKey, denyMessage: d4FamilyDenyMessage,
			unconfMessage: "eshu-api: relationships edges compute is not configured",
		},
		budgetMessage: "eshu-api: the relationships edges compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneReportBundleCapture, envVar: ReportBundleCaptureComputeEnvVar,
			method: http.MethodPost, concretePath: "/api/v0/report/bundle/capture", v1Path: "/api/v1/report/bundle/capture",
			body: `{"surface":"x","target":"y","envelope":{}}`, authorize: authorizeLeafBSharedKey, denyMessage: leafbFamilyDenyMessage,
			unconfMessage: "eshu-api: report bundle capture compute is not configured",
		},
		budgetMessage: "eshu-api: the report bundle capture compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneReportBundleValidate, envVar: ReportBundleValidateComputeEnvVar,
			method: http.MethodPost, concretePath: "/api/v0/report/bundle/validate", v1Path: "/api/v1/report/bundle/validate",
			body: `{"bundle":{}}`, authorize: authorizeLeafBSharedKey, denyMessage: leafbFamilyDenyMessage,
			unconfMessage: "eshu-api: report bundle validate compute is not configured",
		},
		budgetMessage: "eshu-api: the report bundle validate compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneSemanticCodeHints, envVar: SemanticCodeHintsComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/semantic/code-hints", v1Path: "/api/v1/semantic/code-hints",
			authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage,
			unconfMessage: "eshu-api: semantic code hints compute is not configured",
		},
		budgetMessage: "eshu-api: the semantic code hints compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneSemanticDocumentationObservations, envVar: SemanticDocumentationObservationsComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/semantic/documentation-observations", v1Path: "/api/v1/semantic/documentation-observations",
			authorize: authorizeW8bNarrowSharedKey, denyMessage: w8bNarrowFamilyDenyMessage,
			unconfMessage: "eshu-api: semantic documentation observations compute is not configured",
		},
		budgetMessage: "eshu-api: the semantic documentation observations compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneWorkloadsContext, envVar: WorkloadsContextComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/workloads/wl-1/context", v1Path: "/api/v1/workloads/wl-1/context",
			authorize: authorizeEntitySharedKey, denyMessage: entityFamilyDenyMessage,
			unconfMessage: "eshu-api: workloads context compute is not configured",
		},
		budgetMessage: "eshu-api: the workloads context compute library did not answer within the request budget; retry",
	},
	{
		goal69WaveSeamCase: goal69WaveSeamCase{
			lane: WaveLaneWorkloadsStory, envVar: WorkloadsStoryComputeEnvVar,
			method: http.MethodGet, concretePath: "/api/v0/workloads/wl-1/story", v1Path: "/api/v1/workloads/wl-1/story",
			authorize: authorizeEntitySharedKey, denyMessage: entityFamilyDenyMessage,
			unconfMessage: "eshu-api: workloads story compute is not configured",
		},
		budgetMessage: "eshu-api: the workloads story compute library did not answer within the request budget; retry",
	},
}

func TestGoal69Batch2WaveSeams_FlagsAndParsing(t *testing.T) {
	t.Parallel()
	if len(goal69Batch2WaveSeamCases) != 16 {
		t.Fatalf("goal69Batch2WaveSeamCases len = %d, want 16", len(goal69Batch2WaveSeamCases))
	}
	for _, tc := range goal69Batch2WaveSeamCases {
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

func TestGoal69Batch2WaveSeams_FlagOffForwardsUnchanged(t *testing.T) {
	t.Parallel()
	for _, tc := range goal69Batch2WaveSeamCases {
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

func TestGoal69Batch2WaveSeams_FlagOnUnwiredFailClosedAndAuthBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range goal69Batch2WaveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			tel := NewTelemetry(nil)
			srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel).
				WithWaveCompute(tc.lane, true)
			h := srv.Handler(DefaultV0Sunset)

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
				assertBatch2Unconfigured503(t, accept, decoded, tc.unconfMessage)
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

			emptySrv := NewServer(core.URL, "").WithWaveCompute(tc.lane, true)
			rec := httptest.NewRecorder()
			emptySrv.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusUnauthorized || coreHits.Load() != 2 {
				t.Fatalf("empty apiKey status=%d hits=%d, want 401 and no core hit", rec.Code, coreHits.Load())
			}
		})
	}
}

func assertBatch2Unconfigured503(t *testing.T, accept string, decoded map[string]any, wantMsg string) {
	t.Helper()
	if accept == EnvelopeMIME {
		errObj, _ := decoded["error"].(map[string]any)
		if errObj["code"] != backendUnavailableCode || errObj["message"] != wantMsg {
			t.Errorf("envelope 503 = %v, want code=%s message=%q", errObj, backendUnavailableCode, wantMsg)
		}
		details, _ := errObj["details"].(map[string]any)
		if details["reason"] != reasonUnconfigured {
			t.Errorf("envelope details = %v, want reason=unconfigured", details)
		}
		return
	}
	if decoded["error_code"] != backendUnavailableCode || decoded["message"] != wantMsg {
		t.Errorf("plain 503 = %v, want error_code=%s message=%q", decoded, backendUnavailableCode, wantMsg)
	}
	details, _ := decoded["details"].(map[string]any)
	if details["reason"] != reasonUnconfigured {
		t.Errorf("plain details = %v, want reason=unconfigured", details)
	}
}

func TestGoal69Batch2WaveSeams_WiredHandlerReadyAndBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range goal69Batch2WaveSeamCases {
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

			srv.WithWaveComputeReady(tc.lane, false)
			unreadyRec := httptest.NewRecorder()
			h.ServeHTTP(unreadyRec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if unreadyRec.Code != http.StatusServiceUnavailable || !strings.Contains(unreadyRec.Body.String(), tc.unconfMessage) {
				t.Errorf("%s unready = %d %q, want 503 %q", tc.lane, unreadyRec.Code, unreadyRec.Body.String(), tc.unconfMessage)
			}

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
			if localHits.Load() != 3 || coreHits.Load() != 0 {
				t.Errorf("%s unexpected hits local=%d core=%d, want 3 and 0", tc.lane, localHits.Load(), coreHits.Load())
			}

			timeoutSrv := NewServer(core.URL, skeletonTestKey).
				WithWaveCompute(tc.lane, true).
				WithWaveComputeRequestBudget(tc.lane, 5*time.Millisecond).
				WithWaveComputeHandler(tc.lane, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					<-r.Context().Done()
				}))
			timeoutRec := httptest.NewRecorder()
			timeoutSrv.Handler(DefaultV0Sunset).ServeHTTP(timeoutRec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if timeoutRec.Code != http.StatusServiceUnavailable || timeoutRec.Header().Get("Retry-After") != "1" || !strings.Contains(timeoutRec.Body.String(), tc.budgetMessage) {
				t.Errorf("%s timeout = %d retry=%q %q, want 503 Retry-After=1 %q", tc.lane, timeoutRec.Code, timeoutRec.Header().Get("Retry-After"), timeoutRec.Body.String(), tc.budgetMessage)
			}
		})
	}
}
