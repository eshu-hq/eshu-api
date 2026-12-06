// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

func compextBootEnv(vals map[string]string) func(string) string {
	return func(k string) string {
		if vals == nil {
			return ""
		}
		return vals[k]
	}
}

func compextReq(path, key string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return req
}

func TestComponentExtensionsBootFlagOffReadsOnlyFlag(t *testing.T) {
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
	b := &boot{api: srv}
	if err := applyComponentExtensionsComputeWith(b, srv, getenv, "secret-key", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyComponentExtensionsComputeWith(OFF): %v", err)
	}
	if len(readKeys) != 1 || readKeys[0] != api.ComponentExtensionsComputeEnvVar {
		t.Fatalf("readKeys = %v, want only [%s]", readKeys, api.ComponentExtensionsComputeEnvVar)
	}
	if logs.Len() != 0 || len(b.closers()) != 0 || b.wave5Telemetry != nil {
		t.Fatalf("flag OFF mutated state: logs=%q closers=%d wave5Tel=%v", logs.String(), len(b.closers()), b.wave5Telemetry)
	}

	// Nil getenv also stays OFF cleanly.
	if err := applyComponentExtensionsCompute(srv, nil, "secret-key", nil); err != nil {
		t.Fatalf("applyComponentExtensionsCompute(nil getenv): %v", err)
	}

	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, compextReq("/api/v0/component-extensions", "secret-key"))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("flag-off status = %d, want 418 from stub core", rec.Code)
	}
}

func TestComponentExtensionsBootRefusesAllTenPolicyEnvVars(t *testing.T) {
	t.Parallel()

	wantVars := []string{
		"ESHU_COMPONENT_TRUST_MODE",
		"ESHU_COMPONENT_ALLOW_IDS",
		"ESHU_COMPONENT_ALLOW_PUBLISHERS",
		"ESHU_COMPONENT_REVOKE_IDS",
		"ESHU_COMPONENT_REVOKE_PUBLISHERS",
		"ESHU_COMPONENT_CORE_VERSION",
		"ESHU_COMPONENT_PROVENANCE_CERTIFICATE_IDENTITY",
		"ESHU_COMPONENT_PROVENANCE_OIDC_ISSUER",
		"ESHU_COMPONENT_PROVENANCE_PREDICATE_TYPE",
		"ESHU_COMPONENT_COSIGN_BINARY",
	}
	if len(componentExtensionsPolicyEnvVars) != len(wantVars) {
		t.Fatalf("policy env var guard count = %d, want %d", len(componentExtensionsPolicyEnvVars), len(wantVars))
	}

	for _, envVar := range wantVars {
		t.Run("refuses_"+envVar, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			b := &boot{api: srv}
			err := applyComponentExtensionsComputeWith(b, srv, compextBootEnv(map[string]string{
				api.ComponentExtensionsComputeEnvVar: "1",
				envVar:                               "  configured-value  ",
			}), "secret-key", nil)
			if err == nil {
				t.Fatalf("expected boot refusal when %s is set", envVar)
			}
			if !strings.Contains(err.Error(), envVar) || !strings.Contains(err.Error(), "ComponentPolicy") {
				t.Fatalf("err = %q, want offending var %q and ComponentPolicy explanation", err.Error(), envVar)
			}
			if strings.Contains(err.Error(), "configured-value") {
				t.Fatalf("err = %q must not echo env var value", err.Error())
			}
			if len(b.closers()) != 0 {
				t.Fatalf("refused boot opened closers: %v", b.closers())
			}
		})
	}

	t.Run("whitespace_only_policy_vars_allowed", func(t *testing.T) {
		t.Parallel()
		env := map[string]string{api.ComponentExtensionsComputeEnvVar: "true"}
		for _, envVar := range wantVars {
			env[envVar] = "  \t\n "
		}
		srv := api.NewServer("https://core.invalid:8443", "secret-key")
		if err := applyComponentExtensionsCompute(srv, compextBootEnv(env), "secret-key", nil); err != nil {
			t.Fatalf("whitespace-only policy vars should pass, got: %v", err)
		}
	})
}

func TestComponentExtensionsBootQueryProfileGuard(t *testing.T) {
	t.Parallel()

	for _, invalid := range []string{"local_lightweight", "staging", "PRODUCTION", "dev"} {
		t.Run("refuses_"+invalid, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			err := applyComponentExtensionsCompute(srv, compextBootEnv(map[string]string{
				api.ComponentExtensionsComputeEnvVar: "1",
				g2PureQueryProfileEnv:                invalid,
			}), "secret-key", nil)
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), invalid) {
				t.Fatalf("invalid profile %q err = %v, want refusal naming var and value", invalid, err)
			}
		})
	}
	for _, valid := range []string{"", "   ", "production", "  production  "} {
		t.Run("accepts_"+strings.TrimSpace(valid), func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			err := applyComponentExtensionsCompute(srv, compextBootEnv(map[string]string{
				api.ComponentExtensionsComputeEnvVar: " True ",
				g2PureQueryProfileEnv:                valid,
			}), "secret-key", nil)
			if err != nil {
				t.Fatalf("valid profile %q err = %v, want nil", valid, err)
			}
		})
	}
}

func TestComponentExtensionsBootComponentHomeWiringAndEmptyAPIKey(t *testing.T) {
	t.Parallel()

	t.Run("unset_component_home_serves_503_locally", func(t *testing.T) {
		t.Parallel()
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		var logs bytes.Buffer
		srv := api.NewServer(core.URL, "secret-key")
		err := applyComponentExtensionsCompute(srv, compextBootEnv(map[string]string{
			api.ComponentExtensionsComputeEnvVar: "1",
		}), "secret-key", slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("applyComponentExtensionsCompute: %v", err)
		}

		h := srv.Handler("")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, compextReq("/api/v0/component-extensions", "secret-key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "component extension registry is unavailable") {
			t.Fatalf("unset home plain status=%d body=%s, want 503 registry unavailable", rec.Code, rec.Body.String())
		}
		envReq := compextReq("/api/v0/component-extensions", "secret-key")
		envReq.Header.Set("Accept", api.EnvelopeMIME)
		recEnv := httptest.NewRecorder()
		h.ServeHTTP(recEnv, envReq)
		if recEnv.Code != http.StatusServiceUnavailable || !strings.Contains(recEnv.Body.String(), "component_registry_unavailable") {
			t.Fatalf("unset home envelope status=%d body=%s, want 503 component_registry_unavailable", recEnv.Code, recEnv.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" || recEnv.Header().Get("Retry-After") != "" || coreHits.Load() != 0 {
			t.Fatalf("retry=%q/%q coreHits=%d, want empty and 0", rec.Header().Get("Retry-After"), recEnv.Header().Get("Retry-After"), coreHits.Load())
		}
	})

	t.Run("set_component_home_trimmed_serves_200_and_404_locally", func(t *testing.T) {
		t.Parallel()
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		home := t.TempDir()
		var logs bytes.Buffer
		srv := api.NewServer(core.URL, "secret-key")
		err := applyComponentExtensionsCompute(srv, compextBootEnv(map[string]string{
			api.ComponentExtensionsComputeEnvVar: "true",
			componentHomeEnvVar:                  "  " + home + "  ",
		}), "secret-key", slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("applyComponentExtensionsCompute: %v", err)
		}
		if strings.Contains(logs.String(), home) {
			t.Fatalf("boot logs leaked ESHU_COMPONENT_HOME path %q: %s", home, logs.String())
		}

		h := srv.Handler("")
		recList := httptest.NewRecorder()
		h.ServeHTTP(recList, compextReq("/api/v0/component-extensions", "secret-key"))
		if recList.Code != http.StatusOK || !strings.Contains(recList.Body.String(), `"count":0`) {
			t.Fatalf("list status=%d body=%s, want 200 count:0", recList.Code, recList.Body.String())
		}
		recDiag := httptest.NewRecorder()
		h.ServeHTTP(recDiag, compextReq("/api/v0/component-extensions/missing/diagnostics", "secret-key"))
		if recDiag.Code != http.StatusNotFound || !strings.Contains(recDiag.Body.String(), "component extension is not installed") {
			t.Fatalf("diag status=%d body=%s, want 404 not installed", recDiag.Code, recDiag.Body.String())
		}
		if coreHits.Load() != 0 {
			t.Fatalf("coreHits = %d, want 0", coreHits.Load())
		}
	})

	t.Run("empty_api_key_logs_error_and_stays_unconfigured_503", func(t *testing.T) {
		t.Parallel()
		var logs bytes.Buffer
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("core called unexpectedly")
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		srv := api.NewServer(core.URL, "auth-key")
		b := &boot{api: srv}
		err := applyComponentExtensionsComputeWith(b, srv, compextBootEnv(map[string]string{
			api.ComponentExtensionsComputeEnvVar: "1",
		}), "", slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("applyComponentExtensionsComputeWith(empty key): %v", err)
		}
		if len(b.closers()) != 0 || b.wave5Telemetry != nil {
			t.Fatalf("empty key must open zero OTEL providers: closers=%v wave5Tel=%v", b.closers(), b.wave5Telemetry)
		}
		var entry map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &entry); err != nil {
			t.Fatalf("decode error log %q: %v", logs.String(), err)
		}
		if entry["level"] != "ERROR" || entry["missing"] != "enforcement source (shared key)" {
			t.Fatalf("log entry = %v, want ERROR missing enforcement source (shared key)", entry)
		}
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, compextReq("/api/v0/component-extensions", "auth-key"))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("unconfigured status=%d retry=%q, want 503 empty Retry-After", rec.Code, rec.Header().Get("Retry-After"))
		}
	})
}

func TestComponentExtensionsFullBuildAndTelemetryLifecycle(t *testing.T) {
	t.Run("full_build_owns_single_otel_closer_and_serves_locally", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)

		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusTeapot)
		}))
		t.Cleanup(core.Close)

		home := t.TempDir()
		t.Setenv(api.ComponentExtensionsComputeEnvVar, "1")
		t.Setenv(componentHomeEnvVar, home)

		s := newServer(core.URL, "secret-key", slog.New(slog.DiscardHandler))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(): %v", err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, s.log) })

		closers := b.closers()
		if len(closers) != 1 || closers[0].name != otelProvidersCloser || b.wave5Telemetry == nil {
			t.Fatalf("closers=%v wave5Tel=%v, want single %s closer", closers, b.wave5Telemetry, otelProvidersCloser)
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, compextReq("/api/v0/component-extensions", "secret-key"))
		if rec.Code != http.StatusOK || coreHits.Load() != 0 {
			t.Fatalf("build list status=%d coreHits=%d, want 200 and 0", rec.Code, coreHits.Load())
		}
	})

	t.Run("reuses_existing_post_services_telemetry", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)

		priorTel, err := telemetryBuilder(compextBootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("telemetryBuilder: %v", err)
		}
		t.Cleanup(func() { priorTel.shutdown(t.Context()) })

		srv := api.NewServer("https://core.invalid:8443", "secret-key")
		b := &boot{api: srv, servicesReader: &servicesReaderRuntime{tel: priorTel}}
		err = applyComponentExtensionsComputeWith(b, srv, compextBootEnv(map[string]string{
			api.ComponentExtensionsComputeEnvVar: "1",
		}), "secret-key", slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("applyComponentExtensionsComputeWith(reuse): %v", err)
		}
		if len(b.closers()) != 0 || b.wave5Telemetry != nil {
			t.Fatalf("reused telemetry should not register duplicate closer: closers=%v wave5Tel=%v", b.closers(), b.wave5Telemetry)
		}
	})

	t.Run("telemetry_builder_error_refuses_boot", func(t *testing.T) {
		orig := telemetryBuilder
		telemetryBuilder = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errors.New("otel boom")
		}
		t.Cleanup(func() { telemetryBuilder = orig })

		srv := api.NewServer("https://core.invalid:8443", "secret-key")
		b := &boot{api: srv}
		err := applyComponentExtensionsComputeWith(b, srv, compextBootEnv(map[string]string{
			api.ComponentExtensionsComputeEnvVar: "1",
		}), "secret-key", nil)
		if err == nil || !strings.Contains(err.Error(), "otel boom") {
			t.Fatalf("err = %v, want otel boom", err)
		}
	})

	t.Run("mux_builder_error_unwinds_owned_telemetry", func(t *testing.T) {
		orig := componentExtensionsMuxBuilder
		componentExtensionsMuxBuilder = func(coreserve.CoreServeDeps) (http.Handler, error) {
			return nil, errors.New("mux boom")
		}
		t.Cleanup(func() { componentExtensionsMuxBuilder = orig })

		srv := api.NewServer("https://core.invalid:8443", "secret-key")
		b := &boot{api: srv}
		err := applyComponentExtensionsComputeWith(b, srv, compextBootEnv(map[string]string{
			api.ComponentExtensionsComputeEnvVar: "1",
		}), "secret-key", slog.New(slog.DiscardHandler))
		if err == nil || !strings.Contains(err.Error(), "mux boom") {
			t.Fatalf("err = %v, want mux boom", err)
		}
		if len(b.closers()) != 0 || b.wave5Telemetry != nil {
			t.Fatalf("failed mux must not register closer or cache wave5Telemetry: closers=%v", b.closers())
		}
	})

	t.Run("applyWave5Lanes_propagates_boot_refusal", func(t *testing.T) {
		t.Setenv(api.ComponentExtensionsComputeEnvVar, "1")
		t.Setenv("ESHU_COMPONENT_TRUST_MODE", "allowlist")

		s := newServer("https://core.invalid:8443", "secret-key", slog.New(slog.DiscardHandler))
		apiSrv := api.NewServer("https://core.invalid:8443", "secret-key")
		b := &boot{api: apiSrv}
		if err := s.applyWave5Lanes(b, apiSrv, nil); err == nil || !strings.Contains(err.Error(), "ESHU_COMPONENT_TRUST_MODE") {
			t.Fatalf("applyWave5Lanes = %v, want refusal naming ESHU_COMPONENT_TRUST_MODE", err)
		}
	})
}
