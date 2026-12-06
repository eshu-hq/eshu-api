// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Ask #338 differential parity, SSE streaming, in-process MCP tool
// dispatch, and per-request write-deadline proofs
// (docs/decisions/ask-census.md).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestAskStatusWriterDeadlinesAndFlush pins askStatusWriter's write
// deadline lifecycle (cleared before ServeHTTP, bounded around Write
// and Flush, cleared between chunks, restored on return) and Unwrap.
func TestAskStatusWriterDeadlinesAndFlush(t *testing.T) {
	t.Parallel()

	dw := &deadlineRecordingWriter{ResponseRecorder: httptest.NewRecorder()}
	sw := newAskStatusWriter(dw, 2*time.Second)

	if sw.Unwrap() != dw {
		t.Fatal("askStatusWriter.Unwrap() did not return underlying writer")
	}
	sw.clearWriteDeadline()
	sw.WriteHeader(http.StatusOK)
	sw.Flush()
	if _, err := sw.Write([]byte("chunk")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	sw.setBoundedWriteDeadline()

	// Sequence: clear(0), Flush[set(1), clear(2)], Write[set(3), clear(4)], final set(5).
	if len(dw.deadlines) != 6 {
		t.Fatalf("len(deadlines) = %d (%v), want 6", len(dw.deadlines), dw.deadlines)
	}
	if !dw.deadlines[0].IsZero() || dw.deadlines[1].IsZero() || !dw.deadlines[2].IsZero() ||
		dw.deadlines[3].IsZero() || !dw.deadlines[4].IsZero() || dw.deadlines[5].IsZero() {
		t.Errorf("unexpected deadline sequence: %v", dw.deadlines)
	}
	if dw.flushes != 1 {
		t.Errorf("flushes = %d, want 1", dw.flushes)
	}

	// Implicit 200 path when Write is called without prior WriteHeader.
	implicit := newAskStatusWriter(httptest.NewRecorder(), time.Second)
	if _, err := implicit.Write([]byte("implicit")); err != nil || implicit.status != http.StatusOK {
		t.Errorf("implicit Write: status=%d err=%v, want 200 nil", implicit.status, err)
	}
}

func askDefaultOffHandler() http.Handler {
	return coreserve.BuildAsk(coreserve.AskDeps{
		Getenv: func(string) string { return "" },
		Logger: slog.New(slog.DiscardHandler),
	}).Handler
}

func askServer(t testing.TB, askHandler http.Handler, on bool, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithAskCompute(on).
		WithAskHandler(askHandler)
	if tel != nil {
		srv.WithTelemetry(tel)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

func serveAskIdentical(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "ask-parity-corr")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func assertAskParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || capabilitiesParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

// TestAskDefaultOffParityVsCoreForward pins default-off parity when
// ESHU_API_ASK_COMPUTE=1 and ESHU_ASK_ENABLED is unset: the local lane
// returns core's exact 503 unavailable JSON byte-identically with zero
// core contact (including SSE Accept, trailing slash 404, and v1 alias).
func TestAskDefaultOffParityVsCoreForward(t *testing.T) {
	t.Parallel()

	askH := askDefaultOffHandler()
	coreOrigin := newLingerServer(t, askH)
	t.Cleanup(coreOrigin.Close)

	tel := NewTelemetry(nil)
	srv := NewServer(coreOrigin.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithAskHandler(askH)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		body       string
		accept     string
		wantStatus int
	}{
		{"v0 default-off json", "/api/v0/ask", `{"question":"what services exist?"}`, "", http.StatusServiceUnavailable},
		{"v0 default-off sse", "/api/v0/ask", `{"question":"what services exist?"}`, "text/event-stream", http.StatusServiceUnavailable},
		{"v0 trailing slash 404", "/api/v0/ask/", `{"question":"hi"}`, "", http.StatusNotFound},
		{"v1 alias default-off", "/api/v1/ask", `{"question":"what services exist?"}`, "", http.StatusServiceUnavailable},
		{"v1 trailing slash 404", "/api/v1/ask/", `{"question":"hi"}`, "", http.StatusNotFound},
	}

	for _, tc := range cases {
		srv.WithAskCompute(false)
		want := serveAskIdentical(handler, tc.target, tc.body, tc.accept)
		before := counter.Calls()
		srv.WithAskCompute(true)
		got := serveAskIdentical(handler, tc.target, tc.body, tc.accept)
		if got.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d (body=%q)", tc.name, got.Code, tc.wantStatus, got.Body.String())
		}
		assertAskParity(t, tc.name, got, want)
		if counter.Calls() != before {
			t.Errorf("%s: flag-ON made %d core calls, want 0", tc.name, counter.Calls()-before)
		}
		if tc.wantStatus == http.StatusServiceUnavailable && !strings.Contains(got.Body.String(), `"ask is not enabled;`) {
			t.Errorf("%s: body = %q, want core default-off message", tc.name, got.Body.String())
		}
	}
}

// newStubAskLLMServer returns a local OpenAI-compatible chat/completions
// server that invokes get_capability_catalog on turn 1 and answers on
// turn 2, supporting both sync JSON and SSE (stream: true) modes, with
// an optional delay per turn for write-deadline tests.
func newStubAskLLMServer(t testing.TB, wantAuth string, delay time.Duration) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if wantAuth != "" && r.Header.Get("Authorization") != "Bearer "+wantAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		var req struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		hasToolResult := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				if strings.Contains(m.Content, "capability call failed") ||
					!strings.Contains(m.Content, `"supported":true`) ||
					!strings.Contains(m.Content, "capabilities") {
					http.Error(w, "invalid tool result: "+m.Content, http.StatusBadRequest)
					return
				}
				hasToolResult = true
				break
			}
		}
		if req.Stream {
			writeStubLLMStream(w, hasToolResult)
			return
		}
		writeStubLLMSync(w, hasToolResult)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func writeStubLLMSync(w http.ResponseWriter, hasToolResult bool) {
	w.Header().Set("Content-Type", "application/json")
	if !hasToolResult {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_capability_catalog","arguments":"{\"limit\":1}"}}]},"finish_reason":"tool_calls"}]}`)
		return
	}
	_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"The capability catalog lists Eshu query capabilities."},"finish_reason":"stop"}]}`)
}

func writeStubLLMStream(w http.ResponseWriter, hasToolResult bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	send := func(line string) {
		_, _ = io.WriteString(w, "data: "+line+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}
	if !hasToolResult {
		send(`{"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_capability_catalog","arguments":"{\"limit\":1}"}}]},"finish_reason":""}]}`)
		send(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		send("[DONE]")
		return
	}
	send(`{"choices":[{"delta":{"role":"assistant","content":"Capability "},"finish_reason":""}]}`)
	send(`{"choices":[{"delta":{"content":"catalog verified."},"finish_reason":""}]}`)
	send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
	send("[DONE]")
}

type testDeferredHandler struct {
	target atomic.Pointer[http.Handler]
}

func (d *testDeferredHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	(*d.target.Load()).ServeHTTP(w, r)
}

func wireEnabledAskServer(t testing.TB, llmURL string, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	profilesJSON := fmt.Sprintf(
		`[{"profile_id":"stub-ask","provider_kind":"openai_compatible","model_id":"stub-model","endpoint_profile_id":%q,"source_classes":["agent_reasoning"],"credential_source":{"kind":"environment_variable","handle":"TEST_ASK_LLM_KEY"}}]`,
		llmURL,
	)
	env := map[string]string{
		"ESHU_ASK_ENABLED":                     "true",
		"ESHU_ASK_NARRATION_ENABLED":           "true",
		"ESHU_SEMANTIC_PROVIDER_PROFILES_JSON": profilesJSON,
		"TEST_ASK_LLM_KEY":                     "stub-llm-secret",
	}
	deferred := &testDeferredHandler{}
	res := coreserve.BuildAsk(coreserve.AskDeps{
		Getenv:           func(k string) string { return env[k] },
		InProcessHandler: deferred,
		APIKey:           skeletonTestKey,
		Logger:           slog.New(slog.DiscardHandler),
	})
	if !res.AdapterReady() {
		t.Fatal("BuildAsk.AdapterReady() = false, want true")
	}

	srv, _, core, counter := askServer(t, res.Handler, true, tel)
	srv.WithCapabilitiesCompute(true).WithCapabilitiesLibrary(capabilitiesLibraryMux(t))
	h := srv.Handler(DefaultV0Sunset)
	deferred.target.Store(&h)
	return srv, h, core, counter
}

// TestAskEnabledSyncSSEAndErrors exercises live enabled Ask through
// coreserve.BuildAsk + Server.Handler (sync JSON, SSE streaming, 400
// bad JSON / empty question, 404 trailing slash) proving in-process MCP
// tool dispatch, zero core calls, telemetry outcome/latency, and
// Flusher/Unwrap traversal through instrumented middleware.
func TestAskEnabledSyncSSEAndErrors(t *testing.T) {
	t.Parallel()

	llm := newStubAskLLMServer(t, "stub-llm-secret", 0)
	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	_, handler, core, counter := wireEnabledAskServer(t, llm.URL, tel)

	// 1. Enabled sync JSON Ask -> 200 with query_trace showing in-process MCP dispatch.
	rec := serveAskIdentical(handler, "/api/v0/ask", `{"question":"what capabilities exist?"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sync ask status = %d, want 200 (body=%q)", rec.Code, rec.Body.String())
	}
	var syncPayload struct {
		QueryTrace []struct {
			Tool      string `json:"tool"`
			Supported bool   `json:"supported"`
			Err       string `json:"err"`
		} `json:"query_trace"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &syncPayload); err != nil {
		t.Fatalf("decode sync ask JSON: %v (body=%q)", err, rec.Body.String())
	}
	if len(syncPayload.QueryTrace) == 0 ||
		syncPayload.QueryTrace[0].Tool != "get_capability_catalog" ||
		!syncPayload.QueryTrace[0].Supported ||
		syncPayload.QueryTrace[0].Err != "" {
		t.Errorf("query_trace = %+v, want get_capability_catalog supported=true err=\"\"", syncPayload.QueryTrace)
	}
	if !strings.Contains(logBuf.String(), `"via":"native"`) ||
		!strings.Contains(logBuf.String(), `"outcome":"local_ok"`) ||
		!strings.Contains(logBuf.String(), `"core_latency_ms":0`) {
		t.Errorf("request log missing native/local_ok/core_latency_ms=0: %s", logBuf.String())
	}

	// 2. Enabled SSE Ask through instrumented middleware -> 200 text/event-stream.
	sseRec := serveAskIdentical(handler, "/api/v0/ask", `{"question":"what capabilities exist?"}`, "text/event-stream")
	if sseRec.Code != http.StatusOK {
		t.Fatalf("sse ask status = %d, want 200 (body=%q)", sseRec.Code, sseRec.Body.String())
	}
	if ct := sseRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Errorf("sse Content-Type = %q, want text/event-stream", ct)
	}
	sseBody := sseRec.Body.String()
	for _, want := range []string{"event: trace", "get_capability_catalog", `"supported":true`, "event: answer", "event: done"} {
		if !strings.Contains(sseBody, want) {
			t.Errorf("sse body missing %q:\n%s", want, sseBody)
		}
	}

	// 3. Invalid inputs (400) and trailing slash (404).
	for _, tc := range []struct {
		name       string
		target     string
		body       string
		wantStatus int
	}{
		{"malformed json", "/api/v0/ask", `{not-json`, http.StatusBadRequest},
		{"blank question", "/api/v0/ask", `{"question":"   "}`, http.StatusBadRequest},
		{"trailing slash", "/api/v0/ask/", `{"question":"hi"}`, http.StatusNotFound},
	} {
		r := serveAskIdentical(handler, tc.target, tc.body, "")
		if r.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d (body=%q)", tc.name, r.Code, tc.wantStatus, r.Body.String())
		}
	}

	if core.hits != 0 {
		t.Errorf("core.hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "enabled ask sync+sse+errors")
	snap := tel.snapshot()
	if got := snap.dispatches["ask"][viaNative][outcomeLocalOK]; got < 5 {
		t.Errorf("ask native local_ok = %d, want >= 5", got)
	}
}

// TestAskLongTurnExceedsServerWriteTimeout proves that end-to-end
// ResponseController.SetWriteDeadline management prevents
// http.Server.WriteTimeout from aborting long multi-turn LLM execution
// for BOTH sync JSON and SSE Ask (the entry clear and deferred
// final-flush bound are pinned directly in
// TestServeAskLocalAsEntryClearAndDeferredFinalFlushBound).
func TestAskLongTurnExceedsServerWriteTimeout(t *testing.T) {
	t.Parallel()

	// Stub LLM sleeps 300 ms per turn (> 150 ms askWriteTimeout > 100 ms server WriteTimeout).
	llm := newStubAskLLMServer(t, "stub-llm-secret", 300*time.Millisecond)
	srv, handler, core, counter := wireEnabledAskServer(t, llm.URL, NewTelemetry(nil))
	srv.WithAskWriteTimeout(150 * time.Millisecond)

	ts := httptest.NewUnstartedServer(handler)
	ts.Config.WriteTimeout = 100 * time.Millisecond
	ts.Start()
	t.Cleanup(ts.Close)

	for _, tc := range []struct {
		name         string
		accept       string
		wantContains []string
	}{
		{"sync json past WriteTimeout", "", []string{`"get_capability_catalog"`, `"supported":true`}},
		{"sse past WriteTimeout", "text/event-stream", []string{"event: done", `"supported":true`}},
	} {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v0/ask", strings.NewReader(`{"question":"what capabilities exist?"}`))
		if err != nil {
			t.Fatalf("%s: NewRequest: %v", tc.name, err)
		}
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set("Content-Type", "application/json")
		if tc.accept != "" {
			req.Header.Set("Accept", tc.accept)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s: Do failed (WriteTimeout tripped?): %v", tc.name, err)
		}
		bodyBytes, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			t.Fatalf("%s: ReadAll: %v", tc.name, readErr)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 (body=%q)", tc.name, resp.StatusCode, string(bodyBytes))
		}
		for _, want := range tc.wantContains {
			if !strings.Contains(string(bodyBytes), want) {
				t.Errorf("%s: body missing %q: %s", tc.name, want, string(bodyBytes))
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core.hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "ask long turn past WriteTimeout")
}

// TestAskComputeEnabled pins flag parsing: default OFF, trimmed
// case-insensitive "1" and "true" ON, everything else OFF.
func TestAskComputeEnabled(t *testing.T) {
	t.Setenv(AskComputeEnvVar, "1")
	if !AskComputeEnabled(nil) {
		t.Error("AskComputeEnabled(nil) = false with env=1, want true")
	}

	cases := []struct {
		raw  string
		want bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"FALSE", false},
		{"yes", false},
		{"on", false},
		{"1", true},
		{" 1 ", true},
		{"true", true},
		{"TRUE", true},
		{" True\t", true},
	}
	for _, tc := range cases {
		got := AskComputeEnabled(func(k string) string {
			if k == AskComputeEnvVar {
				return tc.raw
			}
			return "1"
		})
		if got != tc.want {
			t.Errorf("AskComputeEnabled(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
