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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	invWorkflowsPath          = "/api/v0/investigation-workflows"
	invWorkflowsV1Path        = "/api/v1/investigation-workflows"
	invWorkflowsResolvePath   = "/api/v0/investigation-workflows/resolve"
	invWorkflowsResolveV1Path = "/api/v1/investigation-workflows/resolve"
)

func invWorkflowsReq(method, target, body, auth, accept string) *http.Request {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

func pickRealWorkflowResolveBody(t *testing.T, handler http.Handler, auth string) (string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, invWorkflowsReq(http.MethodGet, invWorkflowsPath+"?view=full", "", auth, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s?view=full = %d %q, want 200", invWorkflowsPath, rec.Code, rec.Body.String())
	}
	var listed struct {
		Workflows []struct {
			ID             string `json:"id"`
			RequiredInputs []struct {
				Name     string `json:"name"`
				Required bool   `json:"required"`
			} `json:"required_inputs"`
		} `json:"workflows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode workflows list: %v", err)
	}
	if len(listed.Workflows) == 0 {
		t.Fatal("workflows catalog returned zero entries")
	}
	wf := listed.Workflows[0]
	inputs := map[string]string{}
	for _, in := range wf.RequiredInputs {
		if in.Required {
			inputs[in.Name] = "CVE-2025-0001"
		}
	}
	raw, err := json.Marshal(map[string]any{
		"workflow_id": wf.ID,
		"inputs":      inputs,
	})
	if err != nil {
		t.Fatalf("marshal resolve request: %v", err)
	}
	return wf.ID, string(raw)
}

func invWorkflowsWirers() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneInvestigationWorkflows:        wireInvestigationWorkflowsLane,
		api.WaveLaneInvestigationWorkflowsResolve: wireInvestigationWorkflowsResolveLane,
	}
}

func TestInvestigationWorkflowsInitRegistersWaveLaneWirers(t *testing.T) {
	t.Parallel()

	if waveLaneWirers[api.WaveLaneInvestigationWorkflows] == nil {
		t.Fatal("init() did not register WaveLaneInvestigationWorkflows wirer")
	}
	if waveLaneWirers[api.WaveLaneInvestigationWorkflowsResolve] == nil {
		t.Fatal("init() did not register WaveLaneInvestigationWorkflowsResolve wirer")
	}
}

func TestInvestigationWorkflowsBootOffTouchesNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{}}
	b := &boot{}
	var telCalls int
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, invWorkflowsWirers(), waveLaneBootDeps{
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
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, invWorkflowsPath, ""},
		{http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"w1"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, invWorkflowsReq(tc.method, tc.path, tc.body, "Bearer key", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF %s %s = %d, want 200 core forward", tc.method, tc.path, rec.Code)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestInvestigationWorkflowsBootOnInvalidQueryProfileRefuses(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{
		api.InvestigationWorkflowsComputeEnvVar,
		api.InvestigationWorkflowsResolveComputeEnvVar,
	} {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()
			b := &boot{}
			var telCalls int
			srv := api.NewServer("http://core.invalid", "key")
			err := applyWaveComputeLanes(srv, invWorkflowsWirers(), waveLaneBootDeps{
				Boot:   b,
				Server: srv,
				Getenv: bootEnv(map[string]string{
					flag:                 "1",
					"ESHU_QUERY_PROFILE": "development",
				}),
				APIKey: "key",
				buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
					telCalls++
					return nil, nil
				},
			})
			if err == nil || !strings.Contains(err.Error(), flag) || !strings.Contains(err.Error(), "ESHU_QUERY_PROFILE") {
				t.Fatalf("err = %v, want boot refusal naming %s and ESHU_QUERY_PROFILE", err, flag)
			}
			if telCalls != 0 || len(closerNames(b)) != 0 {
				t.Fatalf("invalid profile touched telemetry: telCalls=%d closers=%v", telCalls, closerNames(b))
			}
		})
	}
}

func TestInvestigationWorkflowsBootOnEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(map[string]string{
		api.InvestigationWorkflowsComputeEnvVar:        "1",
		api.InvestigationWorkflowsResolveComputeEnvVar: "1",
	})
	log, buf := bootLog()
	var telCalls int
	srv := api.NewServer(core.URL, "")
	if err := applyWaveComputeLanes(srv, invWorkflowsWirers(), waveLaneBootDeps{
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
	if telCalls != 0 || len(closerNames(b)) != 0 {
		t.Fatalf("empty APIKey touched telemetry: telCalls=%d closers=%v", telCalls, closerNames(b))
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "enforcement source") {
		t.Errorf("logs = %s, want missing enforcement source error", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, invWorkflowsPath, ""},
		{http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"w1"}`},
	} {
		for _, auth := range []string{"", "Bearer any-key"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, invWorkflowsReq(tc.method, tc.path, tc.body, auth, ""))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s auth=%q status=%d, want 401", tc.method, tc.path, auth, rec.Code)
			}
		}
	}

	// Defense-in-depth: unwired behind configured shared key fails closed 503.
	unwiredSrv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(unwiredSrv, invWorkflowsWirers(), waveLaneBootDeps{
		Boot:   &boot{},
		Server: unwiredSrv,
		Getenv: get,
		APIKey: "",
		Log:    log,
	}); err != nil {
		t.Fatalf("defense-in-depth applyWaveComputeLanes = %v", err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, invWorkflowsPath, ""},
		{http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"w1"}`},
	} {
		rec := httptest.NewRecorder()
		unwiredSrv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, invWorkflowsReq(tc.method, tc.path, tc.body, "Bearer key", ""))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("defense-in-depth %s = %d %q, want local 503 unconfigured", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestInvestigationWorkflowsBootOnServesLocallyAndReusesTelemetry(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(map[string]string{
		api.InvestigationWorkflowsComputeEnvVar:        "true",
		api.InvestigationWorkflowsResolveComputeEnvVar: "1",
		"ESHU_QUERY_PROFILE":                           "production",
	})
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	log, buf := bootLog()
	var telBuilds int
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, invWorkflowsWirers(), waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: get,
		APIKey: "key",
		Log:    log,
		buildTelemetry: func(g func(string) string, l *slog.Logger) (*telemetry, error) {
			telBuilds++
			return buildTelemetry(g, l)
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes ON = %v", err)
	}
	if telBuilds != 1 {
		t.Fatalf("telBuilds across both lanes = %d, want 1 (reused)", telBuilds)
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

	h := srv.Handler(api.DefaultV0Sunset)
	wfID, resolveBody := pickRealWorkflowResolveBody(t, h, "Bearer key")

	for _, tc := range []struct {
		name, method, target, body, accept string
		wantCode                           int
		wantSubstr                         string
	}{
		{"list default", http.MethodGet, invWorkflowsPath, "", "", http.StatusOK, `"investigation-workflows.v1"`},
		{"list compact envelope", http.MethodGet, invWorkflowsPath + "?limit=5&offset=0&view=compact", "", api.EnvelopeMIME, http.StatusOK, `"truth"`},
		{"list v1", http.MethodGet, invWorkflowsV1Path, "", "", http.StatusOK, wfID},
		{"list bad limit", http.MethodGet, invWorkflowsPath + "?limit=0", "", api.EnvelopeMIME, http.StatusBadRequest, `"error"`},
		{"list trailing slash", http.MethodGet, invWorkflowsPath + "/", "", "", http.StatusNotFound, ""},
		{"resolve ok", http.MethodPost, invWorkflowsResolvePath, resolveBody, "", http.StatusOK, wfID},
		{"resolve ok envelope", http.MethodPost, invWorkflowsResolveV1Path, resolveBody, api.EnvelopeMIME, http.StatusOK, `"truth"`},
		{"resolve bad json", http.MethodPost, invWorkflowsResolvePath, `{`, api.EnvelopeMIME, http.StatusBadRequest, `"query.investigation_workflows"`},
		{"resolve unknown id", http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"no-such-wf"}`, api.EnvelopeMIME, http.StatusNotFound, `"query.investigation_workflows"`},
		{"resolve trailing slash", http.MethodPost, invWorkflowsResolvePath + "/", resolveBody, "", http.StatusNotFound, ""},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, invWorkflowsReq(tc.method, tc.target, tc.body, "Bearer key", tc.accept))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s: status=%d want=%d body=%q", tc.name, rec.Code, tc.wantCode, rec.Body.String())
		}
		if tc.wantSubstr != "" && !strings.Contains(rec.Body.String(), tc.wantSubstr) {
			t.Errorf("%s: body=%q missing %q", tc.name, rec.Body.String(), tc.wantSubstr)
		}
	}

	// Direct lane handler invocation rewrites /api/v1/ (including RawPath) and preserves 404 on trailing slash.
	directH, missing, err := wireInvestigationWorkflowsLane(waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: get,
		APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errors.New("should reuse b.waveTelemetry")
		},
	})
	if err != nil || len(missing) != 0 || directH == nil {
		t.Fatalf("direct wire = (%v, %v, %v), want wired handler", directH, missing, err)
	}
	v1ListReq := invWorkflowsReq(http.MethodGet, invWorkflowsV1Path, "", "Bearer key", "")
	v1ListReq.URL.RawPath = invWorkflowsV1Path
	v1ListRec := httptest.NewRecorder()
	directH.ServeHTTP(v1ListRec, v1ListReq)
	if v1ListRec.Code != http.StatusOK || !strings.Contains(v1ListRec.Body.String(), wfID) {
		t.Fatalf("direct v1 list = %d %q, want 200", v1ListRec.Code, v1ListRec.Body.String())
	}
	v1SlashReq := invWorkflowsReq(http.MethodPost, invWorkflowsResolveV1Path+"/", resolveBody, "Bearer key", "")
	v1SlashRec := httptest.NewRecorder()
	directH.ServeHTTP(v1SlashRec, v1SlashReq)
	if v1SlashRec.Code != http.StatusNotFound {
		t.Fatalf("direct v1 trailing slash = %d, want 404", v1SlashRec.Code)
	}
}

func TestInvestigationWorkflowsBootOnErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("telemetry build error refuses boot under flag name", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		errBoom := errors.New("otel boom")
		srv := api.NewServer("http://core.invalid", "key")
		err := applyWaveComputeLanes(srv, invWorkflowsWirers(), waveLaneBootDeps{
			Boot:   b,
			Server: srv,
			Getenv: bootEnv(map[string]string{api.InvestigationWorkflowsComputeEnvVar: "1"}),
			APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		})
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), api.InvestigationWorkflowsComputeEnvVar) {
			t.Fatalf("err = %v, want %v naming %s", err, errBoom, api.InvestigationWorkflowsComputeEnvVar)
		}
	})

	t.Run("mux build error refuses boot and shuts down unowned bootless telemetry", func(t *testing.T) {
		t.Parallel()
		errMux := errors.New("mux boom")
		_, _, err := wireInvestigationWorkflowsLaneWith(waveLaneBootDeps{
			APIKey: "key",
		}, func(coreserve.CoreServeDeps) (http.Handler, error) {
			return nil, errMux
		})
		if !errors.Is(err, errMux) {
			t.Fatalf("err = %v, want %v", err, errMux)
		}
	})
}

func TestInvestigationWorkflowsBinaryBuildFullStack(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv(api.InvestigationWorkflowsComputeEnvVar, "1")
	t.Setenv(api.InvestigationWorkflowsResolveComputeEnvVar, "1")
	t.Setenv("ESHU_QUERY_PROFILE", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	core := screamingCore(t)
	defer core.Close()

	h, err := testHandler(t, newServer(core.URL, "key", nil))
	if err != nil {
		t.Fatalf("build() with both flags ON = %v", err)
	}
	_, resolveBody := pickRealWorkflowResolveBody(t, h, "Bearer key")

	for _, tc := range []struct {
		method, target, body string
		wantDeprecation      bool
	}{
		{http.MethodGet, invWorkflowsPath, "", true},
		{http.MethodGet, invWorkflowsV1Path, "", false},
		{http.MethodPost, invWorkflowsResolvePath, resolveBody, true},
		{http.MethodPost, invWorkflowsResolveV1Path, resolveBody, false},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, invWorkflowsReq(tc.method, tc.target, tc.body, "Bearer key", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("build() %s %s = %d %q, want 200", tc.method, tc.target, rec.Code, rec.Body.String())
		}
		hasDep := rec.Header().Get("Deprecation") != ""
		if hasDep != tc.wantDeprecation {
			t.Errorf("build() %s Deprecation=%q, want present=%v", tc.target, rec.Header().Get("Deprecation"), tc.wantDeprecation)
		}
	}

	// Keyless and empty APIKey reject with 401 and zero core hits.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, invWorkflowsPath, ""},
		{http.MethodPost, invWorkflowsResolvePath, resolveBody},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, invWorkflowsReq(tc.method, tc.path, tc.body, "", ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("build() keyless %s = %d, want 401", tc.path, rec.Code)
		}
	}
	emptyH, err := testHandler(t, newServer(core.URL, "", nil))
	if err != nil {
		t.Fatalf("build(empty apiKey) = %v", err)
	}
	emptyRec := httptest.NewRecorder()
	emptyH.ServeHTTP(emptyRec, invWorkflowsReq(http.MethodGet, invWorkflowsPath, "", "Bearer key", ""))
	if emptyRec.Code != http.StatusUnauthorized {
		t.Fatalf("build(empty apiKey) = %d, want 401", emptyRec.Code)
	}

	// Foreign bearer and browser session cookie relay explicitly to core.
	var relayHits atomic.Int64
	relayCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		relayHits.Add(1)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	defer relayCore.Close()

	relayH, err := testHandler(t, newServer(relayCore.URL, "key", nil))
	if err != nil {
		t.Fatalf("build(relayCore) = %v", err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, invWorkflowsPath, ""},
		{http.MethodPost, invWorkflowsResolvePath, resolveBody},
	} {
		fRec := httptest.NewRecorder()
		relayH.ServeHTTP(fRec, invWorkflowsReq(tc.method, tc.path, tc.body, "Bearer foreign-token", ""))
		if fRec.Code != http.StatusOK || fRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("foreign bearer %s = %d %q", tc.path, fRec.Code, fRec.Body.String())
		}
		cReq := invWorkflowsReq(tc.method, tc.path, tc.body, "", "")
		cReq.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
		cRec := httptest.NewRecorder()
		relayH.ServeHTTP(cRec, cReq)
		if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("session cookie %s = %d %q", tc.path, cRec.Code, cRec.Body.String())
		}
	}
	if relayHits.Load() != 4 {
		t.Fatalf("relayHits = %d, want 4", relayHits.Load())
	}

	// Independent rollback: turn list OFF while resolve stays ON.
	t.Setenv(api.InvestigationWorkflowsComputeEnvVar, "")
	splitH, err := testHandler(t, newServer(relayCore.URL, "key", nil))
	if err != nil {
		t.Fatalf("build(split rollback) = %v", err)
	}
	listRec := httptest.NewRecorder()
	splitH.ServeHTTP(listRec, invWorkflowsReq(http.MethodGet, invWorkflowsPath, "", "Bearer key", ""))
	if listRec.Code != http.StatusOK || listRec.Body.String() != `{"relayed":true}` || relayHits.Load() != 5 {
		t.Fatalf("list OFF = %d %q hits=%d, want 200 core forward (5)", listRec.Code, listRec.Body.String(), relayHits.Load())
	}
	resRec := httptest.NewRecorder()
	splitH.ServeHTTP(resRec, invWorkflowsReq(http.MethodPost, invWorkflowsResolvePath, resolveBody, "Bearer key", ""))
	if resRec.Code != http.StatusOK || strings.Contains(resRec.Body.String(), `"relayed":true`) || relayHits.Load() != 5 {
		t.Fatalf("resolve ON = %d %q hits=%d, want 200 local (still 5)", resRec.Code, resRec.Body.String(), relayHits.Load())
	}
}
