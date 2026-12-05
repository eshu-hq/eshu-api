// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	investigationRenderPath        = "/api/v0/investigation/packet/render"
	investigationRenderV1Path      = "/api/v1/investigation/packet/render"
	investigationRenderMaxBodySize = 1 << 20
)

func investigationRenderSampleBody(t *testing.T, format string) string {
	t.Helper()
	payload := map[string]any{
		"packet": map[string]any{
			"schema":    "eshu.investigation_evidence_packet.v1",
			"packet_id": "pkt-boot-1",
			"identity": map[string]any{
				"family":  "supply_chain_impact",
				"subject": map[string]string{"finding_id": "F-1"},
				"basis":   "deterministic",
			},
			"truth": map[string]any{
				"level": "exact",
				"basis": "authoritative_graph",
				"freshness": map[string]any{
					"state": "fresh",
				},
			},
		},
	}
	if format != "" {
		payload["format"] = format
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal sample packet render payload: %v", err)
	}
	return string(raw)
}

func investigationRenderReq(target, body, auth string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func TestInvestigationPacketRenderInitRegistersWaveLaneWirer(t *testing.T) {
	t.Parallel()

	if waveLaneWirers[api.WaveLaneInvestigationPacketRender] == nil {
		t.Fatal("init() did not register WaveLaneInvestigationPacketRender wirer")
	}
}

func TestInvestigationPacketRenderBootOffTouchesNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{}}
	b := &boot{}
	var telCalls int
	srv := api.NewServer(core.URL, "key")
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneInvestigationPacketRender: wireInvestigationPacketRenderLane,
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: env.get,
		APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			telCalls++
			return nil, errors.New("unexpected telemetry build when OFF")
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if telCalls != 0 {
		t.Fatalf("OFF telemetry builds = %d, want 0", telCalls)
	}
	if names := closerNames(b); len(names) != 0 {
		t.Fatalf("OFF closers = %v, want none", names)
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, investigationRenderReq(investigationRenderPath, investigationRenderSampleBody(t, ""), "Bearer key"))
	if rec.Code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("OFF response = %d coreHits=%d, want 200 core forward", rec.Code, hits.Load())
	}
}

func TestInvestigationPacketRenderBootOnEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(map[string]string{api.InvestigationPacketRenderComputeEnvVar: "1"})
	log, buf := bootLog()
	var telCalls int
	srv := api.NewServer(core.URL, "")
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneInvestigationPacketRender: wireInvestigationPacketRenderLane,
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: get,
		APIKey: "",
		Log:    log,
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			telCalls++
			return nil, errors.New("unexpected telemetry build with empty APIKey")
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes empty APIKey = %v", err)
	}
	if telCalls != 0 {
		t.Fatalf("empty APIKey telemetry builds = %d, want 0", telCalls)
	}
	if names := closerNames(b); len(names) != 0 {
		t.Fatalf("empty APIKey closers = %v, want none", names)
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "enforcement source") {
		t.Errorf("logs = %s, want missing enforcement source error", buf.String())
	}

	// Gate rejects keyless and arbitrary bearers with 401 and zero core calls.
	handler := srv.Handler(api.DefaultV0Sunset)
	body := investigationRenderSampleBody(t, "json")
	for _, auth := range []string{"", "Bearer any-key"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, investigationRenderReq(investigationRenderPath, body, auth))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("auth=%q status = %d, want 401 at leafb gate", auth, rec.Code)
		}
	}

	// Defense-in-depth: if the lane stays unwired behind a configured shared key,
	// shared-key callers fail closed locally with 503 unconfigured (0 core calls).
	unwiredSrv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(unwiredSrv, wirers, waveLaneBootDeps{
		Boot:   &boot{},
		Server: unwiredSrv,
		Getenv: get,
		APIKey: "",
		Log:    log,
	}); err != nil {
		t.Fatalf("defense-in-depth applyWaveComputeLanes = %v", err)
	}
	rec := httptest.NewRecorder()
	unwiredSrv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, investigationRenderReq(investigationRenderPath, body, "Bearer key"))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("defense-in-depth status=%d body=%q, want local 503 unconfigured", rec.Code, rec.Body.String())
	}
}

func TestInvestigationPacketRenderBootOnServesLocallyAndReusesTelemetry(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(map[string]string{api.InvestigationPacketRenderComputeEnvVar: "true"})
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneInvestigationPacketRender: wireInvestigationPacketRenderLane,
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: get,
		APIKey: "key",
		Log:    log,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes ON = %v", err)
	}
	if names := closerNames(b); len(names) != 1 || names[0] != otelProvidersCloser {
		t.Fatalf("closers = %v, want [%s] (0 PG, 0 Neo4j)", names, otelProvidersCloser)
	}
	if len(b.wavePrimaryPools) != 0 {
		t.Fatalf("wavePrimaryPools = %v, want empty (0 poolbudget terms)", b.wavePrimaryPools)
	}
	if !strings.Contains(buf.String(), `"msg":"wave compute lane wired"`) {
		t.Errorf("logs = %s, want wired info log", buf.String())
	}

	handler := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct {
		name   string
		target string
		format string
		wantCT string
	}{
		{"default json", investigationRenderPath, "", "application/json; charset=utf-8"},
		{"explicit json", investigationRenderPath, "json", "application/json; charset=utf-8"},
		{"markdown", investigationRenderPath, "markdown", "text/markdown; charset=utf-8"},
		{"html", investigationRenderPath, "html", "text/html; charset=utf-8"},
		{"v1 alias", investigationRenderV1Path, "markdown", "text/markdown; charset=utf-8"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, investigationRenderReq(tc.target, investigationRenderSampleBody(t, tc.format), "Bearer key"))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200; body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != tc.wantCT {
			t.Errorf("%s: Content-Type = %q, want %q", tc.name, ct, tc.wantCT)
		}
		if !strings.Contains(rec.Body.String(), "pkt-boot-1") {
			t.Errorf("%s: body missing packet_id: %q", tc.name, rec.Body.String())
		}
	}

	// Trailing slash answers 404 (matching core).
	slashRec := httptest.NewRecorder()
	handler.ServeHTTP(slashRec, investigationRenderReq(investigationRenderPath+"/", investigationRenderSampleBody(t, "json"), "Bearer key"))
	if slashRec.Code != http.StatusNotFound {
		t.Fatalf("trailing slash status = %d, want 404", slashRec.Code)
	}

	// Validation 400 and >1 MiB 413 execute locally with zero core calls.
	for _, tc := range []struct {
		name     string
		body     string
		wantCode int
	}{
		{"empty body", ``, http.StatusBadRequest},
		{"malformed json", `{`, http.StatusBadRequest},
		{"unknown field", `{"packet":{"packet_id":"p1"},"extra":true}`, http.StatusBadRequest},
		{"trailing json", `{"packet":{"packet_id":"p1"}}{}`, http.StatusBadRequest},
		{"missing packet_id", `{"packet":{"schema":"eshu.investigation_evidence_packet.v1"}}`, http.StatusBadRequest},
		{"unsupported format", investigationRenderSampleBody(t, "yaml"), http.StatusBadRequest},
		{"oversize body", `{"packet":{"packet_id":"` + strings.Repeat("a", investigationRenderMaxBodySize+32) + `"}}`, http.StatusRequestEntityTooLarge},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, investigationRenderReq(investigationRenderPath, tc.body, "Bearer key"))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s: status = %d, want %d; body=%s", tc.name, rec.Code, tc.wantCode, rec.Body.String())
		}
	}

	// Direct lane handler rewrites /api/v1/ (including RawPath) cleanly and reuses
	// already-cached wave telemetry without calling buildTelemetry again.
	var secondTelCalls int
	directH, missing, err := wireInvestigationPacketRenderLane(waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: get,
		APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			secondTelCalls++
			return nil, errors.New("should reuse b.waveTelemetry")
		},
	})
	if err != nil || len(missing) != 0 || directH == nil {
		t.Fatalf("second wire = (%v, %v, %v), want wired handler", directH, missing, err)
	}
	if secondTelCalls != 0 {
		t.Fatalf("second wire built telemetry %d times, want 0 (reused)", secondTelCalls)
	}
	if names := closerNames(b); len(names) != 1 {
		t.Fatalf("closers after reuse = %v, want single [%s]", names, otelProvidersCloser)
	}
	v1DirectReq := investigationRenderReq(investigationRenderV1Path, investigationRenderSampleBody(t, "json"), "")
	v1DirectReq.URL.RawPath = investigationRenderV1Path
	v1DirectRec := httptest.NewRecorder()
	directH.ServeHTTP(v1DirectRec, v1DirectReq)
	if v1DirectRec.Code != http.StatusOK || !strings.Contains(v1DirectRec.Body.String(), "pkt-boot-1") {
		t.Fatalf("direct v1 rewrite = %d %q, want 200", v1DirectRec.Code, v1DirectRec.Body.String())
	}
}

func TestInvestigationPacketRenderBootOnErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("telemetry build error refuses boot under flag name", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		get := bootEnv(map[string]string{api.InvestigationPacketRenderComputeEnvVar: "1"})
		srv := api.NewServer("http://core.invalid", "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneInvestigationPacketRender: wireInvestigationPacketRenderLane,
		}
		errBoom := errors.New("otel boom")
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot:   b,
			Server: srv,
			Getenv: get,
			APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		})
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), api.InvestigationPacketRenderComputeEnvVar) {
			t.Fatalf("err = %v, want %v naming %s", err, errBoom, api.InvestigationPacketRenderComputeEnvVar)
		}
	})

	t.Run("mount error refuses boot without allocating telemetry", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		var telCalls int
		errMount := errors.New("mount boom")
		_, _, err := wireInvestigationPacketRenderLaneWith(waveLaneBootDeps{
			Boot:   b,
			APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				telCalls++
				return nil, nil
			},
		}, func(*http.ServeMux) error {
			return errMount
		})
		if !errors.Is(err, errMount) {
			t.Fatalf("err = %v, want %v", err, errMount)
		}
		if telCalls != 0 || len(closerNames(b)) != 0 {
			t.Fatalf("mount error touched telemetry: telCalls=%d closers=%v", telCalls, closerNames(b))
		}
	})
}

func TestInvestigationPacketRenderBinaryBuildFullStack(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv(api.InvestigationPacketRenderComputeEnvVar, "1")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	core := screamingCore(t)
	defer core.Close()

	handler, err := testHandler(t, newServer(core.URL, "key", nil))
	if err != nil {
		t.Fatalf("build() with flag ON = %v", err)
	}

	body := investigationRenderSampleBody(t, "html")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, investigationRenderReq(investigationRenderPath, body, "Bearer key"))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("build() shared-key v0 = %d ct=%q body=%q, want 200 html", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	v1Rec := httptest.NewRecorder()
	handler.ServeHTTP(v1Rec, investigationRenderReq(investigationRenderV1Path, body, "Bearer key"))
	if v1Rec.Code != http.StatusOK || v1Rec.Header().Get("Deprecation") != "" {
		t.Fatalf("build() shared-key v1 = %d Deprecation=%q, want 200 without Deprecation", v1Rec.Code, v1Rec.Header().Get("Deprecation"))
	}

	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, investigationRenderReq(investigationRenderPath, body, ""))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("build() keyless = %d, want 401", unauthRec.Code)
	}

	// Foreign bearer and browser session cookie still relay explicitly to core.
	var relayHits atomic.Int64
	relayCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		relayHits.Add(1)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	defer relayCore.Close()

	relayHandler, err := testHandler(t, newServer(relayCore.URL, "key", nil))
	if err != nil {
		t.Fatalf("build(relayCore) = %v", err)
	}
	foreignRec := httptest.NewRecorder()
	relayHandler.ServeHTTP(foreignRec, investigationRenderReq(investigationRenderPath, body, "Bearer foreign-scoped-token"))
	if foreignRec.Code != http.StatusOK || foreignRec.Body.String() != `{"relayed":true}` {
		t.Fatalf("build() foreign bearer = %d %q, want 200 core relay", foreignRec.Code, foreignRec.Body.String())
	}
	cookieReq := investigationRenderReq(investigationRenderPath, body, "")
	cookieReq.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
	cookieRec := httptest.NewRecorder()
	relayHandler.ServeHTTP(cookieRec, cookieReq)
	if cookieRec.Code != http.StatusOK || cookieRec.Body.String() != `{"relayed":true}` {
		t.Fatalf("build() session cookie = %d %q, want 200 core relay", cookieRec.Code, cookieRec.Body.String())
	}
	if relayHits.Load() != 2 {
		t.Fatalf("relayHits = %d, want 2", relayHits.Load())
	}

	// Empty APIKey build() leaves lane unwired and rejects with 401 (zero core hits).
	emptyHandler, err := testHandler(t, newServer(core.URL, "", nil))
	if err != nil {
		t.Fatalf("build(empty apiKey) = %v", err)
	}
	emptyRec := httptest.NewRecorder()
	emptyHandler.ServeHTTP(emptyRec, investigationRenderReq(investigationRenderPath, body, "Bearer key"))
	if emptyRec.Code != http.StatusUnauthorized {
		t.Fatalf("build(empty apiKey) = %d, want 401", emptyRec.Code)
	}
}
