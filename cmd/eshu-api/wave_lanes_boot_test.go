// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

type waveBootRouteCase struct {
	lane   api.WaveComputeLane
	method string
	path   string
	body   string
}

var waveBootRoutes = []waveBootRouteCase{
	{api.WaveLaneManifest, http.MethodGet, "/api/v0/repository/manifest-dependencies", ""},
	{api.WaveLaneRuntimeDeclarations, http.MethodPost, "/api/v0/runtime-declarations/query", `{"repo_id":"r1"}`},
	{api.WaveLaneKubernetes, http.MethodGet, "/api/v0/kubernetes/correlations", ""},
	{api.WaveLaneObservability, http.MethodGet, "/api/v0/observability/coverage/correlations", ""},
	{api.WaveLaneIncident, http.MethodGet, "/api/v0/incidents/inc-1/context", ""},
	{api.WaveLaneMetrics, http.MethodGet, "/api/v0/metrics/timeseries", ""},
	{api.WaveLaneInvestigationPacketRender, http.MethodPost, "/api/v0/investigation/packet/render", `{"incident_id":"inc-1"}`},
}

func waveBootReq(method, path, body, auth string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func TestWaveComputeBootOffReadsOnlyFlags(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer core.Close()

	env := &recordingEnv{vars: map[string]string{"UNRELATED_VAR": "ignored"}}
	wirers := map[api.WaveComputeLane]waveLaneWirer{}
	var wantFlags []string
	for _, lane := range api.WaveComputeLanes() {
		wantFlags = append(wantFlags, api.WaveComputeEnvVar(lane))
		wirers[lane] = func(waveLaneBootDeps) (http.Handler, []string, error) {
			t.Errorf("wirer for %s called while flag is off", lane)
			return nil, nil, nil
		}
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{Getenv: env.get}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	gotFlags := append([]string(nil), env.read...)
	sort.Strings(gotFlags)
	sort.Strings(wantFlags)
	if strings.Join(gotFlags, ",") != strings.Join(wantFlags, ",") {
		t.Fatalf("env reads = %v, want only the 7 wave flags %v", gotFlags, wantFlags)
	}
	handler := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range waveBootRoutes {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("OFF %s %s = %d, want 202 core forward", tc.method, tc.path, rec.Code)
		}
	}
	if coreHits.Load() != int64(len(waveBootRoutes)) {
		t.Fatalf("OFF core hits = %d, want %d", coreHits.Load(), len(waveBootRoutes))
	}
}

func TestWaveComputeBootWirerHooks(t *testing.T) {
	t.Parallel()

	flag := api.KubernetesComputeEnvVar
	envOn := bootEnv(map[string]string{flag: "true", "SECRET_DSN": "postgres://u:hunter2@h/db"})

	t.Run("no wirer leaves lane unconfigured 503", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		log, buf := bootLog()
		srv := api.NewServer(core.URL, "key")
		if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{}, waveLaneBootDeps{Getenv: envOn, Log: log}); err != nil {
			t.Fatalf("boot error = %v", err)
		}
		if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), flag) {
			t.Errorf("logs = %s, want error naming %s", buf.String(), flag)
		}
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/kubernetes/correlations", "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unwired = %d %q, want local unconfigured 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing pieces or nil handler stays unwired 503", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			missing []string
		}{
			{"missing_list", []string{"reader pool (ESHU_API_KUBERNETES_READ_DSN)"}},
			{"nil_handler", nil},
		} {
			core := screamingCore(t)
			log, buf := bootLog()
			srv := api.NewServer(core.URL, "key")
			wirers := map[api.WaveComputeLane]waveLaneWirer{
				api.WaveLaneKubernetes: func(waveLaneBootDeps) (http.Handler, []string, error) {
					return nil, tc.missing, nil
				},
			}
			if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{Getenv: envOn, Log: log}); err != nil {
				core.Close()
				t.Fatalf("%s: err = %v", tc.name, err)
			}
			rec := httptest.NewRecorder()
			srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/kubernetes/correlations", "", "Bearer key"))
			core.Close()
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(buf.String(), `"level":"ERROR"`) {
				t.Fatalf("%s: status=%d logs=%s, want 503 and error log", tc.name, rec.Code, buf.String())
			}
		}
	})

	t.Run("wirer error refuses boot without leaking env", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.invalid", "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneKubernetes: func(deps waveLaneBootDeps) (http.Handler, []string, error) {
				if deps.Getenv("SECRET_DSN") == "" {
					t.Error("deps.Getenv must pass through")
				}
				return nil, nil, errors.New("bad pool config")
			},
		}
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{Getenv: envOn})
		if err == nil || !strings.Contains(err.Error(), flag) || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("err = %v, want refusal naming %s without env secrets", err, flag)
		}
	})

	t.Run("wired handler serves locally with zero core calls", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		log, buf := bootLog()
		srv := api.NewServer(core.URL, "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneKubernetes: func(waveLaneBootDeps) (http.Handler, []string, error) {
				return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, `{"k8s":"local"}`)
				}), nil, nil
			},
		}
		if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{Getenv: envOn, Log: log}); err != nil {
			t.Fatalf("boot error = %v", err)
		}
		if !strings.Contains(buf.String(), `"msg":"wave compute lane wired"`) || strings.Contains(buf.String(), `"level":"ERROR"`) {
			t.Errorf("logs = %s, want info wired log and no error", buf.String())
		}
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/kubernetes/correlations", "", "Bearer key"))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"k8s":"local"}` {
			t.Fatalf("wired = %d %q, want 200 local", rec.Code, rec.Body.String())
		}
	})

	t.Run("nil getenv defaults cleanly", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.invalid", "key")
		if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{}, waveLaneBootDeps{}); err != nil {
			t.Fatalf("applyWaveComputeLanes with nil getenv/log = %v", err)
		}
	})
}

func TestWaveComputeBootRegisterGuards(t *testing.T) {
	noop := func(waveLaneBootDeps) (http.Handler, []string, error) { return nil, nil, nil }
	reg := map[api.WaveComputeLane]waveLaneWirer{}
	addWaveLaneWirer(reg, api.WaveLaneManifest, noop)
	if reg[api.WaveLaneManifest] == nil {
		t.Fatal("valid registration not stored")
	}
	for name, add := range map[string]func(){
		"unknown":   func() { addWaveLaneWirer(reg, "unknown", noop) },
		"nil":       func() { addWaveLaneWirer(reg, api.WaveLaneMetrics, nil) },
		"duplicate": func() { addWaveLaneWirer(reg, api.WaveLaneManifest, noop) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s registration did not panic", name)
				}
			}()
			add()
		}()
	}

	// Verify registerWaveLaneWirer populates and cleans up cleanly on an unregistered lane.
	for _, lane := range api.WaveComputeLanes() {
		if _, taken := waveLaneWirers[lane]; taken {
			continue
		}
		registerWaveLaneWirer(lane, noop)
		if waveLaneWirers[lane] == nil {
			t.Fatalf("registerWaveLaneWirer(%s) did not store wirer", lane)
		}
		delete(waveLaneWirers, lane)
		return
	}
	t.Skip("every wave lane has a registered wirer in this build")
}

func TestHandlerWaveComputeBinaryBuildErrorRefusesBoot(t *testing.T) {
	t.Setenv(api.KubernetesComputeEnvVar, "1")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	prev, had := waveLaneWirers[api.WaveLaneKubernetes]
	waveLaneWirers[api.WaveLaneKubernetes] = func(waveLaneBootDeps) (http.Handler, []string, error) {
		return nil, nil, errors.New("wave lane config invalid")
	}
	defer func() {
		if had {
			waveLaneWirers[api.WaveLaneKubernetes] = prev
		} else {
			delete(waveLaneWirers, api.WaveLaneKubernetes)
		}
	}()

	if _, err := newServer("https://core:8443", "key", nil).build(); err == nil || !strings.Contains(err.Error(), api.KubernetesComputeEnvVar) {
		t.Fatalf("build() error = %v, want refusal naming %s", err, api.KubernetesComputeEnvVar)
	}
}

func TestHandlerWaveComputeBinaryBuildFailClosed503(t *testing.T) {
	for _, tc := range waveBootRoutes {
		for _, flagVal := range []string{"1", "true"} {
			t.Run(string(tc.lane)+"="+flagVal, func(t *testing.T) {
				core := screamingCore(t)
				defer core.Close()
				for _, lane := range api.WaveComputeLanes() {
					t.Setenv(api.WaveComputeEnvVar(lane), "")
				}
				t.Setenv(api.WaveComputeEnvVar(tc.lane), flagVal)
				t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
				t.Setenv("ESHU_API_AUTH_READ_DSN", "")

				handler, err := testHandler(t, newServer(core.URL, "key", nil))
				if err != nil {
					t.Fatalf("build() error = %v", err)
				}

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s=%s shared-key = %d %q, want fail-closed 503", api.WaveComputeEnvVar(tc.lane), flagVal, rec.Code, rec.Body.String())
				}

				unauthRec := httptest.NewRecorder()
				handler.ServeHTTP(unauthRec, waveBootReq(tc.method, tc.path, tc.body, ""))
				if unauthRec.Code != http.StatusUnauthorized {
					t.Fatalf("%s=%s keyless = %d, want 401", api.WaveComputeEnvVar(tc.lane), flagVal, unauthRec.Code)
				}

				// Foreign credential still relays to core (verified with live stub core).
				var foreignHits atomic.Int64
				relayCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					foreignHits.Add(1)
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, `{"relayed":true}`)
				}))
				defer relayCore.Close()
				relayH, err := testHandler(t, newServer(relayCore.URL, "key", nil))
				if err != nil {
					t.Fatalf("build(relayCore) error = %v", err)
				}
				foreignRec := httptest.NewRecorder()
				relayH.ServeHTTP(foreignRec, waveBootReq(tc.method, tc.path, tc.body, "Bearer foreign-scoped-token"))
				if foreignRec.Code != http.StatusOK || foreignHits.Load() != 1 {
					t.Fatalf("%s=%s foreign bearer = %d hits=%d, want 200 core relay", api.WaveComputeEnvVar(tc.lane), flagVal, foreignRec.Code, foreignHits.Load())
				}
			})
		}
	}
}
