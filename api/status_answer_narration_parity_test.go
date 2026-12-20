// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #282 differential parity (eshu-hq/eshu-api#282, epic #69):
// GET /api/v0/status/answer-narration (and /api/v1/status/answer-narration)
// dest flag-ON (with DB=nil, Graph=nil, storeReady=false, graphReady=false)
// vs the pinned coreserve library mux standalone, and vs the flag-OFF W8a
// forward from a core origin running that same mux.
//
// Env arms cover:
//   - disabled/unavailable (ESHU_ASK_ENABLED unset)
//   - ask enabled, narration disabled (ESHU_ASK_ENABLED=true,
//     ESHU_ASK_NARRATION_ENABLED=false, valid agent_reasoning profile)
//   - enabled/configured (ESHU_ASK_ENABLED=true,
//     ESHU_ASK_NARRATION_ENABLED=true, valid agent_reasoning profile)

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

var answerNarrationParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"plain", "/api/v0/status/answer-narration", ""},
	{"envelope", "/api/v0/status/answer-narration", EnvelopeMIME},
	{"trailing slash", "/api/v0/status/answer-narration/", ""},
	{"v1 alias", "/api/v1/status/answer-narration", ""},
	{"v1 envelope", "/api/v1/status/answer-narration", EnvelopeMIME},
	{"with query", "/api/v0/status/answer-narration?ignored=1", ""},
}

const answerNarrationTestProfile = `[{"profile_id":"p1","provider_kind":"openai_compatible","model_id":"m1","endpoint_profile_id":"http://127.0.0.1:1","source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"LLM_ASK_API_KEY"}}]`

var answerNarrationEnvArms = []struct {
	name                   string
	wantState              string
	wantProviderConfigured bool
	wantTrafficEnabled     bool
	vars                   map[string]string
}{
	{
		name:                   "disabled unavailable",
		wantState:              "provider_unavailable",
		wantProviderConfigured: false,
		wantTrafficEnabled:     false,
		vars:                   nil,
	},
	{
		name:                   "ask enabled narration disabled",
		wantState:              "provider_unavailable",
		wantProviderConfigured: true,
		wantTrafficEnabled:     false,
		vars: map[string]string{
			"ESHU_ASK_ENABLED":                     "true",
			"ESHU_ASK_NARRATION_ENABLED":           "false",
			"ESHU_SEMANTIC_PROVIDER_PROFILES_JSON": answerNarrationTestProfile,
			"LLM_ASK_API_KEY":                      "test-llm-secret",
		},
	},
	{
		name:                   "enabled configured",
		wantState:              "available",
		wantProviderConfigured: true,
		wantTrafficEnabled:     true,
		vars: map[string]string{
			"ESHU_ASK_ENABLED":                     "true",
			"ESHU_ASK_NARRATION_ENABLED":           "true",
			"ESHU_SEMANTIC_PROVIDER_PROFILES_JSON": answerNarrationTestProfile,
			"LLM_ASK_API_KEY":                      "test-llm-secret",
		},
	},
}

func statusAnswerNarrationLibraryMux(t testing.TB, vars map[string]string) http.Handler {
	t.Helper()
	discard := slog.New(slog.DiscardHandler)
	getenv := func(key string) string { return vars[key] }
	askRes := coreserve.BuildAsk(coreserve.AskDeps{
		Getenv:           getenv,
		InProcessHandler: http.NewServeMux(),
		APIKey:           skeletonTestKey,
		Logger:           discard,
	})
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		NarrationPosture:          askRes.NarrationPosture(),
		Logger:                    discard,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

var updatedAtPattern = regexp.MustCompile(`"updated_at":"([^"]+)"`)

func scrubUpdatedAt(t *testing.T, name, body string) string {
	t.Helper()
	return updatedAtPattern.ReplaceAllStringFunc(body, func(match string) string {
		sub := updatedAtPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		if _, err := time.Parse(time.RFC3339, sub[1]); err != nil {
			t.Errorf("%s: updated_at %q is not RFC3339: %v", name, sub[1], err)
		}
		return `"updated_at":"<RFC3339>"`
	})
}

func assertAnswerNarrationParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	gotBody := scrubUpdatedAt(t, name+" got", got.Body.String())
	wantBody := scrubUpdatedAt(t, name+" want", want.Body.String())
	if gotBody != wantBody {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, gotBody, wantBody)
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || scannerParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

// TestStatusAnswerNarrationParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux across all
// narration env arms, with storeReady=false and graphReady=false.
func TestStatusAnswerNarrationParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	for _, arm := range answerNarrationEnvArms {
		library := statusAnswerNarrationLibraryMux(t, arm.vars)
		standaloneLibrary := statusAnswerNarrationLibraryMux(t, arm.vars)
		srv, handler, core := statusServer(t, library, false, nil)
		standalone := deprecationHeadersMiddleware(
			v1PrefixAliasMiddleware(srv.instrumented(viaNative, standaloneLibrary)), DefaultV0Sunset)
		for _, in := range answerNarrationParityInputs {
			want := serveScannerIdentical(standalone, in.target, in.accept)
			got := serveScannerIdentical(handler, in.target, in.accept)
			assertAnswerNarrationParity(t, arm.name+" "+in.name, got, want)
			if in.name == "plain" {
				var payload struct {
					State                  string `json:"state"`
					ProviderConfigured     bool   `json:"provider_configured"`
					ProviderTrafficEnabled bool   `json:"provider_traffic_enabled"`
				}
				if err := json.Unmarshal(got.Body.Bytes(), &payload); err != nil {
					t.Fatalf("%s: decode body: %v (%q)", arm.name, err, got.Body.String())
				}
				if payload.State != arm.wantState ||
					payload.ProviderConfigured != arm.wantProviderConfigured ||
					payload.ProviderTrafficEnabled != arm.wantTrafficEnabled {
					t.Errorf("%s: posture = %+v, want state=%q configured=%v traffic=%v (body=%q)",
						arm.name, payload, arm.wantState, arm.wantProviderConfigured, arm.wantTrafficEnabled, got.Body.String())
				}
			}
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", arm.name, core.hits)
		}
	}
}

// TestStatusAnswerNarrationParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusAnswerNarrationParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	for _, arm := range answerNarrationEnvArms {
		library := statusAnswerNarrationLibraryMux(t, arm.vars)
		standaloneLibrary := statusAnswerNarrationLibraryMux(t, arm.vars)
		srv := NewServer(skeletonTestKey).WithStatusLibrary(library)
		handler := srv.Handler(DefaultV0Sunset)
		standalone := deprecationHeadersMiddleware(
			v1PrefixAliasMiddleware(srv.instrumented(viaNative, standaloneLibrary)), DefaultV0Sunset)
		for _, in := range answerNarrationParityInputs {
			srv.WithStatusCompute(false)
			off := serveScannerIdentical(handler, in.target, in.accept)
			if off.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
			}
			assertBackendUnavailable(t, off)
			want := serveScannerIdentical(standalone, in.target, in.accept)
			srv.WithStatusCompute(true)
			got := serveScannerIdentical(handler, in.target, in.accept)
			assertAnswerNarrationParity(t, arm.name+" "+in.name, got, want)
		}
	}
}

// TestStatusAnswerNarrationOnUsesNoDefaultClient pins zero default-client
// calls on the real-library serve. Not parallel: swaps DefaultTransport.
func TestStatusAnswerNarrationOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := statusAnswerNarrationLibraryMux(t, answerNarrationEnvArms[2].vars)
	_, handler, core := statusServer(t, library, false, nil)
	for _, in := range answerNarrationParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
