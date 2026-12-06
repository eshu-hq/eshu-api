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
	answerQualityScorePath        = "/api/v0/answer-quality/score"
	answerQualityScoreV1Path      = "/api/v1/answer-quality/score"
	answerQualityScoreMaxBodySize = 1 << 20
)

func answerQualitySampleBody(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"version": "answer-quality-scorecard/v1",
		"run_id":  "boot-337-test",
		"prompts": []any{
			map[string]any{
				"id":                   "p1",
				"family":               "code_topic",
				"prompt":               "where is auth enforced",
				"expected_truth_class": "deterministic",
				"required_surfaces":    []any{"api"},
				"results": []any{
					map[string]any{
						"surface":          "api",
						"useful":           true,
						"supported":        true,
						"answer_summary":   "Auth is enforced in WrapCoreAuth.",
						"truth_class":      "deterministic",
						"freshness":        "fresh",
						"citation_handles": []any{"go/internal/query/serve.go:244"},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal answer-quality sample: %v", err)
	}
	return string(raw)
}

func answerQualityReq(target, body, auth string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func serveAnswerQuality(h http.Handler, target, body, auth string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, answerQualityReq(target, body, auth))
	return rec
}

func answerQualityWirers() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneAnswerQualityScore: wireAnswerQualityScoreLane,
	}
}

func TestAnswerQualityScoreInitRegistersWaveLaneWirer(t *testing.T) {
	t.Parallel()
	if waveLaneWirers[api.WaveLaneAnswerQualityScore] == nil {
		t.Fatalf("init() did not register %s wirer", api.WaveLaneAnswerQualityScore)
	}
}

func TestAnswerQualityScoreBootOffTouchesNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{
		g2PureQueryProfileEnv: "local_lightweight",
	}}
	b := &boot{}
	var telCalls int
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, answerQualityWirers(), waveLaneBootDeps{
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
	if rec := serveAnswerQuality(h, answerQualityScorePath, answerQualitySampleBody(t), "Bearer key"); rec.Code != http.StatusOK {
		t.Fatalf("OFF status = %d, want 200 core forward", rec.Code)
	}
	if hits.Load() != 1 {
		t.Fatalf("OFF core hits = %d, want 1", hits.Load())
	}
}

func TestAnswerQualityScoreBootOnEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(map[string]string{
		api.AnswerQualityScoreComputeEnvVar: "1",
	})
	log, buf := bootLog()
	var telCalls int
	srv := api.NewServer(core.URL, "")
	if err := applyWaveComputeLanes(srv, answerQualityWirers(), waveLaneBootDeps{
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
	body := answerQualitySampleBody(t)
	for _, auth := range []string{"", "Bearer any-key"} {
		if rec := serveAnswerQuality(h, answerQualityScorePath, body, auth); rec.Code != http.StatusUnauthorized {
			t.Fatalf("auth=%q status = %d, want 401 at leafb gate", auth, rec.Code)
		}
	}

	unwiredSrv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(unwiredSrv, answerQualityWirers(), waveLaneBootDeps{
		Boot: &boot{}, Server: unwiredSrv, Getenv: get, APIKey: "", Log: log,
	}); err != nil {
		t.Fatalf("defense-in-depth applyWaveComputeLanes = %v", err)
	}
	rec := serveAnswerQuality(unwiredSrv.Handler(api.DefaultV0Sunset), answerQualityScorePath, body, "Bearer key")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("defense-in-depth status=%d body=%q, want local 503 unconfigured", rec.Code, rec.Body.String())
	}
}

func TestAnswerQualityScoreBootOnServesLocallyAndReusesTelemetry(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(map[string]string{
		api.AnswerQualityScoreComputeEnvVar: "true",
	})
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, answerQualityWirers(), waveLaneBootDeps{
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
	if got := strings.Count(buf.String(), `"msg":"wave compute lane wired"`); got != 1 {
		t.Errorf("wired info log count = %d, want 1; logs=%s", got, buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	body := answerQualitySampleBody(t)

	if rec := serveAnswerQuality(h, answerQualityScorePath, body, "Bearer key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":"answer-quality-scorecard/v1"`) {
		t.Fatalf("v0 = %d %s, want 200 scorecard", rec.Code, rec.Body.String())
	}
	if v1 := serveAnswerQuality(h, answerQualityScoreV1Path, body, "Bearer key"); v1.Code != http.StatusOK || v1.Header().Get("Deprecation") != "" {
		t.Fatalf("v1 = %d Deprecation=%q, want 200 without Deprecation", v1.Code, v1.Header().Get("Deprecation"))
	}

	for _, tc := range []struct {
		name, path, body string
		want             int
	}{
		{"trailing slash", answerQualityScorePath + "/", body, http.StatusNotFound},
		{"empty body", answerQualityScorePath, ``, http.StatusBadRequest},
		{"invalid empty object", answerQualityScorePath, `{}`, http.StatusBadRequest},
		{"unknown field", answerQualityScorePath, `{"version":"answer-quality-scorecard/v1","extra":1}`, http.StatusBadRequest},
		{">1 MiB", answerQualityScorePath, `{"version":"answer-quality-scorecard/v1","run_id":"` + strings.Repeat("x", answerQualityScoreMaxBodySize+1) + `","prompts":[]}`, http.StatusRequestEntityTooLarge},
	} {
		if rec := serveAnswerQuality(h, tc.path, tc.body, "Bearer key"); rec.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d; body=%s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}

	// Second direct wirer call reuses cached b.waveTelemetry, rewrites /api/v1/ RawPath,
	// and isolates sibling CLI-support routes to 404.
	var extraTelCalls int
	aqH, missing, err := wireAnswerQualityScoreLane(waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			extraTelCalls++
			return nil, errors.New("should reuse b.waveTelemetry")
		},
	})
	if err != nil || len(missing) != 0 || aqH == nil {
		t.Fatalf("second wire = (%v, %v, %v), want ready handler", aqH, missing, err)
	}
	if extraTelCalls != 0 || len(closerNames(b)) != 1 {
		t.Fatalf("telemetry reuse violated: extraTelCalls=%d closers=%v", extraTelCalls, closerNames(b))
	}
	v1Req := answerQualityReq(answerQualityScoreV1Path, body, "")
	v1Req.URL.RawPath = answerQualityScoreV1Path
	v1Rec := httptest.NewRecorder()
	aqH.ServeHTTP(v1Rec, v1Req)
	if v1Rec.Code != http.StatusOK {
		t.Fatalf("direct v1 rewrite = %d %q, want 200", v1Rec.Code, v1Rec.Body.String())
	}
	for _, sibling := range []string{
		"/api/v0/report/bundle/capture",
		"/api/v0/report/bundle/validate",
		"/api/v0/service/report/compose",
		"/api/v0/investigation/packet/render",
	} {
		if sibRec := serveAnswerQuality(aqH, sibling, `{}`, ""); sibRec.Code != http.StatusNotFound {
			t.Fatalf("direct sibling %s = %d, want 404", sibling, sibRec.Code)
		}
	}
}

func TestAnswerQualityScoreBootOnErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("telemetry build error propagates naming env var", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		errBoom := errors.New("otel boom")
		err := applyWaveComputeLanes(srv, answerQualityWirers(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: bootEnv(map[string]string{api.AnswerQualityScoreComputeEnvVar: "1"}), APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errBoom },
		})
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), api.AnswerQualityScoreComputeEnvVar) {
			t.Fatalf("err = %v, want %v naming %s", err, errBoom, api.AnswerQualityScoreComputeEnvVar)
		}
	})

	t.Run("mount error refuses boot without allocating telemetry", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		var telCalls int
		errMount := errors.New("mount boom")
		_, _, err := wireAnswerQualityScoreLaneWith(waveLaneBootDeps{
			Boot: b, APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				telCalls++
				return nil, nil
			},
		}, func(*http.ServeMux) error { return errMount })
		if !errors.Is(err, errMount) || telCalls != 0 || len(closerNames(b)) != 0 {
			t.Fatalf("mount error = %v telCalls=%d closers=%v", err, telCalls, closerNames(b))
		}
	})
}

func TestAnswerQualityScoreQueryProfileAcceptedAndRefused(t *testing.T) {
	t.Parallel()

	for _, profile := range []string{"", "   ", "production", " production "} {
		t.Run("accept/"+profile, func(t *testing.T) {
			t.Parallel()
			b := &boot{waveTelemetry: &telemetry{}}
			srv := api.NewServer("http://127.0.0.1:1", "key")
			err := applyWaveComputeLanes(srv, answerQualityWirers(), waveLaneBootDeps{
				Boot: b, Server: srv, APIKey: "key",
				Getenv: bootEnv(map[string]string{
					api.AnswerQualityScoreComputeEnvVar: "1",
					g2PureQueryProfileEnv:               profile,
				}),
			})
			if err != nil {
				t.Fatalf("profile %q failed: %v", profile, err)
			}
		})
	}

	for _, apiKey := range []string{"key", ""} {
		for _, profile := range []string{"local_lightweight", "staging", "PRODUCTION"} {
			t.Run("refuse/key="+apiKey+"/"+profile, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				var mountCalls, telCalls int
				_, missing, err := wireAnswerQualityScoreLaneWith(waveLaneBootDeps{
					Boot:   b,
					Getenv: bootEnv(map[string]string{g2PureQueryProfileEnv: profile}),
					APIKey: apiKey,
					buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
						telCalls++
						return nil, errors.New("unexpected telemetry build")
					},
				}, func(*http.ServeMux) error {
					mountCalls++
					return nil
				})
				if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), profile) {
					t.Fatalf("profile %q err = %v, want refusal naming %s", profile, err, g2PureQueryProfileEnv)
				}
				if len(missing) != 0 || mountCalls != 0 || telCalls != 0 || len(closerNames(b)) != 0 {
					t.Fatalf("profile refusal leaked side effects: missing=%v mountCalls=%d telCalls=%d closers=%v",
						missing, mountCalls, telCalls, closerNames(b))
				}
			})
		}
	}
}

func TestAnswerQualityScoreNilGetenvDefaultsToProcessEnv(t *testing.T) {
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")

	_, _, err := wireAnswerQualityScoreLaneWith(waveLaneBootDeps{
		APIKey: "key",
	}, func(*http.ServeMux) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "local_lightweight") {
		t.Fatalf("nil Getenv err = %v, want profile refusal", err)
	}
}

func TestAnswerQualityScoreBinaryBuildFullStack(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	core := screamingCore(t)
	defer core.Close()

	// OFF succeeds even with non-production ESHU_QUERY_PROFILE in env.
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
	if _, err := testHandler(t, newServer(core.URL, "key", nil)); err != nil {
		t.Fatalf("build(OFF, non-production profile) = %v", err)
	}

	// ON with non-production ESHU_QUERY_PROFILE refuses boot.
	t.Setenv(api.AnswerQualityScoreComputeEnvVar, "1")
	if _, err := testHandler(t, newServer(core.URL, "key", nil)); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("build(ON, non-production profile) err = %v, want %s refusal", err, g2PureQueryProfileEnv)
	}

	// ON with blank profile serves v0/v1 locally with zero core calls.
	t.Setenv(g2PureQueryProfileEnv, "")
	h, err := testHandler(t, newServer(core.URL, "key", nil))
	if err != nil {
		t.Fatalf("build(ON) = %v", err)
	}
	body := answerQualitySampleBody(t)
	if rec := serveAnswerQuality(h, answerQualityScorePath, body, "Bearer key"); rec.Code != http.StatusOK {
		t.Fatalf("build() v0 = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if rec := serveAnswerQuality(h, answerQualityScoreV1Path, body, "Bearer key"); rec.Code != http.StatusOK || rec.Header().Get("Deprecation") != "" {
		t.Fatalf("build() v1 = %d Deprecation=%q, want 200 without Deprecation", rec.Code, rec.Header().Get("Deprecation"))
	}
	if rec := serveAnswerQuality(h, answerQualityScorePath, body, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("build() keyless = %d, want 401", rec.Code)
	}

	// Foreign bearer and session cookie still relay cleanly.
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
	if rec := serveAnswerQuality(rh, answerQualityScorePath, body, "Bearer foreign-scoped-token"); rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
		t.Fatalf("foreign bearer = %d %q, want 200 relay", rec.Code, rec.Body.String())
	}
	cReq := answerQualityReq(answerQualityScorePath, body, "")
	cReq.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
	cRec := httptest.NewRecorder()
	rh.ServeHTTP(cRec, cReq)
	if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
		t.Fatalf("session cookie = %d %q, want 200 relay", cRec.Code, cRec.Body.String())
	}
	if relayHits.Load() != 2 {
		t.Fatalf("relayHits = %d, want 2", relayHits.Load())
	}

	// Empty server APIKey fails closed 401 externally.
	emptyH, err := testHandler(t, newServer(core.URL, "", nil))
	if err != nil {
		t.Fatalf("build(empty apiKey) = %v", err)
	}
	if rec := serveAnswerQuality(emptyH, answerQualityScorePath, body, "Bearer key"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("build(empty apiKey) = %d, want 401", rec.Code)
	}
}
