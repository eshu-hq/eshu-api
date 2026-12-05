// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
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

type g2PureCountingResolver struct {
	calls atomic.Int32
	err   error
}

func (r *g2PureCountingResolver) ResolveScopedToken(context.Context, string) (coreserve.AuthContext, bool, error) {
	r.calls.Add(1)
	return coreserve.AuthContext{}, false, r.err
}

func g2PureBootEnv(vals map[string]string) func(string) string {
	return func(k string) string {
		if vals == nil {
			return ""
		}
		return vals[k]
	}
}

func g2PureAuthedReq(method, path, body, key string) *http.Request {
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, bodyReader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return req
}

func TestG2PureBootBothFlagsOffReadsOnlyFlags(t *testing.T) {
	t.Parallel()

	var readKeys []string
	getenv := func(k string) string {
		readKeys = append(readKeys, k)
		return ""
	}
	var logs bytes.Buffer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "secret-key")
	if err := applyG2PureCompute(srv, getenv, "secret-key", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyG2PureCompute: %v", err)
	}
	if len(readKeys) != 2 || readKeys[0] != api.SurfaceInventoryComputeEnvVar || readKeys[1] != api.VisualizationsComputeEnvVar {
		t.Fatalf("readKeys = %v, want only the two compute flags", readKeys)
	}
	if logs.Len() != 0 {
		t.Fatalf("logs = %s, want silent when flags are off", logs.String())
	}

	h := srv.Handler("")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, g2PureAuthedReq(http.MethodGet, "/api/v0/surface-inventory", "", "secret-key"))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("flag-off status = %d, want 418 from stub core", rec.Code)
	}
}

func TestG2PureBootRefusesNonProductionQueryProfile(t *testing.T) {
	t.Parallel()

	invalid := []string{"local_lightweight", "staging", "PRODUCTION", "dev"}
	valid := []string{"", "   ", "production", "  production  "}

	for _, flag := range []string{api.SurfaceInventoryComputeEnvVar, api.VisualizationsComputeEnvVar} {
		for _, prof := range invalid {
			t.Run(flag+"="+prof, func(t *testing.T) {
				t.Parallel()
				srv := api.NewServer("https://core.invalid:8443", "secret-key")
				err := applyG2PureCompute(srv, g2PureBootEnv(map[string]string{
					flag:                  "1",
					g2PureQueryProfileEnv: prof,
				}), "secret-key", nil)
				if err == nil {
					t.Fatalf("expected error for %s=%q", g2PureQueryProfileEnv, prof)
				}
				if !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), prof) {
					t.Fatalf("err = %q, want profile var and invalid value named", err.Error())
				}
			})
		}
		for _, prof := range valid {
			t.Run("valid_"+flag+"_"+prof, func(t *testing.T) {
				t.Parallel()
				srv := api.NewServer("https://core.invalid:8443", "secret-key")
				err := applyG2PureCompute(srv, g2PureBootEnv(map[string]string{
					flag:                  " True ",
					g2PureQueryProfileEnv: prof,
				}), "secret-key", nil)
				if err != nil {
					t.Fatalf("unexpected error for %s=%q: %v", g2PureQueryProfileEnv, prof, err)
				}
			})
		}
	}
}

func TestG2PureBootEmptyAPIKeyLeavesLibrariesNil(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("core called unexpectedly")
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "auth-key")
	err := applyG2PureCompute(srv, g2PureBootEnv(map[string]string{
		api.SurfaceInventoryComputeEnvVar: "1",
		api.VisualizationsComputeEnvVar:   "true",
	}), "", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("applyG2PureCompute: %v", err)
	}

	raw := logs.String()
	var errCount int
	var hasMissing bool
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err == nil && entry["level"] == "ERROR" {
			errCount++
			if missing, _ := entry["missing"].(string); strings.Contains(missing, "enforcement source (shared key)") {
				hasMissing = true
			}
		}
	}
	if errCount != 1 || !hasMissing {
		t.Fatalf("logs = %s, want 1 ERROR naming enforcement source (shared key)", raw)
	}

	h := srv.Handler("")
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v0/surface-inventory", ""},
		{http.MethodPost, "/api/v0/visualizations/derive", `{"view":"service_story"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2PureAuthedReq(tc.method, tc.path, tc.body, "auth-key"))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s status = %d, want 503 when library slot is nil", tc.method, tc.path, rec.Code)
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Fatalf("%s %s unexpected Retry-After on unconfigured 503", tc.method, tc.path)
		}
	}
}

func TestG2PureBootPerEnabledLaneAndFullBuild(t *testing.T) {
	t.Run("surface only", func(t *testing.T) {
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		srv := api.NewServer(core.URL, "secret-key")
		err := applyG2PureCompute(srv, g2PureBootEnv(map[string]string{
			api.SurfaceInventoryComputeEnvVar: "TRUE",
		}), "secret-key", nil)
		if err != nil {
			t.Fatalf("applyG2PureCompute: %v", err)
		}

		h := srv.Handler("")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2PureAuthedReq(http.MethodGet, "/api/v0/surface-inventory", "", "secret-key"))
		if rec.Code != http.StatusOK || coreHits.Load() != 0 {
			t.Fatalf("surface status=%d coreHits=%d, want 200 and 0", rec.Code, coreHits.Load())
		}

		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, g2PureAuthedReq(http.MethodPost, "/api/v0/visualizations/derive", `{"view":"service_story"}`, "secret-key"))
		if rec2.Code != http.StatusTeapot || coreHits.Load() != 1 {
			t.Fatalf("viz unflipped status=%d coreHits=%d, want 418 and 1", rec2.Code, coreHits.Load())
		}
	})

	t.Run("visualizations only", func(t *testing.T) {
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		srv := api.NewServer(core.URL, "secret-key")
		err := applyG2PureCompute(srv, g2PureBootEnv(map[string]string{
			api.VisualizationsComputeEnvVar: "true",
		}), "secret-key", nil)
		if err != nil {
			t.Fatalf("applyG2PureCompute: %v", err)
		}

		h := srv.Handler("")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2PureAuthedReq(http.MethodPost, "/api/v0/visualizations/derive", `{"view":"service_story"}`, "secret-key"))
		if rec.Code != http.StatusOK || coreHits.Load() != 0 {
			t.Fatalf("viz status=%d coreHits=%d, want 200 and 0", rec.Code, coreHits.Load())
		}

		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, g2PureAuthedReq(http.MethodGet, "/api/v0/surface-inventory", "", "secret-key"))
		if rec2.Code != http.StatusTeapot || coreHits.Load() != 1 {
			t.Fatalf("surface unflipped status=%d coreHits=%d, want 418 and 1", rec2.Code, coreHits.Load())
		}
	})

	t.Run("empty apiKey via s.build logs missing enforcement source and serves 401", func(t *testing.T) {
		var buildLogs bytes.Buffer
		t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
		s := newServer("https://core.invalid:8443", "", slog.New(slog.NewJSONHandler(&buildLogs, nil)))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(): %v", err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		if !strings.Contains(buildLogs.String(), "enforcement source (shared key)") {
			t.Fatalf("build logs = %s, want missing enforcement source", buildLogs.String())
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, g2PureAuthedReq(http.MethodGet, "/api/v0/surface-inventory", "", "any-key"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty-key build status = %d, want 401", rec.Code)
		}
	})

	t.Run("full server build wires both", func(t *testing.T) {
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
		t.Setenv(api.VisualizationsComputeEnvVar, "true")

		s := newServer(core.URL, "secret-key", slog.New(slog.DiscardHandler))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(): %v", err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

		rec1 := httptest.NewRecorder()
		b.handler.ServeHTTP(rec1, g2PureAuthedReq(http.MethodGet, "/api/v0/surface-inventory", "", "secret-key"))
		if rec1.Code != http.StatusOK {
			t.Fatalf("surface build status=%d body=%s", rec1.Code, rec1.Body.String())
		}

		rec2 := httptest.NewRecorder()
		b.handler.ServeHTTP(rec2, g2PureAuthedReq(http.MethodPost, "/api/v0/visualizations/derive", `{"view":"service_story"}`, "secret-key"))
		if rec2.Code != http.StatusOK {
			t.Fatalf("viz build status=%d body=%s", rec2.Code, rec2.Body.String())
		}
		if coreHits.Load() != 0 {
			t.Fatalf("coreHits = %d, want 0", coreHits.Load())
		}
	})
}

func TestG2PureMuxDepsAndCarveOutCharacterization(t *testing.T) {
	t.Parallel()

	deps := g2PureMuxDeps(g2PureBootEnv(map[string]string{
		"ESHU_QUERY_PROFILE": "local_lightweight",
	}), "key", slog.New(slog.DiscardHandler))
	if deps.DB != nil || deps.Graph != nil || deps.ScopedTokenResolver != nil || deps.BrowserSessionResolver != nil || deps.GovernanceAudit != nil || deps.Instruments != nil {
		t.Fatalf("deps = %+v, want nil stores/resolvers/audit/instruments", deps)
	}
	if deps.Getenv("ESHU_QUERY_PROFILE") != "" {
		t.Fatalf("mux Getenv leaked value %q, want empty", deps.Getenv("ESHU_QUERY_PROFILE"))
	}
	if deps.APIKey != "key" || !deps.AuthEnforcementConfigured || deps.Profile != g2PureQueryProfile {
		t.Fatalf("deps = %+v, want enforced production profile", deps)
	}

	resolver := &g2PureCountingResolver{}
	withResolver := deps
	withResolver.ScopedTokenResolver = resolver
	coreLike, err := coreserve.NewCoreServeMux(withResolver)
	if err != nil {
		t.Fatalf("NewCoreServeMux(withResolver): %v", err)
	}

	errResolver := &g2PureCountingResolver{err: errors.New("identity lookup failed")}
	withErrResolver := deps
	withErrResolver.ScopedTokenResolver = errResolver
	coreLikeErr, err := coreserve.NewCoreServeMux(withErrResolver)
	if err != nil {
		t.Fatalf("NewCoreServeMux(withErrResolver): %v", err)
	}

	local, err := buildG2PureMux(nil, "key", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildG2PureMux: %v", err)
	}

	routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v0/surface-inventory", ""},
		{http.MethodPost, "/api/v0/visualizations/derive", `{"view":"service_story"}`},
	}

	for _, rt := range routes {
		beforeCalls := resolver.calls.Load()
		recCore := httptest.NewRecorder()
		coreLike.ServeHTTP(recCore, g2PureAuthedReq(rt.method, rt.path, rt.body, "key"))
		if recCore.Code != http.StatusOK || resolver.calls.Load() != beforeCalls+1 {
			t.Fatalf("%s %s coreLike status=%d resolverCalls=%d, want 200 and +1",
				rt.method, rt.path, recCore.Code, resolver.calls.Load()-beforeCalls)
		}

		// Mirror content_carveout_test.go: an erroring ScopedTokenResolver rejects
		// even the shared key with 401 on coreLike while the local mux serves 200.
		// (querycontract.ErrIdentityStoreUnavailable is not exported by coreserve@v0.8.2.)
		beforeErrCalls := errResolver.calls.Load()
		recCoreErr := httptest.NewRecorder()
		coreLikeErr.ServeHTTP(recCoreErr, g2PureAuthedReq(rt.method, rt.path, rt.body, "key"))
		if recCoreErr.Code != http.StatusUnauthorized || errResolver.calls.Load() != beforeErrCalls+1 {
			t.Fatalf("%s %s coreLikeErr status=%d resolverCalls=%d, want 401 and +1",
				rt.method, rt.path, recCoreErr.Code, errResolver.calls.Load()-beforeErrCalls)
		}

		recLocal := httptest.NewRecorder()
		local.ServeHTTP(recLocal, g2PureAuthedReq(rt.method, rt.path, rt.body, "key"))
		if recLocal.Code != http.StatusOK {
			t.Fatalf("%s %s local shared-key status=%d, want 200", rt.method, rt.path, recLocal.Code)
		}
		recAnon := httptest.NewRecorder()
		local.ServeHTTP(recAnon, g2PureAuthedReq(rt.method, rt.path, rt.body, ""))
		if recAnon.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s local unauthed status=%d, want 401", rt.method, rt.path, recAnon.Code)
		}
		recWrong := httptest.NewRecorder()
		local.ServeHTTP(recWrong, g2PureAuthedReq(rt.method, rt.path, rt.body, "wrong-scoped-token"))
		if recWrong.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s local wrong-bearer status=%d, want 401", rt.method, rt.path, recWrong.Code)
		}
	}
}
