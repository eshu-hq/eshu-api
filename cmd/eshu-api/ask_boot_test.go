// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

func bootServeAsk(srv *api.Server, key, target, body, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-ID", "ask-boot-parity")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyAskComputeOffReadsOnlyFlag pins the dark default: flag OFF
// reads ONLY ESHU_API_ASK_COMPUTE, returns nil deferredHandler, builds
// nothing, and keeps the core forward byte-identical.
func TestApplyAskComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{
		api.AskComputeEnvVar:      "",
		askEnabledEnvVar:          "true",
		"ESHU_API_KEY":            "secret",
		"LLM_ASK_API_KEY":         "llm-secret",
		askProviderProfilesEnvVar: `[{"profile_id":"x"}]`,
	}}
	srv := api.NewServer(core.URL, "key")
	deferred := applyAskCompute(srv, env.get, "key", nil)
	if deferred != nil {
		t.Fatal("OFF: applyAskCompute returned non-nil deferredHandler")
	}
	for _, key := range env.read {
		if key != api.AskComputeEnvVar {
			t.Errorf("OFF read %q; only %s may be read", key, api.AskComputeEnvVar)
		}
	}
	rec := bootServeAsk(srv, "key", "/api/v0/ask", `{"question":"hi"}`, "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits.Load() != 1 {
		t.Errorf("OFF serve = %d %q with %d core hits, want relayed core answer",
			rec.Code, rec.Body.String(), hits.Load())
	}
}

// TestApplyAskComputeOnDefaultOffParity pins flag ON with
// ESHU_ASK_ENABLED unset: attaches core's Ask handler, serves core's
// exact default-off 503 JSON locally with zero core hits, and never
// reads non-allowlisted environment variables.
func TestApplyAskComputeOnDefaultOffParity(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{
		api.AskComputeEnvVar:         "true",
		"ESHU_API_KEY":               "super-secret-key",
		"ESHU_API_FINDINGS_READ_DSN": "postgres://secret",
		"PGPASSWORD":                 "pg-secret",
		"DATABASE_URL":               "postgres://db",
		"OTEL_EXPORTER_OTLP_HEADERS": "auth=secret",
	}}
	srv := api.NewServer(core.URL, "key")
	deferred := applyAskCompute(srv, env.get, "key", nil)
	if deferred == nil {
		t.Fatal("ON: applyAskCompute returned nil deferredHandler")
	}
	h := srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	deferred.set(h)

	want := coreserve.BuildAsk(coreserve.AskDeps{
		Getenv: func(string) string { return "" },
		Logger: discardLog(),
	}).Handler
	wantReq := httptest.NewRequest(http.MethodPost, "/api/v0/ask", strings.NewReader(`{"question":"hi"}`))
	wantRec := httptest.NewRecorder()
	want.ServeHTTP(wantRec, wantReq)

	got := bootServeAsk(srv, "key", "/api/v0/ask", `{"question":"hi"}`, "")
	if got.Code != http.StatusServiceUnavailable || got.Body.String() != wantRec.Body.String() {
		t.Errorf("ON default-off = %d %q, want %d %q",
			got.Code, got.Body.String(), wantRec.Code, wantRec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
	for _, k := range env.read {
		if k == api.AskComputeEnvVar {
			continue
		}
		if _, ok := askStaticEnvAllowlist[k]; !ok {
			t.Errorf("ON default-off read non-allowlisted env var %q", k)
		}
	}
}

// TestAskGateGetenvAllowlistAndCollisionGuard verifies that
// askGateGetenv permits only the 5 static Ask keys plus at most 1
// collision-guarded credential Handle, rejecting every runtime secret,
// DSN, flag, cloud credential, or malformed env var name.
func TestAskGateGetenvAllowlistAndCollisionGuard(t *testing.T) {
	t.Parallel()

	if got := askGateGetenv(nil, discardLog())(askEnabledEnvVar); got != "" {
		t.Errorf("nil getenv = %q, want empty", got)
	}

	makeProfile := func(kind, handle string, envelope bool) string {
		item := fmt.Sprintf(
			`{"profile_id":"p1","provider_kind":"openai_compatible","model_id":"m1","endpoint_profile_id":"http://127.0.0.1:1","source_classes":["agent_reasoning"],"credential_source":{"kind":%q,"handle":%q}}`,
			kind, handle,
		)
		if envelope {
			return `{"profiles":[` + item + `]}`
		}
		return `[` + item + `]`
	}

	// Valid custom handle in both array and envelope JSON forms.
	for _, envelope := range []bool{false, true} {
		env := &recordingEnv{vars: map[string]string{
			askEnabledEnvVar:          "true",
			askNarrationEnabledEnvVar: "true",
			askMaxIterationsEnvVar:    "8",
			askMaxToolCallsPerTurnVar: "4",
			askProviderProfilesEnvVar: makeProfile("environment_variable", "LLM_ASK_API_KEY", envelope),
			"LLM_ASK_API_KEY":         "good-llm-secret",
			"ESHU_API_KEY":            "must-not-read",
			"PGPASSWORD":              "must-not-read",
			"OTHER_SECRET":            "must-not-read",
		}}
		gated := askGateGetenv(env.get, discardLog())
		for k, want := range map[string]string{
			askEnabledEnvVar:          "true",
			askNarrationEnabledEnvVar: "true",
			askMaxIterationsEnvVar:    "8",
			askMaxToolCallsPerTurnVar: "4",
			"LLM_ASK_API_KEY":         "good-llm-secret",
			"ESHU_API_KEY":            "",
			"PGPASSWORD":              "",
			"OTHER_SECRET":            "",
		} {
			if got := gated(k); got != want {
				t.Errorf("envelope=%v gated(%q) = %q, want %q", envelope, k, got, want)
			}
		}
		for _, r := range env.read {
			if r == "ESHU_API_KEY" || r == "PGPASSWORD" || r == "OTHER_SECRET" {
				t.Errorf("envelope=%v underlying getenv was called for forbidden key %q", envelope, r)
			}
		}
	}

	// Collision guard rejection matrix: every forbidden/malformed handle
	// (including all 5 static Ask keys) must return "" and fail
	// coreserve.BuildAsk closed to default-off 503.
	rejectedHandles := []string{
		askEnabledEnvVar,
		askNarrationEnabledEnvVar,
		askMaxIterationsEnvVar,
		askMaxToolCallsPerTurnVar,
		askProviderProfilesEnvVar,
		"ESHU_API_KEY",
		"ESHU_API_FINDINGS_READ_DSN",
		"eshu_api_key",
		"PGPASSWORD",
		"PGHOST",
		"DATABASE_URL",
		"DB_PASSWORD",
		"POSTGRES_PASSWORD",
		"NEO4J_PASSWORD",
		"OTEL_EXPORTER_OTLP_HEADERS",
		"AWS_SECRET_ACCESS_KEY",
		"AZURE_CLIENT_SECRET",
		"GCP_PROJECT",
		"GOOGLE_APPLICATION_CREDENTIALS",
		"GITHUB_TOKEN",
		"GH_TOKEN",
		"KUBERNETES_SERVICE_HOST",
		"VAULT_TOKEN",
		"SSH_AUTH_SOCK",
		"LD_PRELOAD",
		"TLS_KEY",
		"SSL_CERT_FILE",
		"PATH",
		"HOME",
		"HTTP_PROXY",
		"",
		"BAD NAME",
		"FOO=BAR",
		"1INVALID",
	}
	for _, handle := range rejectedHandles {
		t.Run("reject_"+handle, func(t *testing.T) {
			t.Parallel()
			var logBuf bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logBuf, nil))
			vars := map[string]string{
				askEnabledEnvVar:          "true",
				askNarrationEnabledEnvVar: "true",
				askMaxIterationsEnvVar:    "8",
				askMaxToolCallsPerTurnVar: "4",
				askProviderProfilesEnvVar: makeProfile("environment_variable", handle, false),
			}
			if _, isStatic := askStaticEnvAllowlist[handle]; !isStatic {
				vars[handle] = "sensitive-value-never-leak"
			}
			gated := askGateGetenv(bootEnv(vars), log)
			// End-to-end: coreserve.BuildAsk must fail closed to default-off 503.
			res := coreserve.BuildAsk(coreserve.AskDeps{
				Getenv: gated,
				Logger: discardLog(),
			})
			if res.AdapterReady() {
				t.Errorf("handle %q: BuildAsk.AdapterReady() = true, want false", handle)
			}
			rec := httptest.NewRecorder()
			res.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v0/ask", strings.NewReader(`{"question":"hi"}`)))
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("handle %q: BuildAsk handler status = %d, want 503 (body=%q)", handle, rec.Code, rec.Body.String())
			}
			if got := gated(handle); got != "" {
				t.Errorf("gated(%q) = %q, want empty (rejected)", handle, got)
			}
			if !strings.Contains(logBuf.String(), "collision guard") {
				t.Errorf("expected collision guard warn log, got %q", logBuf.String())
			}
			if strings.Contains(logBuf.String(), "sensitive-value-never-leak") {
				t.Errorf("log leaked credential value: %q", logBuf.String())
			}
		})
	}

	// Non-env-var credential kinds, non-agent profiles, and malformed JSON.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"malformed array", `[bad`},
		{"malformed object", `{bad`},
		{"non-agent profile", `[{"profile_id":"doc","source_classes":["documentation"],"credential_source":{"kind":"environment_variable","handle":"DOC_KEY"}}]`},
		{"workload identity", makeProfile("cloud_workload_identity", "", false)},
	} {
		if h, rh, rej := resolveAllowedAskCredentialHandle(tc.raw); h != "" || rh != "" || rej {
			t.Errorf("%s: got (%q, %q, %v), want (\"\", \"\", false)", tc.name, h, rh, rej)
		}
	}
}

// TestDeferredHandlerBeforeAndAfterSet pins fail-closed 503 before set
// and clean delegation after set.
func TestDeferredHandlerBeforeAndAfterSet(t *testing.T) {
	t.Parallel()

	d := &deferredHandler{}
	d.set(nil)
	rec := httptest.NewRecorder()
	d.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("before set: status = %d, want 503", rec.Code)
	}

	d.set(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("delegated"))
	}))
	rec2 := httptest.NewRecorder()
	d.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil))
	if rec2.Code != http.StatusOK || rec2.Body.String() != "delegated" {
		t.Fatalf("after set: got %d %q, want 200 delegated", rec2.Code, rec2.Body.String())
	}
}

// TestBootAskComputeOnOpensZeroPoolsAndDispatchesInProcess drives
// server.build() with ESHU_API_ASK_COMPUTE=1, ESHU_API_CAPABILITIES_COMPUTE=1,
// and an enabled stub OpenAI-compatible LLM using LLM_ASK_API_KEY,
// proving zero PG/Neo4j pools open and inner MCP tool calls dispatch
// in-process through b.handler with zero core-origin calls.
func TestBootAskComputeOnOpensZeroPoolsAndDispatchesInProcess(t *testing.T) {
	core, hits := countingCore(t)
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
				if strings.Contains(m.Content, "capability call failed") ||
					!strings.Contains(m.Content, `"supported":true`) ||
					!strings.Contains(m.Content, "capabilities") {
					http.Error(w, "invalid tool result: "+m.Content, http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Capabilities loaded in-process."},"finish_reason":"stop"}]}`)
				return
			}
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_capability_catalog","arguments":"{\"limit\":1}"}}]},"finish_reason":"tool_calls"}]}`)
	}))
	t.Cleanup(llm.Close)

	profilesJSON := fmt.Sprintf(
		`[{"profile_id":"boot-ask","provider_kind":"openai_compatible","model_id":"stub-model","endpoint_profile_id":%q,"source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"LLM_ASK_API_KEY"}}]`,
		llm.URL,
	)
	t.Setenv(api.AskComputeEnvVar, "1")
	t.Setenv(api.CapabilitiesComputeEnvVar, "1")
	t.Setenv(askEnabledEnvVar, "true")
	t.Setenv(askProviderProfilesEnvVar, profilesJSON)
	t.Setenv("LLM_ASK_API_KEY", "boot-llm-secret")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	b, err := newServer(core.URL, "key", discardLog()).build()
	if err != nil {
		t.Fatalf("build() = %v, want nil", err)
	}
	if len(b.pools) != 0 {
		t.Errorf("opened pools = %d, want 0 (ask has zero PG/Neo4j cost)", len(b.pools))
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v0/ask", strings.NewReader(`{"question":"what capabilities exist?"}`))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("boot ask = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var payload struct {
		QueryTrace []struct {
			Tool      string `json:"tool"`
			Supported bool   `json:"supported"`
			Err       string `json:"err"`
		} `json:"query_trace"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode boot ask JSON: %v (body=%q)", err, rec.Body.String())
	}
	if len(payload.QueryTrace) == 0 ||
		payload.QueryTrace[0].Tool != "get_capability_catalog" ||
		!payload.QueryTrace[0].Supported ||
		payload.QueryTrace[0].Err != "" {
		t.Errorf("boot ask query_trace = %+v, want get_capability_catalog supported=true err=\"\"", payload.QueryTrace)
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestAskBootConcurrencyRaceSafety exercises concurrent access under
// -race for both deferredHandler (ServeHTTP vs set) and askGateGetenv
// (concurrent allowlist + lazy once.Do handle resolution).
func TestAskBootConcurrencyRaceSafety(t *testing.T) {
	t.Parallel()

	t.Run("deferredHandler_ServeHTTP_races_set", func(t *testing.T) {
		t.Parallel()
		d := &deferredHandler{}
		const workers = 32
		const iters = 50
		start := make(chan struct{})
		var wg sync.WaitGroup
		var saw503, saw200 atomic.Int64
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for range iters {
					rec := httptest.NewRecorder()
					d.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil))
					switch rec.Code {
					case http.StatusServiceUnavailable:
						saw503.Add(1)
					case http.StatusOK:
						if rec.Body.String() != "delegated" {
							t.Errorf("delegated body = %q, want delegated", rec.Body.String())
						}
						saw200.Add(1)
					default:
						t.Errorf("unexpected status = %d", rec.Code)
					}
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			d.set(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("delegated"))
			}))
		}()
		close(start)
		wg.Wait()
		if saw503.Load()+saw200.Load() != workers*iters {
			t.Errorf("observed %d responses, want %d", saw503.Load()+saw200.Load(), workers*iters)
		}
		finalRec := httptest.NewRecorder()
		d.ServeHTTP(finalRec, httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil))
		if finalRec.Code != http.StatusOK || finalRec.Body.String() != "delegated" {
			t.Errorf("post-set ServeHTTP = %d %q, want 200 delegated", finalRec.Code, finalRec.Body.String())
		}
	})

	t.Run("askGateGetenv_concurrent_calls", func(t *testing.T) {
		t.Parallel()
		validVars := map[string]string{
			askEnabledEnvVar:          "true",
			askProviderProfilesEnvVar: `[{"profile_id":"p1","source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"LLM_ASK_API_KEY"}}]`,
			"LLM_ASK_API_KEY":         "good-secret",
			"ESHU_API_KEY":            "forbidden-secret",
		}
		var forbiddenReads atomic.Int64
		validGated := askGateGetenv(func(k string) string {
			if k == "ESHU_API_KEY" {
				forbiddenReads.Add(1)
			}
			return validVars[k]
		}, discardLog())
		rejectedVars := map[string]string{
			askEnabledEnvVar:          "true",
			askProviderProfilesEnvVar: `[{"profile_id":"p1","source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"ESHU_ASK_ENABLED"}}]`,
		}
		rejectedGated := askGateGetenv(bootEnv(rejectedVars), discardLog())

		const workers = 32
		const iters = 50
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for range iters {
					if got := validGated(askEnabledEnvVar); got != "true" {
						t.Errorf("validGated(ESHU_ASK_ENABLED) = %q, want true", got)
					}
					if got := validGated("LLM_ASK_API_KEY"); got != "good-secret" {
						t.Errorf("validGated(LLM_ASK_API_KEY) = %q, want good-secret", got)
					}
					if got := validGated("ESHU_API_KEY"); got != "" {
						t.Errorf("validGated(ESHU_API_KEY) = %q, want empty", got)
					}
					if got := rejectedGated(askEnabledEnvVar); got != "" {
						t.Errorf("rejectedGated(ESHU_ASK_ENABLED) = %q, want empty", got)
					}
				}
			}()
		}
		close(start)
		wg.Wait()
		if forbiddenReads.Load() != 0 {
			t.Errorf("forbiddenReads = %d, want 0", forbiddenReads.Load())
		}
	})
}
