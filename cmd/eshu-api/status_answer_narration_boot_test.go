// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

func serveBootGet(h http.Handler, key, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-ID", "narration-boot-parity")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func serveBootPost(h http.Handler, key, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", "narration-boot-parity")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var bootUpdatedAtPattern = regexp.MustCompile(`"updated_at":"([^"]+)"`)

func scrubBootUpdatedAt(t *testing.T, name, body string) string {
	t.Helper()
	return bootUpdatedAtPattern.ReplaceAllStringFunc(body, func(match string) string {
		sub := bootUpdatedAtPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		if _, err := time.Parse(time.RFC3339, sub[1]); err != nil {
			t.Errorf("%s: updated_at %q is not RFC3339: %v", name, sub[1], err)
		}
		return `"updated_at":"<RFC3339>"`
	})
}

func clearBootStatusAskEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		api.StatusComputeEnvVar,
		api.AskComputeEnvVar,
		api.CapabilitiesComputeEnvVar,
		askEnabledEnvVar,
		askNarrationEnabledEnvVar,
		askMaxIterationsEnvVar,
		askMaxToolCallsPerTurnVar,
		askProviderProfilesEnvVar,
		"LLM_ASK_API_KEY",
		"ESHU_API_ADMIN_READ_DSN",
		"ESHU_API_AUTH_READ_DSN",
		"ESHU_API_STATUS_READ_DSN",
		"ESHU_API_GRAPH_READ_URI",
		"ESHU_GRAPH_BACKEND",
	} {
		t.Setenv(k, "")
	}
}

func stubAskLLMServer(t *testing.T) *httptest.Server {
	t.Helper()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer boot-llm-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		for _, m := range req.Messages {
			if m.Role == "tool" {
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Capabilities verified in-process."},"finish_reason":"stop"}]}`)
				return
			}
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_capability_catalog","arguments":"{\"limit\":1}"}}]},"finish_reason":"tool_calls"}]}`)
	}))
	t.Cleanup(llm.Close)
	return llm
}

func oracleAnswerNarrationMux(t *testing.T, getenv func(string) string, key string) http.Handler {
	t.Helper()
	askRes := coreserve.BuildAsk(coreserve.AskDeps{
		Getenv:           askGateGetenv(getenv, discardLog()),
		InProcessHandler: http.NewServeMux(),
		APIKey:           key,
		Logger:           discardLog(),
	})
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    key,
		AuthEnforcementConfigured: true,
		NarrationPosture:          askRes.NarrationPosture(),
	})
	if err != nil {
		t.Fatalf("oracle NewCoreServeMux: %v", err)
	}
	return mux
}

// TestBootStatusAnswerNarrationAndAskMatrix verifies the Binding Arbiter
// Fork 2 boot wiring matrix:
//   - STATUS=0, ASK=0: BuildAsk skipped (0 calls); both routes relay.
//   - STATUS=1, ASK=0 (disabled & enabled env arms): BuildAsk runs once;
//     GET /api/v0|v1/status/answer-narration serves locally matching core's
//     NarrationPosture with zero core calls and zero pools; POST /api/v0/ask
//     keeps relaying to core.
//   - STATUS=0, ASK=1: BuildAsk runs once; GET /api/v0/status/answer-narration
//     relays to core (flag-OFF rollback); POST /api/v0/ask serves locally.
//   - STATUS=1, ASK=1: BuildAsk runs ONCE across both lanes; both routes
//     serve locally with zero core calls and zero pools.
func TestBootStatusAnswerNarrationAndAskMatrix(t *testing.T) {
	t.Run("status_off_ask_off_skips_build_ask", func(t *testing.T) {
		clearBootStatusAskEnv(t)
		core, hits := countingCore(t)
		var buildCalls atomic.Int32
		s := newServer(core.URL, "key", discardLog())
		s.buildAsk = func(deps coreserve.AskDeps) coreserve.AskResult {
			buildCalls.Add(1)
			return coreserve.BuildAsk(deps)
		}
		b, err := s.build()
		if err != nil {
			t.Fatalf("build() = %v", err)
		}
		if buildCalls.Load() != 0 {
			t.Fatalf("BuildAsk calls = %d, want 0 when both flags are OFF", buildCalls.Load())
		}
		if b.askBuild != nil {
			t.Errorf("b.askBuild = %+v, want nil when both flags are OFF", b.askBuild)
		}
		recStatus := serveBootGet(b.handler, "key", "/api/v0/status/answer-narration", "")
		if recStatus.Code != http.StatusOK || recStatus.Body.String() != `{"relayed":true}` {
			t.Errorf("status OFF = %d %q, want core relay", recStatus.Code, recStatus.Body.String())
		}
		recAsk := serveBootPost(b.handler, "key", "/api/v0/ask", `{"question":"hi"}`)
		if recAsk.Code != http.StatusOK || recAsk.Body.String() != `{"relayed":true}` {
			t.Errorf("ask OFF = %d %q, want core relay", recAsk.Code, recAsk.Body.String())
		}
		if hits.Load() != 2 {
			t.Errorf("core hits = %d, want 2", hits.Load())
		}
	})

	for _, tc := range []struct {
		name      string
		enabled   bool
		wantState string
	}{
		{"status_on_ask_off_disabled_env", false, "provider_unavailable"},
		{"status_on_ask_off_enabled_env", true, "available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearBootStatusAskEnv(t)
			t.Setenv(api.StatusComputeEnvVar, "1")
			t.Setenv(api.AskComputeEnvVar, "0")
			envMap := map[string]string{}
			if tc.enabled {
				llm := stubAskLLMServer(t)
				profilesJSON := fmt.Sprintf(
					`[{"profile_id":"boot-ask","provider_kind":"openai_compatible","model_id":"stub-model","endpoint_profile_id":%q,"source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"LLM_ASK_API_KEY"}}]`,
					llm.URL,
				)
				t.Setenv(askEnabledEnvVar, "true")
				t.Setenv(askNarrationEnabledEnvVar, "true")
				t.Setenv(askProviderProfilesEnvVar, profilesJSON)
				t.Setenv("LLM_ASK_API_KEY", "boot-llm-secret")
				envMap[askEnabledEnvVar] = "true"
				envMap[askNarrationEnabledEnvVar] = "true"
				envMap[askProviderProfilesEnvVar] = profilesJSON
				envMap["LLM_ASK_API_KEY"] = "boot-llm-secret"
			}

			core, hits := countingCore(t)
			var buildCalls atomic.Int32
			s := newServer(core.URL, "key", discardLog())
			s.buildAsk = func(deps coreserve.AskDeps) coreserve.AskResult {
				buildCalls.Add(1)
				return coreserve.BuildAsk(deps)
			}
			b, err := s.build()
			if err != nil {
				t.Fatalf("build() = %v", err)
			}
			if buildCalls.Load() != 1 {
				t.Fatalf("BuildAsk calls = %d, want 1", buildCalls.Load())
			}
			if len(b.pools) != 0 {
				t.Errorf("opened pools = %d, want 0 (no DB/Graph needed)", len(b.pools))
			}

			oracle := oracleAnswerNarrationMux(t, bootEnv(envMap), "key")
			for _, in := range []struct{ target, accept string }{
				{"/api/v0/status/answer-narration", ""},
				{"/api/v0/status/answer-narration", api.EnvelopeMIME},
				{"/api/v1/status/answer-narration", ""},
				{"/api/v1/status/answer-narration", api.EnvelopeMIME},
			} {
				got := serveBootGet(b.handler, "key", in.target, in.accept)
				wantTarget := strings.Replace(in.target, "/api/v1/", "/api/v0/", 1)
				want := serveBootGet(oracle, "key", wantTarget, in.accept)
				if got.Code != http.StatusOK || want.Code != http.StatusOK {
					t.Fatalf("%s (%s): got=%d want=%d", in.target, in.accept, got.Code, want.Code)
				}
				gotBody := scrubBootUpdatedAt(t, in.target+" got", got.Body.String())
				wantBody := scrubBootUpdatedAt(t, in.target+" want", want.Body.String())
				if gotBody != wantBody {
					t.Errorf("%s (%s): body mismatch\ngot  %q\nwant %q", in.target, in.accept, gotBody, wantBody)
				}
				if in.accept == "" {
					var parsed struct {
						State string `json:"state"`
					}
					if err := json.Unmarshal(got.Body.Bytes(), &parsed); err != nil {
						t.Fatalf("decode %s: %v", in.target, err)
					}
					if parsed.State != tc.wantState {
						t.Errorf("%s state = %q, want %q", in.target, parsed.State, tc.wantState)
					}
				}
			}
			if hits.Load() != 0 {
				t.Errorf("after status reads: core hits = %d, want 0", hits.Load())
			}

			// POST /api/v0/ask MUST still relay when ASK=0.
			recAsk := serveBootPost(b.handler, "key", "/api/v0/ask", `{"question":"hi"}`)
			if recAsk.Code != http.StatusOK || recAsk.Body.String() != `{"relayed":true}` || hits.Load() != 1 {
				t.Errorf("ASK=0 POST /api/v0/ask = %d %q (core hits=%d), want core relay with 1 hit",
					recAsk.Code, recAsk.Body.String(), hits.Load())
			}
		})
	}

	t.Run("status_off_ask_on_relays_status_serves_ask_locally", func(t *testing.T) {
		clearBootStatusAskEnv(t)
		t.Setenv(api.StatusComputeEnvVar, "0")
		t.Setenv(api.AskComputeEnvVar, "1")
		core, hits := countingCore(t)
		var buildCalls atomic.Int32
		s := newServer(core.URL, "key", discardLog())
		s.buildAsk = func(deps coreserve.AskDeps) coreserve.AskResult {
			buildCalls.Add(1)
			return coreserve.BuildAsk(deps)
		}
		b, err := s.build()
		if err != nil {
			t.Fatalf("build() = %v", err)
		}
		if buildCalls.Load() != 1 {
			t.Fatalf("BuildAsk calls = %d, want 1", buildCalls.Load())
		}
		recStatus := serveBootGet(b.handler, "key", "/api/v0/status/answer-narration", "")
		if recStatus.Code != http.StatusOK || recStatus.Body.String() != `{"relayed":true}` || hits.Load() != 1 {
			t.Errorf("STATUS=0 answer-narration = %d %q (hits=%d), want core relay",
				recStatus.Code, recStatus.Body.String(), hits.Load())
		}
		recAsk := serveBootPost(b.handler, "key", "/api/v0/ask", `{"question":"hi"}`)
		if recAsk.Code != http.StatusServiceUnavailable || hits.Load() != 1 {
			t.Errorf("ASK=1 default-off POST /api/v0/ask = %d %q (hits=%d), want local 503 and no extra core hit",
				recAsk.Code, recAsk.Body.String(), hits.Load())
		}
	})

	t.Run("status_on_ask_on_single_build_ask_zero_core_calls", func(t *testing.T) {
		clearBootStatusAskEnv(t)
		llm := stubAskLLMServer(t)
		profilesJSON := fmt.Sprintf(
			`[{"profile_id":"boot-ask","provider_kind":"openai_compatible","model_id":"stub-model","endpoint_profile_id":%q,"source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"LLM_ASK_API_KEY"}}]`,
			llm.URL,
		)
		t.Setenv(api.StatusComputeEnvVar, "1")
		t.Setenv(api.AskComputeEnvVar, "1")
		t.Setenv(api.CapabilitiesComputeEnvVar, "1")
		t.Setenv(askEnabledEnvVar, "true")
		t.Setenv(askNarrationEnabledEnvVar, "true")
		t.Setenv(askProviderProfilesEnvVar, profilesJSON)
		t.Setenv("LLM_ASK_API_KEY", "boot-llm-secret")

		core, hits := countingCore(t)
		var buildCalls atomic.Int32
		s := newServer(core.URL, "key", discardLog())
		s.buildAsk = func(deps coreserve.AskDeps) coreserve.AskResult {
			buildCalls.Add(1)
			return coreserve.BuildAsk(deps)
		}
		b, err := s.build()
		if err != nil {
			t.Fatalf("build() = %v", err)
		}
		if buildCalls.Load() != 1 {
			t.Fatalf("BuildAsk calls = %d, want 1 across both STATUS=1 and ASK=1", buildCalls.Load())
		}
		if len(b.pools) != 0 {
			t.Errorf("opened pools = %d, want 0", len(b.pools))
		}

		for _, target := range []string{"/api/v0/status/answer-narration", "/api/v1/status/answer-narration"} {
			recStatus := serveBootGet(b.handler, "key", target, "")
			if recStatus.Code != http.StatusOK {
				t.Fatalf("%s = %d %q, want 200", target, recStatus.Code, recStatus.Body.String())
			}
			var parsed struct {
				State                  string `json:"state"`
				ProviderConfigured     bool   `json:"provider_configured"`
				ProviderTrafficEnabled bool   `json:"provider_traffic_enabled"`
			}
			if err := json.Unmarshal(recStatus.Body.Bytes(), &parsed); err != nil {
				t.Fatalf("decode %s: %v", target, err)
			}
			if parsed.State != "available" || !parsed.ProviderConfigured || !parsed.ProviderTrafficEnabled {
				t.Errorf("%s posture = %+v, want available/true/true", target, parsed)
			}
		}

		recAsk := serveBootPost(b.handler, "key", "/api/v0/ask", `{"question":"what capabilities exist?"}`)
		if recAsk.Code != http.StatusOK {
			t.Fatalf("POST /api/v0/ask = %d %q, want 200", recAsk.Code, recAsk.Body.String())
		}
		if hits.Load() != 0 {
			t.Errorf("core hits = %d, want 0 across both status and ask", hits.Load())
		}
	})
}

// TestBootStatusAnswerNarrationCollisionGuardFailsClosed pins that when
// STATUS=1, ASK=0 and credential_source.handle collides with a blocked
// env var (ESHU_API_KEY, populated in the process env), askGateGetenv
// rejects it so BuildAsk fails closed and GET /api/v0/status/answer-narration
// reports provider_configured=false, state=provider_unavailable with zero
// core calls.
func TestBootStatusAnswerNarrationCollisionGuardFailsClosed(t *testing.T) {
	clearBootStatusAskEnv(t)
	t.Setenv(api.StatusComputeEnvVar, "1")
	t.Setenv(api.AskComputeEnvVar, "0")
	t.Setenv(askEnabledEnvVar, "true")
	t.Setenv(askNarrationEnabledEnvVar, "true")
	t.Setenv("ESHU_API_KEY", "leak-me-go-test")
	t.Setenv(askProviderProfilesEnvVar, `[{"profile_id":"p1","provider_kind":"openai_compatible","model_id":"m1","endpoint_profile_id":"http://127.0.0.1:1","source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"ESHU_API_KEY"}}]`)

	core, hits := countingCore(t)
	b, err := newServer(core.URL, "key", discardLog()).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	rec := serveBootGet(b.handler, "key", "/api/v0/status/answer-narration", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var parsed struct {
		State              string `json:"state"`
		ProviderConfigured bool   `json:"provider_configured"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if parsed.State != "provider_unavailable" || parsed.ProviderConfigured {
		t.Errorf("collision posture = %+v, want provider_unavailable / configured=false", parsed)
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestAskBuilderFallbackAndNilBuilder pins default builder fallback paths
// and confirms that any fallback construction inside applyStatusComputeWithAsk
// or applyAskComputeBuilt invokes the injected builder hook rather than an
// uncounted coreserve.BuildAsk call.
func TestAskBuilderFallbackAndNilBuilder(t *testing.T) {
	t.Parallel()

	s := &server{}
	if s.askBuilder() == nil {
		t.Fatal("askBuilder() = nil, want coreserve.BuildAsk fallback")
	}
	if got := buildAskOnceWith(bootEnv(nil), "key", nil, nil); got != nil {
		t.Fatalf("both flags OFF: got %+v, want nil", got)
	}
	got := buildAskOnceWith(bootEnv(map[string]string{api.StatusComputeEnvVar: "1"}), "key", nil, nil)
	if got == nil || !got.built || got.result.NarrationPosture() == nil {
		t.Fatalf("STATUS=1 nil builder fallback: got %+v, want built askBootBuild with NarrationPosture", got)
	}

	var statusFallbackCalls atomic.Int32
	srvStatus := api.NewServer("http://core.invalid", "key")
	err := applyStatusComputeWithAsk(
		srvStatus,
		bootEnv(map[string]string{api.StatusComputeEnvVar: "1"}),
		"key",
		nil,
		nil,
		nil,
		nil,
		func(deps coreserve.AskDeps) coreserve.AskResult {
			statusFallbackCalls.Add(1)
			return coreserve.BuildAsk(deps)
		},
		discardLog(),
	)
	if err != nil {
		t.Fatalf("applyStatusComputeWithAsk fallback = %v", err)
	}
	if statusFallbackCalls.Load() != 1 {
		t.Errorf("applyStatusComputeWithAsk nil-askBuild builder calls = %d, want 1", statusFallbackCalls.Load())
	}

	var askFallbackCalls atomic.Int32
	srvAsk := api.NewServer("http://core.invalid", "key")
	deferred := applyAskComputeBuilt(
		srvAsk,
		bootEnv(map[string]string{api.AskComputeEnvVar: "1"}),
		"key",
		nil,
		func(deps coreserve.AskDeps) coreserve.AskResult {
			askFallbackCalls.Add(1)
			return coreserve.BuildAsk(deps)
		},
		discardLog(),
	)
	if deferred == nil {
		t.Fatal("applyAskComputeBuilt fallback returned nil deferredHandler")
	}
	if askFallbackCalls.Load() != 1 {
		t.Errorf("applyAskComputeBuilt nil-built builder calls = %d, want 1", askFallbackCalls.Load())
	}
}
