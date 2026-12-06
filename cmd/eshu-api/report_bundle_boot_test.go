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
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	reportBundleCapturePath         = "/api/v0/report/bundle/capture"
	reportBundleCaptureV1Path       = "/api/v1/report/bundle/capture"
	reportBundleValidatePath        = "/api/v0/report/bundle/validate"
	reportBundleValidateV1Path      = "/api/v1/report/bundle/validate"
	reportBundleCaptureMaxBodySize  = 8 << 20
	reportBundleValidateMaxBodySize = 1 << 20
)

func reportBundleSampleCaptureMap() map[string]any {
	return map[string]any{
		"surface": "api",
		"target":  "/api/v0/search/code",
		"method":  "GET",
		"params":  map[string]any{"q": "auth middleware"},
		"profile": "production",
		"envelope": map[string]any{
			"data":  map[string]any{"repositories": []any{}},
			"truth": map[string]any{"level": "derived", "basis": "hybrid", "freshness": map[string]any{"state": "fresh"}},
		},
		"reporter_note": "boot test capture",
	}
}

func reportBundleSampleCaptureBody(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(reportBundleSampleCaptureMap())
	if err != nil {
		t.Fatalf("marshal sample capture payload: %v", err)
	}
	return string(raw)
}

func reportBundleReq(target, body, auth string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func serveReportBundle(h http.Handler, target, body, auth string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reportBundleReq(target, body, auth))
	return rec
}

func reportBundleWirers() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneReportBundleCapture:  wireReportBundleCaptureLane,
		api.WaveLaneReportBundleValidate: wireReportBundleValidateLane,
	}
}

func TestReportBundleInitRegistersWaveLaneWirers(t *testing.T) {
	t.Parallel()
	for _, lane := range []api.WaveComputeLane{api.WaveLaneReportBundleCapture, api.WaveLaneReportBundleValidate} {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("init() did not register %s wirer", lane)
		}
	}
}

func TestReportBundleBootOffTouchesNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{
		g2PureQueryProfileEnv: "local_lightweight",
	}}
	b := &boot{}
	var telCalls int
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, reportBundleWirers(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			telCalls++
			return nil, errors.New("unexpected telemetry build when OFF")
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if slices.Contains(env.read, g2PureQueryProfileEnv) {
		t.Fatalf("OFF unexpectedly read %s (read=%v)", g2PureQueryProfileEnv, env.read)
	}
	if telCalls != 0 || len(closerNames(b)) != 0 {
		t.Fatalf("OFF touched state: telCalls=%d closers=%v", telCalls, closerNames(b))
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ path, body string }{
		{reportBundleCapturePath, reportBundleSampleCaptureBody(t)},
		{reportBundleValidatePath, `{}`},
	} {
		if rec := serveReportBundle(h, tc.path, tc.body, "Bearer key"); rec.Code != http.StatusOK {
			t.Fatalf("OFF %s status = %d, want 200 core forward", tc.path, rec.Code)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestReportBundleBootOnEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(map[string]string{
		api.ReportBundleCaptureComputeEnvVar:  "1",
		api.ReportBundleValidateComputeEnvVar: "1",
	})
	log, buf := bootLog()
	var telCalls int
	srv := api.NewServer(core.URL, "")
	if err := applyWaveComputeLanes(srv, reportBundleWirers(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "", Log: log,
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			telCalls++
			return nil, errors.New("unexpected telemetry build with empty APIKey")
		},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes empty APIKey = %v", err)
	}
	if telCalls != 0 || len(closerNames(b)) != 0 {
		t.Fatalf("empty APIKey touched state: telCalls=%d closers=%v", telCalls, closerNames(b))
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "enforcement source") {
		t.Errorf("logs = %s, want missing enforcement source error", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	capBody := reportBundleSampleCaptureBody(t)
	routes := []struct{ path, body string }{
		{reportBundleCapturePath, capBody},
		{reportBundleValidatePath, `{}`},
	}
	for _, tc := range routes {
		for _, auth := range []string{"", "Bearer any-key"} {
			if rec := serveReportBundle(h, tc.path, tc.body, auth); rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s auth=%q status = %d, want 401 at leafb gate", tc.path, auth, rec.Code)
			}
		}
	}

	unwiredSrv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(unwiredSrv, reportBundleWirers(), waveLaneBootDeps{
		Boot: &boot{}, Server: unwiredSrv, Getenv: get, APIKey: "", Log: log,
	}); err != nil {
		t.Fatalf("defense-in-depth applyWaveComputeLanes = %v", err)
	}
	uh := unwiredSrv.Handler(api.DefaultV0Sunset)
	for _, tc := range routes {
		rec := serveReportBundle(uh, tc.path, tc.body, "Bearer key")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("defense-in-depth %s status=%d body=%q, want local 503 unconfigured", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestReportBundleBootOnServesLocallyAndReusesTelemetry(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(map[string]string{
		api.ReportBundleCaptureComputeEnvVar:  "true",
		api.ReportBundleValidateComputeEnvVar: "1",
	})
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, reportBundleWirers(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "key", Log: log,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes ON = %v", err)
	}
	if names := closerNames(b); len(names) != 1 || names[0] != otelProvidersCloser {
		t.Fatalf("closers = %v, want single [%s] (0 PG, 0 Neo4j)", names, otelProvidersCloser)
	}
	if len(b.wavePrimaryPools) != 0 {
		t.Fatalf("wavePrimaryPools = %v, want empty (0 poolbudget terms)", b.wavePrimaryPools)
	}
	if got := strings.Count(buf.String(), `"msg":"wave compute lane wired"`); got != 2 {
		t.Errorf("wired info log count = %d, want 2; logs=%s", got, buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	capBody := reportBundleSampleCaptureBody(t)

	// Capture happy path (v0 + v1 + >1 MiB accepted under 8 MiB cap).
	capRec := serveReportBundle(h, reportBundleCapturePath, capBody, "Bearer key")
	if capRec.Code != http.StatusOK {
		t.Fatalf("capture v0 status = %d, want 200; body=%s", capRec.Code, capRec.Body.String())
	}
	if v1 := serveReportBundle(h, reportBundleCaptureV1Path, capBody, "Bearer key"); v1.Code != http.StatusOK || v1.Header().Get("Deprecation") != "" {
		t.Fatalf("capture v1 = %d Deprecation=%q, want 200 without Deprecation", v1.Code, v1.Header().Get("Deprecation"))
	}
	bigCapture := reportBundleSampleCaptureMap()
	bigCapture["reporter_note"] = strings.Repeat("a", (1<<20)+1024)
	bigCapBytes, err := json.Marshal(bigCapture)
	if err != nil {
		t.Fatalf("marshal >1 MiB capture body: %v", err)
	}
	if rec := serveReportBundle(h, reportBundleCapturePath, string(bigCapBytes), "Bearer key"); rec.Code != http.StatusOK {
		t.Fatalf("capture >1 MiB status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// Capture 422 credential refusal (must not echo secret) and 400/413/404.
	const targetSecret = "s3cr3t-boot-target-canary"
	credMap := reportBundleSampleCaptureMap()
	credMap["target"] = "https://svc:" + targetSecret + "@h.internal/tool"
	credBytes, _ := json.Marshal(credMap)
	if rec := serveReportBundle(h, reportBundleCapturePath, string(credBytes), "Bearer key"); rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), targetSecret) {
		t.Fatalf("capture 422 status=%d leaked=%v body=%s", rec.Code, strings.Contains(rec.Body.String(), targetSecret), rec.Body.String())
	}
	for _, tc := range []struct {
		name, path, body string
		want             int
	}{
		{"capture trailing slash", reportBundleCapturePath + "/", capBody, http.StatusNotFound},
		{"capture empty", reportBundleCapturePath, ``, http.StatusBadRequest},
		{"capture unknown field", reportBundleCapturePath, `{"surface":"api","extra":1}`, http.StatusBadRequest},
		{"capture >8 MiB", reportBundleCapturePath, `{"reporter_note":"` + strings.Repeat("x", reportBundleCaptureMaxBodySize+1) + `"}`, http.StatusRequestEntityTooLarge},
		{"validate trailing slash", reportBundleValidatePath + "/", `{}`, http.StatusNotFound},
		{"validate empty", reportBundleValidatePath, ``, http.StatusBadRequest},
		{"validate unknown field", reportBundleValidatePath, `{"bundle":{},"extra":1}`, http.StatusBadRequest},
		{"validate >1 MiB", reportBundleValidatePath, `{"bundle":{"reporter_note":"` + strings.Repeat("y", reportBundleValidateMaxBodySize+1) + `"}}`, http.StatusRequestEntityTooLarge},
	} {
		if rec := serveReportBundle(h, tc.path, tc.body, "Bearer key"); rec.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d; body=%s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}

	// Validate happy path (round-tripped bundle) and invalid `{}` (200 valid:false).
	valBody, err := json.Marshal(map[string]any{"bundle": json.RawMessage(capRec.Body.Bytes())})
	if err != nil {
		t.Fatalf("marshal validate payload: %v", err)
	}
	if rec := serveReportBundle(h, reportBundleValidatePath, string(valBody), "Bearer key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"valid":true`) {
		t.Fatalf("validate valid = %d %s, want 200 valid:true", rec.Code, rec.Body.String())
	}
	if rec := serveReportBundle(h, reportBundleValidateV1Path, `{}`, "Bearer key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"valid":false`) {
		t.Fatalf("validate {} = %d %s, want 200 valid:false", rec.Code, rec.Body.String())
	}

	// Direct wirer calls reuse cached b.waveTelemetry, rewrite /api/v1/ RawPath,
	// and isolate sibling routes to 404.
	var extraTelCalls int
	reuseDeps := waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			extraTelCalls++
			return nil, errors.New("should reuse b.waveTelemetry")
		},
	}
	capH, missingCap, errCap := wireReportBundleCaptureLane(reuseDeps)
	valH, missingVal, errVal := wireReportBundleValidateLane(reuseDeps)
	if errCap != nil || len(missingCap) != 0 || capH == nil || errVal != nil || len(missingVal) != 0 || valH == nil {
		t.Fatalf("second wire failed: cap=(%v,%v,%v) val=(%v,%v,%v)", capH, missingCap, errCap, valH, missingVal, errVal)
	}
	if extraTelCalls != 0 || len(closerNames(b)) != 1 {
		t.Fatalf("telemetry reuse violated: extraTelCalls=%d closers=%v", extraTelCalls, closerNames(b))
	}
	for _, tc := range []struct {
		name      string
		h         http.Handler
		v1Path    string
		siblingV0 string
		body      string
	}{
		{"capture", capH, reportBundleCaptureV1Path, reportBundleValidatePath, capBody},
		{"validate", valH, reportBundleValidateV1Path, reportBundleCapturePath, `{}`},
	} {
		req := reportBundleReq(tc.v1Path, tc.body, "")
		req.URL.RawPath = tc.v1Path
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("direct %s v1 rewrite = %d %q, want 200", tc.name, rec.Code, rec.Body.String())
		}
		if sibRec := serveReportBundle(tc.h, tc.siblingV0, `{}`, ""); sibRec.Code != http.StatusNotFound {
			t.Fatalf("direct %s sibling %s = %d, want 404", tc.name, tc.siblingV0, sibRec.Code)
		}
	}
	var gotPath, gotRawPath string
	aliasReq := reportBundleReq(reportBundleCaptureV1Path, `{}`, "")
	aliasReq.URL.RawPath = reportBundleCaptureV1Path
	reportBundleV1AliasHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotRawPath = r.URL.Path, r.URL.RawPath
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(httptest.NewRecorder(), aliasReq)
	if gotPath != reportBundleCapturePath || gotRawPath != reportBundleCapturePath {
		t.Fatalf("v1 alias rewrote Path=%q RawPath=%q, want both %q", gotPath, gotRawPath, reportBundleCapturePath)
	}
}

func TestReportBundleBootOnIndependentPerLaneToggles(t *testing.T) {
	t.Parallel()

	capBody := reportBundleSampleCaptureBody(t)
	for _, tc := range []struct {
		name             string
		env              map[string]string
		wantCap, wantVal string
	}{
		{
			name:    "capture ON validate OFF",
			env:     map[string]string{api.ReportBundleCaptureComputeEnvVar: "1"},
			wantCap: `"schema_version":"wrong_answer_report.v1"`,
			wantVal: `{"core":true}`,
		},
		{
			name:    "capture OFF validate ON",
			env:     map[string]string{api.ReportBundleValidateComputeEnvVar: "1"},
			wantCap: `{"core":true}`,
			wantVal: `"valid":false`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int64
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"core":true}`)
			}))
			defer core.Close()

			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			srv := api.NewServer(core.URL, "key")
			if err := applyWaveComputeLanes(srv, reportBundleWirers(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(tc.env), APIKey: "key",
			}); err != nil {
				t.Fatalf("applyWaveComputeLanes = %v", err)
			}
			h := srv.Handler(api.DefaultV0Sunset)
			if rec := serveReportBundle(h, reportBundleCapturePath, capBody, "Bearer key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.wantCap) {
				t.Fatalf("capture = %d %s, want 200 containing %s", rec.Code, rec.Body.String(), tc.wantCap)
			}
			if rec := serveReportBundle(h, reportBundleValidatePath, `{}`, "Bearer key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.wantVal) {
				t.Fatalf("validate = %d %s, want 200 containing %s", rec.Code, rec.Body.String(), tc.wantVal)
			}
			if hits.Load() != 1 {
				t.Fatalf("core hits = %d, want 1", hits.Load())
			}
		})
	}
}

func TestReportBundleBootOnErrorPropagation(t *testing.T) {
	t.Parallel()

	for _, envVar := range []string{api.ReportBundleCaptureComputeEnvVar, api.ReportBundleValidateComputeEnvVar} {
		t.Run(envVar, func(t *testing.T) {
			t.Parallel()
			b := &boot{}
			srv := api.NewServer("http://core.invalid", "key")
			errBoom := errors.New("otel boom")
			err := applyWaveComputeLanes(srv, reportBundleWirers(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(map[string]string{envVar: "1"}), APIKey: "key",
				buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errBoom },
			})
			if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), envVar) {
				t.Fatalf("err = %v, want %v naming %s", err, errBoom, envVar)
			}
		})
	}

	t.Run("mount error refuses boot without allocating telemetry", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		var telCalls int
		errMount := errors.New("mount boom")
		_, _, err := wireReportBundleLaneWith(waveLaneBootDeps{
			Boot: b, APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				telCalls++
				return nil, nil
			},
		}, "report bundle capture", func(*http.ServeMux) error { return errMount })
		if !errors.Is(err, errMount) || telCalls != 0 || len(closerNames(b)) != 0 {
			t.Fatalf("mount error = %v telCalls=%d closers=%v", err, telCalls, closerNames(b))
		}
	})
}

func TestReportBundleBinaryBuildFullStack(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv(g2PureQueryProfileEnv, "")
	t.Setenv(api.ReportBundleCaptureComputeEnvVar, "1")
	t.Setenv(api.ReportBundleValidateComputeEnvVar, "1")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	core := screamingCore(t)
	defer core.Close()

	h, err := testHandler(t, newServer(core.URL, "key", nil))
	if err != nil {
		t.Fatalf("build() with flags ON = %v", err)
	}

	capBody := reportBundleSampleCaptureBody(t)
	routes := []struct{ v0, v1, body string }{
		{reportBundleCapturePath, reportBundleCaptureV1Path, capBody},
		{reportBundleValidatePath, reportBundleValidateV1Path, `{}`},
	}
	for _, tc := range routes {
		if rec := serveReportBundle(h, tc.v0, tc.body, "Bearer key"); rec.Code != http.StatusOK {
			t.Fatalf("build() %s = %d %q, want 200", tc.v0, rec.Code, rec.Body.String())
		}
		if rec := serveReportBundle(h, tc.v1, tc.body, "Bearer key"); rec.Code != http.StatusOK || rec.Header().Get("Deprecation") != "" {
			t.Fatalf("build() %s = %d Deprecation=%q, want 200 without Deprecation", tc.v1, rec.Code, rec.Header().Get("Deprecation"))
		}
		if rec := serveReportBundle(h, tc.v0, tc.body, ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("build() keyless %s = %d, want 401", tc.v0, rec.Code)
		}
	}

	var relayHits atomic.Int64
	relayCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		relayHits.Add(1)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	defer relayCore.Close()

	rh, err := testHandler(t, newServer(relayCore.URL, "key", nil))
	if err != nil {
		t.Fatalf("build(relayCore) = %v", err)
	}
	for _, tc := range routes {
		if rec := serveReportBundle(rh, tc.v0, tc.body, "Bearer foreign-scoped-token"); rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("foreign bearer %s = %d %q, want 200 relay", tc.v0, rec.Code, rec.Body.String())
		}
		cReq := reportBundleReq(tc.v0, tc.body, "")
		cReq.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
		cRec := httptest.NewRecorder()
		rh.ServeHTTP(cRec, cReq)
		if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("session cookie %s = %d %q, want 200 relay", tc.v0, cRec.Code, cRec.Body.String())
		}
	}
	if relayHits.Load() != 4 {
		t.Fatalf("relayHits = %d, want 4", relayHits.Load())
	}

	emptyH, err := testHandler(t, newServer(core.URL, "", nil))
	if err != nil {
		t.Fatalf("build(empty apiKey) = %v", err)
	}
	for _, tc := range routes {
		if rec := serveReportBundle(emptyH, tc.v0, tc.body, "Bearer key"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("build(empty apiKey) %s = %d, want 401", tc.v0, rec.Code)
		}
	}
}
