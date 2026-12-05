// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

type waveBootRouteCase struct {
	lane      api.WaveComputeLane
	method    string
	path      string
	body      string
	stateless bool
}

var waveBootRoutes = []waveBootRouteCase{
	{api.WaveLaneManifest, http.MethodGet, "/api/v0/repository/manifest-dependencies", "", false},
	{api.WaveLaneRuntimeDeclarations, http.MethodPost, "/api/v0/runtime-declarations/query", `{"repo_id":"r1"}`, false},
	{api.WaveLaneKubernetes, http.MethodGet, "/api/v0/kubernetes/correlations", "", false},
	{api.WaveLaneObservability, http.MethodGet, "/api/v0/observability/coverage/correlations", "", false},
	{api.WaveLaneIncident, http.MethodGet, "/api/v0/incidents/inc-1/context", "", false},
	{api.WaveLaneMetrics, http.MethodGet, "/api/v0/metrics/timeseries?metric=queue_depth", "", true},
	{api.WaveLaneInvestigationPacketRender, http.MethodPost, "/api/v0/investigation/packet/render", `{"packet":{"packet_id":"pkt-1"}}`, true},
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

func TestHandlerWaveComputeBinaryBuildOutcome(t *testing.T) {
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
				t.Setenv("ESHU_QUERY_PROFILE", "")
				t.Setenv("ESHU_COLLECTOR_INSTANCES_JSON", "")
				t.Setenv("ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID", "")

				handler, err := testHandler(t, newServer(core.URL, "key", nil))
				if err != nil {
					t.Fatalf("build() error = %v", err)
				}

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
				if tc.stateless {
					if rec.Code != http.StatusOK {
						t.Fatalf("%s=%s stateless lane shared-key = %d %q, want 200 local response (0 core hits)", api.WaveComputeEnvVar(tc.lane), flagVal, rec.Code, rec.Body.String())
					}
				} else if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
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

func TestWaveLaneBootDepsPrimaryLineBudgetAndTelemetry(t *testing.T) {
	t.Parallel()

	t.Run("cumulative primary-line budget rejects overflow across prior and Wave 2 pools", func(t *testing.T) {
		t.Parallel()
		share := poolbudget.PrimaryPerReplicaShare()
		b := &boot{
			adminMutation:             &adminMutationRuntime{perReplicaConns: 10},
			deltaUnionPerReplicaConns: 20,
			contentReader:             &contentReaderRuntime{},
			searchReader:              &searchReaderRuntime{},
			workItemReader:            &workItemReaderRuntime{},
			serviceCatalogReader:      &serviceCatalogReaderRuntime{},
		}
		if got := contentReaderPerReplicaConns(nil); got != 0 {
			t.Fatalf("contentReaderPerReplicaConns(nil) = %d, want 0", got)
		}
		if got := contentReaderPerReplicaConns(b); got != 0 {
			t.Fatalf("contentReaderPerReplicaConns(nil db) = %d, want 0", got)
		}
		if got := searchReaderPerReplicaConns(nil); got != 0 {
			t.Fatalf("searchReaderPerReplicaConns(nil) = %d, want 0", got)
		}
		if got := searchReaderPerReplicaConns(b); got != 0 {
			t.Fatalf("searchReaderPerReplicaConns(nil db) = %d, want 0", got)
		}
		if got := workItemReaderPerReplicaConns(nil); got != 0 {
			t.Fatalf("workItemReaderPerReplicaConns(nil) = %d, want 0", got)
		}
		if got := workItemReaderPerReplicaConns(b); got != 0 {
			t.Fatalf("workItemReaderPerReplicaConns(nil db) = %d, want 0", got)
		}
		if got := serviceCatalogReaderPerReplicaConns(nil); got != 0 {
			t.Fatalf("serviceCatalogReaderPerReplicaConns(nil) = %d, want 0", got)
		}
		if got := serviceCatalogReaderPerReplicaConns(b); got != 0 {
			t.Fatalf("serviceCatalogReaderPerReplicaConns(nil db) = %d, want 0", got)
		}
		stubDB := &sql.DB{}
		stubDB.SetMaxOpenConns(12)
		b.contentReader.db = stubDB
		if got := contentReaderPerReplicaConns(b); got != 12 {
			t.Fatalf("contentReaderPerReplicaConns(12) = %d, want 12", got)
		}
		searchStubDB := &sql.DB{}
		searchStubDB.SetMaxOpenConns(2)
		b.searchReader.db = searchStubDB
		if got := searchReaderPerReplicaConns(b); got != 2 {
			t.Fatalf("searchReaderPerReplicaConns(2) = %d, want 2", got)
		}
		workItemStubDB := &sql.DB{}
		workItemStubDB.SetMaxOpenConns(2)
		b.workItemReader.db = workItemStubDB
		if got := workItemReaderPerReplicaConns(b); got != 2 {
			t.Fatalf("workItemReaderPerReplicaConns(2) = %d, want 2", got)
		}
		serviceCatalogStubDB := &sql.DB{}
		serviceCatalogStubDB.SetMaxOpenConns(2)
		b.serviceCatalogReader.db = serviceCatalogStubDB
		if got := serviceCatalogReaderPerReplicaConns(b); got != 2 {
			t.Fatalf("serviceCatalogReaderPerReplicaConns(2) = %d, want 2", got)
		}
		deps := waveLaneBootDeps{Boot: b}
		total, err := deps.reservePrimaryLinePool("manifest reader", 50)
		if err != nil || total != poolbudget.PrimaryLine(98).Total() {
			t.Fatalf("first reserve = (%d, %v), want (%d, nil)", total, err, poolbudget.PrimaryLine(98).Total())
		}
		over := share - 98 + 1
		if _, err := deps.reservePrimaryLinePool("correlations reader", over); err == nil {
			t.Fatalf("overflow reserve (%d) succeeded, want error", over)
		}
		if len(b.wavePrimaryPools) != 1 {
			t.Fatalf("wavePrimaryPools len = %d after overflow, want 1", len(b.wavePrimaryPools))
		}
		total, err = deps.reservePrimaryLinePool("correlations reader", share-98)
		if err != nil || total != poolbudget.PrimaryLine(share).Total() {
			t.Fatalf("exact-share reserve = (%d, %v), want (%d, nil)", total, err, poolbudget.PrimaryLine(share).Total())
		}
		if _, err := (waveLaneBootDeps{}).reservePrimaryLinePool("solo", 2); err != nil {
			t.Fatalf("nil-Boot reserve = %v, want nil", err)
		}
	})

	t.Run("waveTelemetry reuses earlier lane telemetry and caches wave-owned provider once", func(t *testing.T) {
		t.Parallel()
		if got := existingWaveTelemetry(nil); got != nil {
			t.Fatalf("existingWaveTelemetry(nil) = %v, want nil", got)
		}
		want := &telemetry{}
		priorCases := []*boot{
			{libraryAuth: &libraryAuth{telemetry: want}},
			{adminMutation: &adminMutationRuntime{tel: want}},
			{collectorFailureReader: &collectorFailureReaderRuntime{tel: want}},
			{supplyChainReader: &supplyChainReaderRuntime{tel: want}},
			{supplyChainSuppressionWriter: &supplyChainSuppressionWriterRuntime{tel: want}},
			{codeFlowReader: &codeFlowReaderRuntime{tel: want}},
			{codeStores: &codeStoresRuntime{tel: want}},
			{statusReader: &statusReaderRuntime{tel: want}},
			{impactReader: &impactReaderRuntime{tel: want}},
			{repositoriesReader: &repositoriesReaderRuntime{tel: want}},
			{findingsReader: &findingsReaderRuntime{tel: want}},
			{packageRegistryReader: &packageRegistryReaderRuntime{tel: want}},
			{contentReader: &contentReaderRuntime{tel: want}},
			{g2PureTel: want},
			{searchReader: &searchReaderRuntime{tel: want}},
			{workItemReader: &workItemReaderRuntime{tel: want}},
			{serviceCatalogReader: &serviceCatalogReaderRuntime{tel: want}},
		}
		if got := existingBootTelemetry(&boot{searchReader: &searchReaderRuntime{tel: want}}); got != want {
			t.Fatalf("existingBootTelemetry(searchReader) = %p, want %p", got, want)
		}
		if got := existingBootTelemetry(&boot{workItemReader: &workItemReaderRuntime{tel: want}}); got != want {
			t.Fatalf("existingBootTelemetry(workItemReader) = %p, want %p", got, want)
		}
		if got := existingBootTelemetry(&boot{serviceCatalogReader: &serviceCatalogReaderRuntime{tel: want}}); got != want {
			t.Fatalf("existingBootTelemetry(serviceCatalogReader) = %p, want %p", got, want)
		}
		for i, b := range priorCases {
			tel, owned, err := (waveLaneBootDeps{Boot: b}).waveTelemetry()
			if err != nil || owned || tel != want {
				t.Fatalf("priorCase[%d] = (%p, %v, %v), want (%p, false, nil)", i, tel, owned, err, want)
			}
		}

		errBoom := errors.New("otel boom")
		bErr := &boot{}
		if _, _, err := (waveLaneBootDeps{
			Boot: bErr,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		}).waveTelemetry(); !errors.Is(err, errBoom) {
			t.Fatalf("waveTelemetry error = %v, want %v", err, errBoom)
		}
		if bErr.waveTelemetry != nil || len(bErr.pools) != 0 {
			t.Fatalf("failed telemetry mutated boot: tel=%v pools=%d", bErr.waveTelemetry, len(bErr.pools))
		}

		b := &boot{}
		var builds int
		built := &telemetry{}
		deps := waveLaneBootDeps{
			Boot: b,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				builds++
				return built, nil
			},
		}
		tel1, owned1, err := deps.waveTelemetry()
		if err != nil || !owned1 || tel1 != built {
			t.Fatalf("first waveTelemetry = (%p, %v, %v), want (%p, true, nil)", tel1, owned1, err, built)
		}
		tel2, owned2, err := deps.waveTelemetry()
		if err != nil || owned2 || tel2 != built {
			t.Fatalf("second waveTelemetry = (%p, %v, %v), want (%p, false, nil)", tel2, owned2, err, built)
		}
		if builds != 1 || len(b.pools) != 1 || b.pools[0].name != otelProvidersCloser {
			t.Fatalf("builds=%d pools=%d, want 1 and 1 otel_providers closer", builds, len(b.pools))
		}

		bDef := &boot{}
		telDef, ownedDef, err := (waveLaneBootDeps{
			Boot:   bDef,
			Getenv: func(string) string { return "" },
			Log:    slog.New(slog.DiscardHandler),
		}).waveTelemetry()
		if err != nil || !ownedDef || telDef == nil {
			t.Fatalf("default waveTelemetry = (%v, %v, %v), want non-nil owned", telDef, ownedDef, err)
		}
		bDef.pools[0].close(context.Background())
	})
}
