// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

func serviceIntelEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.ServiceIntelligenceReportComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

func TestApplyServiceIntelligenceReportComputeOffAndConfigRefusals(t *testing.T) {
	t.Parallel()

	t.Run("flag OFF reads only dedicated flag and opens nothing", func(t *testing.T) {
		t.Parallel()

		for _, val := range []string{"", "false", "0", "yes"} {
			var mu sync.Mutex
			var seen []string
			getenv := func(k string) string {
				mu.Lock()
				seen = append(seen, k)
				mu.Unlock()
				if k == api.ServiceIntelligenceReportComputeEnvVar {
					return val
				}
				return "true" // must not affect #280
			}
			b := &boot{api: api.NewServer("http://core.invalid", "key")}
			graph := newGraphReadRuntime(b, getenv)
			graph.openSource = func(graphread.Config) (*graphread.Source, error) {
				t.Fatalf("flag OFF opened graph")
				return nil, nil
			}
			svcSrc := &countingServicesSource{}
			scSrc := &countingSupplySource{}
			if err := applyServiceIntelligenceReportComputeWith(b, b.api, getenv, "key", graph, svcSrc.source, scSrc.source, nil); err != nil {
				t.Fatalf("flag=%q: err = %v, want nil", val, err)
			}
			if svcSrc.calls != 0 || scSrc.calls.Load() != 0 {
				t.Fatalf("flag=%q opened stores: svc=%d sc=%d", val, svcSrc.calls, scSrc.calls.Load())
			}
			if len(seen) != 1 || seen[0] != api.ServiceIntelligenceReportComputeEnvVar {
				t.Fatalf("flag=%q read env keys %v, want only [%s]", val, seen, api.ServiceIntelligenceReportComputeEnvVar)
			}
		}
	})

	t.Run("non-production profile and invalid winners flag refuse boot", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			vars map[string]string
			want string
		}{
			{
				name: "non-production profile",
				vars: serviceIntelEnv(map[string]string{g2PureQueryProfileEnv: "development"}),
				want: g2PureQueryProfileEnv,
			},
			{
				name: "invalid winners bool",
				vars: serviceIntelEnv(map[string]string{supplyChainWinnersGateEnv: "notabool"}),
				want: supplyChainWinnersGateEnv,
			},
			{
				name: "invalid graph config",
				vars: serviceIntelEnv(map[string]string{graphread.EnvURI: ":::bogus:::"}),
				want: graphread.EnvURI,
			},
		} {
			srv := api.NewServer("http://core.invalid", "key")
			b := &boot{api: srv}
			graph := newGraphReadRuntime(b, bootEnv(tc.vars))
			svcSrc := &countingServicesSource{}
			scSrc := &countingSupplySource{}
			err := applyServiceIntelligenceReportComputeWith(b, srv, bootEnv(tc.vars), "key", graph, svcSrc.source, scSrc.source, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s: err = %v, want naming %q", tc.name, err, tc.want)
			}
			if svcSrc.calls != 0 || scSrc.calls.Load() != 0 {
				t.Fatalf("%s opened pools before refusing: svc=%d sc=%d", tc.name, svcSrc.calls, scSrc.calls.Load())
			}
		}
	})

	t.Run("empty apiKey logs error and skips opening stores", func(t *testing.T) {
		t.Parallel()

		var logs bytes.Buffer
		srv := api.NewServer("http://core.invalid", "")
		b := &boot{api: srv}
		graph := newGraphReadRuntime(b, bootEnv(serviceIntelEnv(nil)))
		graph.openSource = func(graphread.Config) (*graphread.Source, error) {
			t.Fatal("empty apiKey opened graph")
			return nil, nil
		}
		svcSrc := &countingServicesSource{}
		scSrc := &countingSupplySource{}
		if err := applyServiceIntelligenceReportComputeWith(b, srv, bootEnv(serviceIntelEnv(nil)), "", graph, svcSrc.source, scSrc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("empty apiKey: err = %v, want nil", err)
		}
		if svcSrc.calls != 0 || scSrc.calls.Load() != 0 {
			t.Fatalf("empty apiKey opened stores: svc=%d sc=%d", svcSrc.calls, scSrc.calls.Load())
		}
		if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source (shared key)") {
			t.Fatalf("logs = %s, want ERROR naming shared key", logs.String())
		}
	})
}

func TestApplyServiceIntelligenceReportComputeThreeStoreReadinessAndBudget(t *testing.T) {
	t.Parallel()

	t.Run("any single missing store leaves library nil and answers permanent local 503", func(t *testing.T) {
		t.Parallel()

		readyDB := statusFakePool(t, 2)
		for _, tc := range []struct {
			name    string
			withNeo bool
			svcSrc  servicesReaderSource
			scSrc   supplyChainReaderSource
		}{
			{
				name:    "graph absent",
				withNeo: false,
				svcSrc:  (&countingServicesSource{reader: &servicesReader{DB: readyDB}}).source,
				scSrc:   (&countingSupplySource{reader: &supplyChainReader{DB: readyDB}}).source,
			},
			{
				name:    "services DB missing",
				withNeo: true,
				svcSrc:  (&countingServicesSource{missing: []string{"services_read"}}).source,
				scSrc:   (&countingSupplySource{reader: &supplyChainReader{DB: readyDB}}).source,
			},
			{
				name:    "supply-chain DB missing",
				withNeo: true,
				svcSrc:  (&countingServicesSource{reader: &servicesReader{DB: readyDB}}).source,
				scSrc:   (&countingSupplySource{missing: []string{"supply_chain_read"}}).source,
			},
			{
				name:    "nil supply source",
				withNeo: true,
				svcSrc:  (&countingServicesSource{reader: &servicesReader{DB: readyDB}}).source,
				scSrc:   nil,
			},
		} {
			vars := map[string]string{api.ServiceIntelligenceReportComputeEnvVar: "true"}
			if tc.withNeo {
				vars = serviceIntelEnv(nil)
			}
			srv := api.NewServer("http://core.invalid", "key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			var logs bytes.Buffer
			err := applyServiceIntelligenceReportComputeWith(b, srv, bootEnv(vars), "key",
				newGraphReadRuntime(b, bootEnv(vars)), tc.svcSrc, tc.scSrc, slog.New(slog.NewJSONHandler(&logs, nil)))
			if err != nil {
				t.Fatalf("%s: boot err = %v, want nil (partial readiness answers local 503)", tc.name, err)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/v0/services/payments/intelligence-report", nil)
			req.Header.Set("Authorization", "Bearer key")
			rec := httptest.NewRecorder()
			srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Fatalf("%s: status=%d Retry-After=%q, want permanent 503", tc.name, rec.Code, rec.Header().Get("Retry-After"))
			}
		}

		// Direct builder refuses any nil dependency (never falls back to SupplyChainDB=nil).
		if _, err := buildServiceIntelligenceReportMux(nil, readyDB, nil, false, nil, nil); err == nil {
			t.Fatal("buildServiceIntelligenceReportMux accepted nil servicesDB/graph")
		}
		if _, err := buildServiceIntelligenceReportMux(readyDB, nil, nil, false, nil, nil); err == nil {
			t.Fatal("buildServiceIntelligenceReportMux accepted nil supplyChainDB/graph")
		}

		// Reader errors refuse boot before mounting anything.
		svcErr := &countingServicesSource{err: errServiceIntelTestBoom}
		scReady := &countingSupplySource{reader: &supplyChainReader{DB: readyDB}}
		vars := serviceIntelEnv(nil)
		if err := applyServiceIntelligenceReportComputeWith(&boot{}, api.NewServer("http://core.invalid", "key"),
			bootEnv(vars), "key", newGraphReadRuntime(&boot{}, bootEnv(vars)), svcErr.source, scReady.source, nil); !errors.Is(err, errServiceIntelTestBoom) {
			t.Fatalf("services reader err = %v, want wrapped %v", err, errServiceIntelTestBoom)
		}
		svcReady := &countingServicesSource{reader: &servicesReader{DB: readyDB}}
		scErr := &countingSupplySource{err: errServiceIntelTestBoom}
		if err := applyServiceIntelligenceReportComputeWith(&boot{}, api.NewServer("http://core.invalid", "key"),
			bootEnv(vars), "key", newGraphReadRuntime(&boot{}, bootEnv(vars)), svcReady.source, scErr.source, nil); !errors.Is(err, errServiceIntelTestBoom) {
			t.Fatalf("supply reader err = %v, want wrapped %v", err, errServiceIntelTestBoom)
		}
	})

	t.Run("services_read + supply_read > 124 refuses even with ESHU_API_SUPPLY_CHAIN_COMPUTE OFF", func(t *testing.T) {
		t.Parallel()

		bootFor := func(t *testing.T, svcMax, scMax int, extraWave5 []primaryLineTerm) error {
			t.Helper()
			log, _ := bootLog()
			srv := api.NewServer("http://core.invalid", "key")
			b := &boot{api: srv, wave5PrimaryPools: extraWave5}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			vars := map[string]string{
				api.ServiceIntelligenceReportComputeEnvVar: "true",
				servicesread.DSNEnv:                        servicesReaderDSN,
				servicesread.MaxConnsEnv:                   strconv.Itoa(svcMax),
				supplyread.DSNEnv:                          supplyReaderDSN,
				supplyread.MaxConnsEnv:                     strconv.Itoa(scMax),
			}
			svcRT := newServicesReaderRuntime(b, srv, bootEnv(vars), log)
			svcRT.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
				return statusFakePool(t, cfg.MaxConns()), nil
			}
			svcRT.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
				return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
			}
			scRT := newSupplyChainReaderRuntime(b, srv, bootEnv(vars), log)
			scRT.open = func(cfg supplyread.Config, _ supplyread.OpenOptions) (*sql.DB, error) {
				return statusFakePool(t, cfg.MaxConns()), nil
			}
			scRT.probe = (&supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}).probe
			b.servicesReader = svcRT
			b.supplyChainReader = scRT
			return applyServiceIntelligenceReportCompute(b, srv, bootEnv(vars), "key", newGraphReadRuntime(b, bootEnv(vars)), log)
		}

		share := poolbudget.PrimaryPerReplicaShare()
		if err := bootFor(t, share-1, 2, nil); err == nil ||
			!strings.Contains(err.Error(), "primary-line pool budget") ||
			!strings.Contains(err.Error(), "services reader") ||
			!strings.Contains(err.Error(), "supply-chain reader") {
			t.Fatalf("123 + 2 overflow = %v, want refusal naming services reader + supply-chain reader", err)
		}
		if err := bootFor(t, share-2, 2, nil); err != nil {
			t.Fatalf("122 + 2 boundary = %v, want nil", err)
		}
		if err := bootFor(t, share-3, 2, []primaryLineTerm{{name: "wave5 probe", conns: 2}}); err == nil ||
			!strings.Contains(err.Error(), "wave5 probe") {
			t.Fatalf("121 + 2 + wave5(2) overflow = %v, want refusal naming wave5 probe", err)
		}
	})
}

func TestApplyServiceIntelligenceReportWiresDepsAndWave5Lanes(t *testing.T) {
	// Mutates package test seam serviceIntelligenceReportMounter: keep sequential.
	origMounter := serviceIntelligenceReportMounter
	t.Cleanup(func() { serviceIntelligenceReportMounter = origMounter })

	for _, tc := range []struct {
		name        string
		winnersEnv  string
		wantWinners bool
	}{
		{name: "winners default true", winnersEnv: "", wantWinners: true},
		{name: "winners explicit false", winnersEnv: "false", wantWinners: false},
		{name: "winners true", winnersEnv: "true", wantWinners: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var captured coreserve.ServiceIntelligenceReportDeps
			var mountCalls int
			serviceIntelligenceReportMounter = func(mux *http.ServeMux, deps coreserve.ServiceIntelligenceReportDeps) error {
				mountCalls++
				captured = deps
				return origMounter(mux, deps)
			}

			log, _ := bootLog()
			srv := api.NewServer("http://core.invalid", "key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			vars := serviceIntelEnv(map[string]string{
				servicesread.DSNEnv:       servicesReaderDSN,
				supplyread.DSNEnv:         supplyReaderDSN,
				supplyChainWinnersGateEnv: tc.winnersEnv,
			})
			svcRT := newServicesReaderRuntime(b, srv, bootEnv(vars), log)
			svcRT.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
				return statusFakePool(t, cfg.MaxConns()), nil
			}
			svcRT.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
				return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
			}
			scRT := newSupplyChainReaderRuntime(b, srv, bootEnv(vars), log)
			scRT.open = func(cfg supplyread.Config, _ supplyread.OpenOptions) (*sql.DB, error) {
				return statusFakePool(t, cfg.MaxConns()), nil
			}
			scRT.probe = (&supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}).probe
			b.servicesReader = svcRT
			b.supplyChainReader = scRT

			if err := applyServiceIntelligenceReportCompute(b, srv, bootEnv(vars), "key", newGraphReadRuntime(b, bootEnv(vars)), log); err != nil {
				t.Fatalf("applyServiceIntelligenceReportCompute: %v", err)
			}
			if mountCalls != 1 {
				t.Fatalf("mountCalls = %d, want 1", mountCalls)
			}
			if captured.DB == nil || captured.SupplyChainDB == nil || captured.DB == captured.SupplyChainDB {
				t.Fatalf("captured DB=%p SupplyChainDB=%p, want distinct non-nil pools", captured.DB, captured.SupplyChainDB)
			}
			if captured.Graph == nil || captured.GraphBackend != coreserve.GraphBackendNeo4j {
				t.Fatalf("captured Graph=%v GraphBackend=%q, want Neo4j", captured.Graph, captured.GraphBackend)
			}
			if captured.ReadImpactFromWinners != tc.wantWinners {
				t.Fatalf("ReadImpactFromWinners = %v, want %v", captured.ReadImpactFromWinners, tc.wantWinners)
			}
			if captured.Profile != servicesQueryProfile || captured.Instruments == nil || captured.Logger == nil {
				t.Fatalf("unexpected deps: Profile=%q Instruments=%p Logger=%v", captured.Profile, captured.Instruments, captured.Logger)
			}
			if captured.Getenv(supplyChainWinnersGateEnv) != "" {
				t.Fatal("Getenv leaked host environment variable; want blank servicesGateGetenv")
			}
		})
	}

	t.Run("parseServiceIntelWinnersRead defaults true on nil or blank getenv", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			getenv func(string) string
		}{
			{name: "nil getenv", getenv: nil},
			{name: "blank value", getenv: func(string) string { return "   " }},
		} {
			got, err := parseServiceIntelWinnersRead(tc.getenv)
			if err != nil || !got {
				t.Fatalf("%s: parseServiceIntelWinnersRead = (%v, %v), want (true, nil)", tc.name, got, err)
			}
		}
	})

	// Verify applyWave5Lanes routes #280 flag via os.Getenv.
	t.Run("applyWave5Lanes rejects invalid profile when #280 flag ON", func(t *testing.T) {
		t.Setenv(api.ServiceIntelligenceReportComputeEnvVar, "true")
		t.Setenv(g2PureQueryProfileEnv, "staging")
		s := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler))
		apiSrv := api.NewServer("https://core:8443", "key")
		b := &boot{api: apiSrv}
		if err := s.applyWave5Lanes(b, apiSrv, nil); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("applyWave5Lanes = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
		}
	})
}

var errServiceIntelTestBoom = errors.New("test boom")
