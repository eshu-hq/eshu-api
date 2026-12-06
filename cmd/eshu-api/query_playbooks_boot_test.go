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
	queryPlaybooksPath          = "/api/v0/query-playbooks"
	queryPlaybooksV1Path        = "/api/v1/query-playbooks"
	queryPlaybooksResolvePath   = "/api/v0/query-playbooks/resolve"
	queryPlaybooksResolveV1Path = "/api/v1/query-playbooks/resolve"
)

func queryPlaybooksWirers() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneQueryPlaybooks:        wireQueryPlaybooksLane,
		api.WaveLaneQueryPlaybooksResolve: wireQueryPlaybooksResolveLane,
	}
}

func queryPlaybooksReq(method, target, body, auth string) *http.Request {
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, bodyReader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func firstPlaybookResolveBodyFromList(t *testing.T, handler http.Handler, auth string) (string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, queryPlaybooksReq(http.MethodGet, queryPlaybooksPath+"?view=full&limit=5&offset=0", "", auth))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s?view=full = %d %q, want 200", queryPlaybooksPath, rec.Code, rec.Body.String())
	}
	var payload struct {
		Playbooks []struct {
			ID             string `json:"id"`
			RequiredInputs []struct {
				Name     string `json:"name"`
				Required bool   `json:"required"`
			} `json:"required_inputs"`
		} `json:"playbooks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode playbooks list: %v", err)
	}
	if len(payload.Playbooks) == 0 {
		t.Fatal("playbooks catalog returned 0 entries")
	}
	pb := payload.Playbooks[0]
	inputs := make(map[string]string, len(pb.RequiredInputs))
	for _, in := range pb.RequiredInputs {
		if in.Required {
			inputs[in.Name] = "sample-value"
		}
	}
	raw, err := json.Marshal(map[string]any{
		"playbook_id": pb.ID,
		"inputs":      inputs,
	})
	if err != nil {
		t.Fatalf("marshal resolve payload: %v", err)
	}
	return pb.ID, string(raw)
}

func TestQueryPlaybooksInitRegistersWaveLaneWirers(t *testing.T) {
	t.Parallel()

	for _, lane := range []api.WaveComputeLane{
		api.WaveLaneQueryPlaybooks,
		api.WaveLaneQueryPlaybooksResolve,
	} {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("init() did not register %s wirer", lane)
		}
	}
}

func TestQueryPlaybooksBootOffTouchesNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{}}
	b := &boot{}
	var telCalls int
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, queryPlaybooksWirers(), waveLaneBootDeps{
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
	if len(b.wavePrimaryPools) != 0 {
		t.Fatalf("OFF wavePrimaryPools = %v, want none", b.wavePrimaryPools)
	}
	handler := srv.Handler(api.DefaultV0Sunset)
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, queryPlaybooksReq(http.MethodGet, queryPlaybooksPath, "", "Bearer key"))
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, queryPlaybooksReq(http.MethodPost, queryPlaybooksResolvePath, `{"playbook_id":"p1"}`, "Bearer key"))
	if rec1.Code != http.StatusOK || rec2.Code != http.StatusOK || hits.Load() != 2 {
		t.Fatalf("OFF responses = (%d, %d) coreHits=%d, want 200/200 and 2 core hits", rec1.Code, rec2.Code, hits.Load())
	}
}

func TestQueryPlaybooksBootRefusesNonProductionQueryProfile(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{api.QueryPlaybooksComputeEnvVar, api.QueryPlaybooksResolveComputeEnvVar} {
		for _, invalid := range []string{"local_lightweight", "staging", "PRODUCTION"} {
			b := &boot{}
			var telCalls int
			srv := api.NewServer("http://core.invalid", "key")
			err := applyWaveComputeLanes(srv, queryPlaybooksWirers(), waveLaneBootDeps{
				Boot:   b,
				Server: srv,
				Getenv: bootEnv(map[string]string{flag: "1", g2PureQueryProfileEnv: invalid}),
				APIKey: "key",
				buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
					telCalls++
					return nil, nil
				},
			})
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), invalid) {
				t.Fatalf("%s profile=%q: err = %v, want refusal naming %s and %q", flag, invalid, err, g2PureQueryProfileEnv, invalid)
			}
			if telCalls != 0 || len(closerNames(b)) != 0 {
				t.Fatalf("%s profile=%q: touched telemetry telCalls=%d closers=%v", flag, invalid, telCalls, closerNames(b))
			}
		}
	}
}

func TestQueryPlaybooksBootOnEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(map[string]string{
		api.QueryPlaybooksComputeEnvVar:        "1",
		api.QueryPlaybooksResolveComputeEnvVar: "true",
	})
	log, buf := bootLog()
	var telCalls int
	srv := api.NewServer(core.URL, "")
	if err := applyWaveComputeLanes(srv, queryPlaybooksWirers(), waveLaneBootDeps{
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
		t.Errorf("logs = %s, want missing enforcement source ERROR", buf.String())
	}

	handler := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, queryPlaybooksPath, ""},
		{http.MethodPost, queryPlaybooksResolvePath, `{"playbook_id":"service_story_citation"}`},
	} {
		for _, auth := range []string{"", "Bearer any-key"} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, queryPlaybooksReq(tc.method, tc.path, tc.body, auth))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s auth=%q status = %d, want 401", tc.method, tc.path, auth, rec.Code)
			}
		}
	}

	// Defense-in-depth: shared-key server with unwired lanes answers local 503 unconfigured (no Retry-After).
	unwiredSrv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(unwiredSrv, queryPlaybooksWirers(), waveLaneBootDeps{
		Boot:   &boot{},
		Server: unwiredSrv,
		Getenv: get,
		APIKey: "",
		Log:    log,
	}); err != nil {
		t.Fatalf("defense-in-depth applyWaveComputeLanes = %v", err)
	}
	uh := unwiredSrv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, queryPlaybooksPath, ""},
		{http.MethodPost, queryPlaybooksResolvePath, `{"playbook_id":"service_story_citation"}`},
	} {
		rec := httptest.NewRecorder()
		uh.ServeHTTP(rec, queryPlaybooksReq(tc.method, tc.path, tc.body, "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unwired %s %s = %d retry=%q body=%q, want 503 unconfigured", tc.method, tc.path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
	}
}

func TestQueryPlaybooksBootOnIndependentLanesAndSharedTelemetry(t *testing.T) {
	t.Parallel()

	// Pin storeless CoreServeDeps fields.
	deps := queryPlaybooksMuxDeps(bootEnv(map[string]string{
		g2PureQueryProfileEnv: "local_lightweight",
	}), "key", nil, slog.New(slog.DiscardHandler))
	if deps.DB != nil || deps.Graph != nil || deps.GraphVerify != nil || deps.GraphDriven || deps.GraphBackend != "" {
		t.Fatalf("mux deps carry store fields: %+v", deps)
	}
	if deps.ScopedTokenResolver != nil || deps.BrowserSessionResolver != nil || deps.GovernanceAudit != nil {
		t.Fatalf("mux deps carry resolvers/audit: %+v", deps)
	}
	if deps.Getenv(g2PureQueryProfileEnv) != "" || deps.APIKey != "key" || !deps.AuthEnforcementConfigured || deps.Profile != queryPlaybooksProfile {
		t.Fatalf("mux deps auth/profile mismatch: %+v", deps)
	}

	// Independent lane toggle: GET ON, POST OFF -> GET local 200, POST forwards to core.
	coreA, hitsA := countingCore(t)
	bA := &boot{}
	t.Cleanup(func() { closePools(bA.closers(), poolCloseTimeout, nil) })
	srvA := api.NewServer(coreA.URL, "key")
	if err := applyWaveComputeLanes(srvA, queryPlaybooksWirers(), waveLaneBootDeps{
		Boot:   bA,
		Server: srvA,
		Getenv: bootEnv(map[string]string{api.QueryPlaybooksComputeEnvVar: "1"}),
		APIKey: "key",
	}); err != nil {
		t.Fatalf("GET-only applyWaveComputeLanes = %v", err)
	}
	hA := srvA.Handler(api.DefaultV0Sunset)
	pbID, resolveBody := firstPlaybookResolveBodyFromList(t, hA, "Bearer key")
	if hitsA.Load() != 0 {
		t.Fatalf("GET-only hit core: %d", hitsA.Load())
	}
	recPostOff := httptest.NewRecorder()
	hA.ServeHTTP(recPostOff, queryPlaybooksReq(http.MethodPost, queryPlaybooksResolvePath, resolveBody, "Bearer key"))
	if recPostOff.Code != http.StatusOK || hitsA.Load() != 1 {
		t.Fatalf("POST OFF while GET ON = %d hits=%d, want 200 core forward (1 hit)", recPostOff.Code, hitsA.Load())
	}

	// Both ON on one *boot: single OTEL closer, 0 PG/Neo4j/poolbudget, telemetry built once.
	screamCore := screamingCore(t)
	defer screamCore.Close()
	bBoth := &boot{}
	t.Cleanup(func() { closePools(bBoth.closers(), poolCloseTimeout, nil) })
	var telBuilds atomic.Int32
	srvBoth := api.NewServer(screamCore.URL, "key")
	getBoth := bootEnv(map[string]string{
		api.QueryPlaybooksComputeEnvVar:        "true",
		api.QueryPlaybooksResolveComputeEnvVar: "1",
		g2PureQueryProfileEnv:                  " production ",
	})
	if err := applyWaveComputeLanes(srvBoth, queryPlaybooksWirers(), waveLaneBootDeps{
		Boot:   bBoth,
		Server: srvBoth,
		Getenv: getBoth,
		APIKey: "key",
		buildTelemetry: func(g func(string) string, l *slog.Logger) (*telemetry, error) {
			telBuilds.Add(1)
			return telemetryBuilder(g, l)
		},
	}); err != nil {
		t.Fatalf("both-ON applyWaveComputeLanes = %v", err)
	}
	if telBuilds.Load() != 1 {
		t.Fatalf("telemetry built %d times across 2 lanes, want 1", telBuilds.Load())
	}
	if names := closerNames(bBoth); len(names) != 1 || names[0] != otelProvidersCloser {
		t.Fatalf("closers = %v, want [%s] (0 PG, 0 Neo4j)", names, otelProvidersCloser)
	}
	if len(bBoth.wavePrimaryPools) != 0 {
		t.Fatalf("wavePrimaryPools = %v, want empty (0 poolbudget)", bBoth.wavePrimaryPools)
	}

	// Direct handler invocation rewrites /api/v1/ (including RawPath) and preserves 404 on trailing slash.
	directH, missing, err := wireQueryPlaybooksLane(waveLaneBootDeps{
		Boot:   bBoth,
		Server: srvBoth,
		Getenv: getBoth,
		APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errors.New("should reuse bBoth.waveTelemetry")
		},
	})
	if err != nil || len(missing) != 0 || directH == nil {
		t.Fatalf("direct wire = (%v, %v, %v), want wired handler", directH, missing, err)
	}
	for _, tc := range []struct {
		method, target, body string
		wantCode             int
	}{
		{http.MethodGet, queryPlaybooksV1Path, "", http.StatusOK},
		{http.MethodPost, queryPlaybooksResolveV1Path, resolveBody, http.StatusOK},
		{http.MethodGet, queryPlaybooksV1Path + "/", "", http.StatusNotFound},
		{http.MethodPost, queryPlaybooksResolveV1Path + "/", resolveBody, http.StatusNotFound},
	} {
		req := queryPlaybooksReq(tc.method, tc.target, tc.body, "Bearer key")
		req.URL.RawPath = tc.target
		rec := httptest.NewRecorder()
		directH.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Fatalf("direct %s %s = %d %q, want %d", tc.method, tc.target, rec.Code, rec.Body.String(), tc.wantCode)
		}
		if tc.wantCode == http.StatusOK && !strings.Contains(rec.Body.String(), pbID) {
			t.Errorf("direct %s %s body missing %q: %q", tc.method, tc.target, pbID, rec.Body.String())
		}
	}
}

func TestQueryPlaybooksBootOnErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("telemetry build error refuses boot under flag name", func(t *testing.T) {
		t.Parallel()
		errBoom := errors.New("otel boom")
		srv := api.NewServer("http://core.invalid", "key")
		err := applyWaveComputeLanes(srv, queryPlaybooksWirers(), waveLaneBootDeps{
			Boot:   &boot{},
			Server: srv,
			Getenv: bootEnv(map[string]string{api.QueryPlaybooksComputeEnvVar: "1"}),
			APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		})
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), api.QueryPlaybooksComputeEnvVar) {
			t.Fatalf("err = %v, want %v naming %s", err, errBoom, api.QueryPlaybooksComputeEnvVar)
		}
	})

	t.Run("mux build error refuses boot cleanly", func(t *testing.T) {
		t.Parallel()
		errMux := errors.New("mux boom")
		_, _, err := wireQueryPlaybooksLaneWith(waveLaneBootDeps{
			Getenv: bootEnv(nil),
			APIKey: "key",
		}, func(coreserve.CoreServeDeps) (http.Handler, error) {
			return nil, errMux
		})
		if !errors.Is(err, errMux) {
			t.Fatalf("err = %v, want %v", err, errMux)
		}
	})
}

func TestQueryPlaybooksBinaryBuildFullStack(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv(api.QueryPlaybooksComputeEnvVar, "1")
	t.Setenv(api.QueryPlaybooksResolveComputeEnvVar, "true")
	t.Setenv("ESHU_QUERY_PROFILE", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	core := screamingCore(t)
	defer core.Close()

	handler, err := testHandler(t, newServer(core.URL, "key", nil))
	if err != nil {
		t.Fatalf("build() with flags ON = %v", err)
	}

	pbID, resolveBody := firstPlaybookResolveBodyFromList(t, handler, "Bearer key")
	for _, tc := range []struct {
		method, path, body string
		wantCode           int
		wantV1             bool
	}{
		{http.MethodGet, queryPlaybooksPath, "", http.StatusOK, false},
		{http.MethodGet, queryPlaybooksV1Path, "", http.StatusOK, true},
		{http.MethodPost, queryPlaybooksResolvePath, resolveBody, http.StatusOK, false},
		{http.MethodPost, queryPlaybooksResolveV1Path, resolveBody, http.StatusOK, true},
		{http.MethodGet, queryPlaybooksPath + "/", "", http.StatusNotFound, false},
		{http.MethodPost, queryPlaybooksResolvePath + "/", resolveBody, http.StatusNotFound, false},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, queryPlaybooksReq(tc.method, tc.path, tc.body, "Bearer key"))
		if rec.Code != tc.wantCode {
			t.Fatalf("build() %s %s = %d %q, want %d", tc.method, tc.path, rec.Code, rec.Body.String(), tc.wantCode)
		}
		if tc.wantCode == http.StatusOK && !strings.Contains(rec.Body.String(), pbID) {
			t.Errorf("build() %s %s missing %q", tc.method, tc.path, pbID)
		}
		if tc.wantV1 && rec.Header().Get("Deprecation") != "" {
			t.Errorf("build() v1 %s carried Deprecation=%q", tc.path, rec.Header().Get("Deprecation"))
		}
	}

	// Keyless and empty-APIKey builds reject with 401 and zero core hits.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, queryPlaybooksPath, ""},
		{http.MethodPost, queryPlaybooksResolvePath, resolveBody},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, queryPlaybooksReq(tc.method, tc.path, tc.body, ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("build() keyless %s %s = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	emptyHandler, err := testHandler(t, newServer(core.URL, "", nil))
	if err != nil {
		t.Fatalf("build(empty apiKey) = %v", err)
	}
	emptyRec := httptest.NewRecorder()
	emptyHandler.ServeHTTP(emptyRec, queryPlaybooksReq(http.MethodGet, queryPlaybooksPath, "", "Bearer key"))
	if emptyRec.Code != http.StatusUnauthorized {
		t.Fatalf("build(empty apiKey) = %d, want 401", emptyRec.Code)
	}

	// Foreign bearer and browser session cookie relay explicitly to core for both routes.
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
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, queryPlaybooksPath, ""},
		{http.MethodPost, queryPlaybooksResolvePath, resolveBody},
	} {
		fRec := httptest.NewRecorder()
		relayHandler.ServeHTTP(fRec, queryPlaybooksReq(tc.method, tc.path, tc.body, "Bearer foreign-scoped-token"))
		if fRec.Code != http.StatusOK || fRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("foreign %s %s = %d %q, want 200 relay", tc.method, tc.path, fRec.Code, fRec.Body.String())
		}
		cReq := queryPlaybooksReq(tc.method, tc.path, tc.body, "")
		cReq.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
		cRec := httptest.NewRecorder()
		relayHandler.ServeHTTP(cRec, cReq)
		if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("cookie %s %s = %d %q, want 200 relay", tc.method, tc.path, cRec.Code, cRec.Body.String())
		}
	}
	if relayHits.Load() != 4 {
		t.Fatalf("relayHits = %d, want 4", relayHits.Load())
	}
}
