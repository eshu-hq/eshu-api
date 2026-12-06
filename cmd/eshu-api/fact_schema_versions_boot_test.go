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
	factSchemaVersionsPath        = "/api/v0/fact-schema-versions"
	factSchemaVersionsV1Path      = "/api/v1/fact-schema-versions"
	factSchemaVersionsBlankPath   = "/api/v0/fact-schema-versions/%20"
	factSchemaVersionsBlankV1Path = "/api/v1/fact-schema-versions/%20"
	factSchemaVersionsMissingPath = "/api/v0/fact-schema-versions/nonexistent-kind"
	factSchemaVersionsFileSlash   = "/api/v0/fact-schema-versions/file/"
	factSchemaVersionsFileSubtree = "/api/v0/fact-schema-versions/file/extra"
	factSchemaVersionsFileV1Sub   = "/api/v1/fact-schema-versions/file/extra"
)

func firstRegisteredFactSchemaKind(t *testing.T, h http.Handler, auth string) (string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, factSchemaReq(factSchemaVersionsPath+"?limit=1", auth, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("discover fact kind: status = %d; body=%q", rec.Code, rec.Body.String())
	}
	var doc struct {
		FactSchemaVersions []struct {
			FactKind      string `json:"fact_kind"`
			SchemaVersion string `json:"schema_version"`
		} `json:"fact_schema_versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.FactSchemaVersions) == 0 {
		t.Fatalf("discover fact kind: err=%v body=%q", err, rec.Body.String())
	}
	return doc.FactSchemaVersions[0].FactKind, doc.FactSchemaVersions[0].SchemaVersion
}

func factSchemaReq(target, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

func factSchemaWirers() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneFactSchemaVersions:     wireFactSchemaVersionsLane,
		api.WaveLaneFactSchemaVersionsKind: wireFactSchemaVersionsLane,
	}
}

func TestFactSchemaVersionsInitRegistersWaveLaneWirers(t *testing.T) {
	t.Parallel()
	for _, lane := range []api.WaveComputeLane{api.WaveLaneFactSchemaVersions, api.WaveLaneFactSchemaVersionsKind} {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("init() did not register %s wirer", lane)
		}
	}
}

func TestFactSchemaVersionsBootOffTouchesNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{}}
	b := &boot{}
	var telCalls int
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, factSchemaWirers(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			telCalls++
			return nil, errors.New("unexpected telemetry build when OFF")
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if telCalls != 0 || len(closerNames(b)) != 0 {
		t.Fatalf("OFF telemetry=%d closers=%v, want 0 and none", telCalls, closerNames(b))
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, target := range []string{factSchemaVersionsPath, factSchemaVersionsMissingPath} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, factSchemaReq(target, "Bearer key", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF %s status = %d, want 200 core forward", target, rec.Code)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestFactSchemaVersionsBootRefusesNonProductionQueryProfile(t *testing.T) {
	t.Parallel()

	invalid := []string{"local_lightweight", "staging", "PRODUCTION", "dev"}
	valid := []string{"", "   ", "production", "  production  "}
	for _, flag := range []string{api.FactSchemaVersionsComputeEnvVar, api.FactSchemaVersionsKindComputeEnvVar} {
		for _, prof := range invalid {
			t.Run(flag+"="+prof, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				var telCalls int
				srv := api.NewServer("https://core.invalid:8443", "key")
				err := applyWaveComputeLanes(srv, factSchemaWirers(), waveLaneBootDeps{
					Boot: b, Server: srv, APIKey: "key",
					Getenv: bootEnv(map[string]string{flag: "1", g2PureQueryProfileEnv: prof}),
					buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
						telCalls++
						return nil, errors.New("should not build telemetry for invalid profile")
					},
				})
				if err == nil || !strings.Contains(err.Error(), flag) || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), prof) {
					t.Fatalf("err = %v, want flag, profile var, and value named", err)
				}
				if telCalls != 0 || len(closerNames(b)) != 0 {
					t.Fatalf("invalid profile touched telemetry: telCalls=%d closers=%v", telCalls, closerNames(b))
				}
			})
		}
		for _, prof := range valid {
			t.Run("valid_"+flag+"_"+prof, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				srv := api.NewServer("https://core.invalid:8443", "key")
				if err := applyWaveComputeLanes(srv, factSchemaWirers(), waveLaneBootDeps{
					Boot: b, Server: srv, APIKey: "key",
					Getenv: bootEnv(map[string]string{flag: "true", g2PureQueryProfileEnv: prof}),
				}); err != nil {
					t.Fatalf("unexpected error for %s=%q: %v", g2PureQueryProfileEnv, prof, err)
				}
			})
		}
	}
}

func TestFactSchemaVersionsBootOnEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(map[string]string{
		api.FactSchemaVersionsComputeEnvVar:     "1",
		api.FactSchemaVersionsKindComputeEnvVar: "true",
	})
	log, buf := bootLog()
	var telCalls int
	srv := api.NewServer(core.URL, "")
	if err := applyWaveComputeLanes(srv, factSchemaWirers(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "", Log: log,
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			telCalls++
			return nil, errors.New("unexpected telemetry build with empty APIKey")
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes empty APIKey = %v", err)
	}
	if telCalls != 0 || len(closerNames(b)) != 0 {
		t.Fatalf("empty APIKey telemetry=%d closers=%v, want 0 and none", telCalls, closerNames(b))
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "enforcement source (shared key)") {
		t.Errorf("logs = %s, want missing enforcement source error", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, target := range []string{factSchemaVersionsPath, factSchemaVersionsMissingPath} {
		for _, auth := range []string{"", "Bearer any-key"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, factSchemaReq(target, auth, ""))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("target=%s auth=%q status = %d, want 401 at g2ReadGate", target, auth, rec.Code)
			}
		}
	}

	unwiredSrv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(unwiredSrv, factSchemaWirers(), waveLaneBootDeps{
		Boot: &boot{}, Server: unwiredSrv, Getenv: get, APIKey: "", Log: log,
	}); err != nil {
		t.Fatalf("defense-in-depth applyWaveComputeLanes = %v", err)
	}
	for _, target := range []string{factSchemaVersionsPath, factSchemaVersionsMissingPath} {
		rec := httptest.NewRecorder()
		unwiredSrv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, factSchemaReq(target, "Bearer key", ""))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("defense-in-depth %s = %d retry=%q body=%q, want 503 unconfigured",
				target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
	}
}

func TestFactSchemaVersionsBootOnSharedMuxTelemetryAndDirectV1(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(map[string]string{
		api.FactSchemaVersionsComputeEnvVar:     "1",
		api.FactSchemaVersionsKindComputeEnvVar: "true",
	})
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")

	var muxBuilds atomic.Int32
	countingWirer := func(deps waveLaneBootDeps) (http.Handler, []string, error) {
		return wireFactSchemaVersionsLaneWith(deps, func(d coreserve.CoreServeDeps) (http.Handler, error) {
			muxBuilds.Add(1)
			return coreserve.NewCoreServeMux(d)
		})
	}
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneFactSchemaVersions:     countingWirer,
		api.WaveLaneFactSchemaVersionsKind: countingWirer,
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "key", Log: log,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes ON = %v", err)
	}
	if got := muxBuilds.Load(); got != 1 {
		t.Fatalf("muxBuilds across both lanes = %d, want 1 (shared per boot)", got)
	}
	if names := closerNames(b); len(names) != 1 || names[0] != otelProvidersCloser || len(b.wavePrimaryPools) != 0 {
		t.Fatalf("closers=%v wavePrimaryPools=%v, want [%s] and empty", names, b.wavePrimaryPools, otelProvidersCloser)
	}
	if !strings.Contains(buf.String(), `"msg":"wave compute lane wired"`) {
		t.Errorf("logs = %s, want wired info log", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	knownKind, knownVer := firstRegisteredFactSchemaKind(t, h, "Bearer key")
	kindV0 := factSchemaVersionsPath + "/" + knownKind
	kindV1 := factSchemaVersionsV1Path + "/" + knownKind

	for _, tc := range []struct {
		name     string
		target   string
		wantCode int
	}{
		{"list default", factSchemaVersionsPath, http.StatusOK},
		{"list limit=5", factSchemaVersionsPath + "?limit=5", http.StatusOK},
		{"list v1", factSchemaVersionsV1Path, http.StatusOK},
		{"list limit=0", factSchemaVersionsPath + "?limit=0", http.StatusBadRequest},
		{"list trailing slash", factSchemaVersionsPath + "/", http.StatusNotFound},
		{"detail known", kindV0, http.StatusOK},
		{"detail candidate", kindV0 + "?candidate=" + knownVer, http.StatusOK},
		{"detail v1", kindV1, http.StatusOK},
		{"detail blank", factSchemaVersionsBlankPath, http.StatusBadRequest},
		{"detail unknown", factSchemaVersionsMissingPath, http.StatusNotFound},
		{"detail trailing slash", kindV0 + "/", http.StatusNotFound},
		{"detail file trailing slash", factSchemaVersionsFileSlash, http.StatusNotFound},
		{"detail multi-segment", kindV0 + "/extra", http.StatusNotFound},
		{"detail file multi-segment", factSchemaVersionsFileSubtree, http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, factSchemaReq(tc.target, "Bearer key", ""))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s (%s): status = %d, want %d; body=%q", tc.name, tc.target, rec.Code, tc.wantCode, rec.Body.String())
		}
	}

	// Independent boot reusing existing waveTelemetry allocates zero new OTEL providers.
	bReuse := &boot{waveTelemetry: b.waveTelemetry}
	var secondTelCalls int
	directH, missing, err := wireFactSchemaVersionsLane(waveLaneBootDeps{
		Boot: bReuse, Server: srv, Getenv: get, APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			secondTelCalls++
			return nil, errors.New("should reuse bReuse.waveTelemetry")
		},
	})
	if err != nil || len(missing) != 0 || directH == nil || secondTelCalls != 0 || len(closerNames(bReuse)) != 0 {
		t.Fatalf("reuse wire = (%v, %v, %v) tel=%d closers=%v", directH, missing, err, secondTelCalls, closerNames(bReuse))
	}

	for _, tc := range []struct {
		name, target string
		wantCode     int
	}{
		{"direct v1 list", factSchemaVersionsV1Path, http.StatusOK},
		{"direct v1 detail", kindV1, http.StatusOK},
		{"direct v1 blank rawpath", factSchemaVersionsBlankV1Path, http.StatusBadRequest},
		{"direct v1 list slash", factSchemaVersionsV1Path + "/", http.StatusNotFound},
		{"direct v1 detail slash", kindV1 + "/", http.StatusNotFound},
		{"direct v1 subtree", factSchemaVersionsFileV1Sub, http.StatusNotFound},
	} {
		req := factSchemaReq(tc.target, "Bearer key", "")
		req.URL.RawPath = tc.target
		rec := httptest.NewRecorder()
		directH.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Fatalf("%s: status = %d, want %d; body=%q", tc.name, rec.Code, tc.wantCode, rec.Body.String())
		}
	}
}

func TestFactSchemaVersionsBootIndependentToggleAndErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("list ON kind OFF toggles independently", func(t *testing.T) {
		t.Parallel()
		core, hits := countingCore(t)
		b := &boot{}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		srv := api.NewServer(core.URL, "key")
		if err := applyWaveComputeLanes(srv, factSchemaWirers(), waveLaneBootDeps{
			Boot: b, Server: srv, APIKey: "key",
			Getenv: bootEnv(map[string]string{api.FactSchemaVersionsComputeEnvVar: "1"}),
		}); err != nil {
			t.Fatalf("applyWaveComputeLanes = %v", err)
		}
		h := srv.Handler(api.DefaultV0Sunset)
		recList := httptest.NewRecorder()
		h.ServeHTTP(recList, factSchemaReq(factSchemaVersionsPath, "Bearer key", ""))
		if recList.Code != http.StatusOK || hits.Load() != 0 {
			t.Fatalf("list ON = %d hits=%d, want 200 and 0 core", recList.Code, hits.Load())
		}
		recKind := httptest.NewRecorder()
		h.ServeHTTP(recKind, factSchemaReq(factSchemaVersionsMissingPath, "Bearer key", ""))
		if recKind.Code != http.StatusOK || hits.Load() != 1 {
			t.Fatalf("kind OFF = %d hits=%d, want 200 and 1 core", recKind.Code, hits.Load())
		}
	})

	t.Run("telemetry error refuses boot under flag name", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		errBoom := errors.New("otel boom")
		err := applyWaveComputeLanes(srv, factSchemaWirers(), waveLaneBootDeps{
			Boot: b, Server: srv, APIKey: "key",
			Getenv: bootEnv(map[string]string{api.FactSchemaVersionsComputeEnvVar: "1"}),
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		})
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), api.FactSchemaVersionsComputeEnvVar) {
			t.Fatalf("err = %v, want %v naming %s", err, errBoom, api.FactSchemaVersionsComputeEnvVar)
		}
	})

	t.Run("mux error refuses boot cleanly", func(t *testing.T) {
		t.Parallel()
		errMux := errors.New("mux boom")
		if _, _, err := wireFactSchemaVersionsLaneWith(waveLaneBootDeps{APIKey: "key"}, func(coreserve.CoreServeDeps) (http.Handler, error) {
			return nil, errMux
		}); !errors.Is(err, errMux) {
			t.Fatalf("err = %v, want %v", err, errMux)
		}
	})

	t.Run("mux deps enforce storeless production posture", func(t *testing.T) {
		t.Parallel()
		deps := factSchemaVersionsMuxDeps(bootEnv(map[string]string{
			"ESHU_QUERY_PROFILE": "local_lightweight",
		}), "key", nil, slog.New(slog.DiscardHandler))
		if deps.DB != nil || deps.Graph != nil || deps.GraphVerify != nil || deps.GraphDriven || deps.GraphBackend != "" ||
			deps.ScopedTokenResolver != nil || deps.BrowserSessionResolver != nil || deps.GovernanceAudit != nil {
			t.Fatalf("deps = %+v, want storeless nil DB/Graph/resolvers/audit", deps)
		}
		if deps.Getenv("ESHU_QUERY_PROFILE") != "" || deps.APIKey != "key" || !deps.AuthEnforcementConfigured || deps.Profile != factSchemaVersionsQueryProfile {
			t.Fatalf("deps = %+v, want isolated getenv and enforced production profile", deps)
		}
	})
}

func TestFactSchemaVersionsBinaryBuildFullStack(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv(api.FactSchemaVersionsComputeEnvVar, "1")
	t.Setenv(api.FactSchemaVersionsKindComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_QUERY_PROFILE", "")

	core := screamingCore(t)
	defer core.Close()

	h, err := testHandler(t, newServer(core.URL, "key", nil))
	if err != nil {
		t.Fatalf("build() with flags ON = %v", err)
	}

	knownKind, _ := firstRegisteredFactSchemaKind(t, h, "Bearer key")
	kindV0 := factSchemaVersionsPath + "/" + knownKind
	kindV1 := factSchemaVersionsV1Path + "/" + knownKind

	for _, target := range []string{
		factSchemaVersionsPath,
		factSchemaVersionsV1Path,
		kindV0,
		kindV1,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, factSchemaReq(target, "Bearer key", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("build() %s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("build() %s invalid json: %v", target, err)
		}
		if strings.HasPrefix(target, "/api/v1/") && rec.Header().Get("Deprecation") != "" {
			t.Fatalf("build() %s carried Deprecation=%q", target, rec.Header().Get("Deprecation"))
		}
	}

	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, factSchemaReq(factSchemaVersionsPath, "", ""))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("build() keyless = %d, want 401", unauthRec.Code)
	}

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
	for _, target := range []string{factSchemaVersionsPath, kindV0} {
		fRec := httptest.NewRecorder()
		relayH.ServeHTTP(fRec, factSchemaReq(target, "Bearer foreign-scoped-token", ""))
		if fRec.Code != http.StatusOK || fRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("foreign %s = %d %q, want 200 core relay", target, fRec.Code, fRec.Body.String())
		}
		cReq := factSchemaReq(target, "", "")
		cReq.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
		cRec := httptest.NewRecorder()
		relayH.ServeHTTP(cRec, cReq)
		if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("cookie %s = %d %q, want 200 core relay", target, cRec.Code, cRec.Body.String())
		}
	}
	if relayHits.Load() != 4 {
		t.Fatalf("relayHits = %d, want 4", relayHits.Load())
	}

	emptyH, err := testHandler(t, newServer(core.URL, "", nil))
	if err != nil {
		t.Fatalf("build(empty apiKey) = %v", err)
	}
	emptyRec := httptest.NewRecorder()
	emptyH.ServeHTTP(emptyRec, factSchemaReq(factSchemaVersionsPath, "Bearer key", ""))
	if emptyRec.Code != http.StatusUnauthorized {
		t.Fatalf("build(empty apiKey) = %d, want 401", emptyRec.Code)
	}
}
