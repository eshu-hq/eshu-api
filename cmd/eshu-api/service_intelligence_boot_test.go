// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func serviceIntelEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	if _, ok := vars[pgpools.ReadDSNEnv]; !ok {
		vars[pgpools.ReadDSNEnv] = servicesReaderDSN
	}
	return vars
}

func TestApplyServiceIntelligenceReportComputeAbsentStoresAndConfigRefusals(t *testing.T) {
	t.Parallel()

	t.Run("absent stores reads only presence keys and opens nothing", func(t *testing.T) {
		t.Parallel()

		var mu sync.Mutex
		var seen []string
		getenv := func(k string) string {
			mu.Lock()
			seen = append(seen, k)
			mu.Unlock()
			return ""
		}
		b := &boot{api: api.NewServer("key")}
		graph := newGraphReadRuntime(b, getenv)
		graph.openSource = func(graphread.Config) (*graphread.Source, error) {
			t.Fatalf("absent stores opened graph")
			return nil, nil
		}
		svcSrc := &countingServicesSource{}
		scSrc := &countingSupplySource{}
		if err := applyServiceIntelligenceReportComputeWith(b, b.api, getenv, "key", graph, svcSrc.source, scSrc.source, nil); err != nil {
			t.Fatalf("absent stores: err = %v, want nil", err)
		}
		if svcSrc.calls != 0 || scSrc.calls.Load() != 0 {
			t.Fatalf("absent stores opened stores: svc=%d sc=%d", svcSrc.calls, scSrc.calls.Load())
		}
		for _, k := range seen {
			if k != graphread.EnvURI && k != pgpools.ReadDSNEnv {
				t.Fatalf("absent stores read unexpected env key %q (seen=%v)", k, seen)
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
			srv := api.NewServer("key")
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
		srv := api.NewServer("")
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
			vars := map[string]string{
				pgpools.ReadDSNEnv: servicesReaderDSN,
			}
			if tc.withNeo {
				vars = serviceIntelEnv(nil)
			}
			srv := api.NewServer("key")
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
		if err := applyServiceIntelligenceReportComputeWith(&boot{}, api.NewServer("key"),
			bootEnv(vars), "key", newGraphReadRuntime(&boot{}, bootEnv(vars)), svcErr.source, scReady.source, nil); !errors.Is(err, errServiceIntelTestBoom) {
			t.Fatalf("services reader err = %v, want wrapped %v", err, errServiceIntelTestBoom)
		}
		svcReady := &countingServicesSource{reader: &servicesReader{DB: readyDB}}
		scErr := &countingSupplySource{err: errServiceIntelTestBoom}
		if err := applyServiceIntelligenceReportComputeWith(&boot{}, api.NewServer("key"),
			bootEnv(vars), "key", newGraphReadRuntime(&boot{}, bootEnv(vars)), svcReady.source, scErr.source, nil); !errors.Is(err, errServiceIntelTestBoom) {
			t.Fatalf("supply reader err = %v, want wrapped %v", err, errServiceIntelTestBoom)
		}
	})

	// Cohesive boot (#889): services and supply-chain readers
	// share the one read pool, so the post-services primary line
	// sums the single "pg pools" term plus reserved Wave 5 terms.
	t.Run("pg pools + wave5 terms over the share refuse at primary-line budget", func(t *testing.T) {
		t.Parallel()

		bootFor := func(t *testing.T, pgMax int, extraWave5 []primaryLineTerm) error {
			t.Helper()
			log, _ := bootLog()
			srv := api.NewServer("key")
			b := &boot{api: srv, wave5PrimaryPools: extraWave5}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			b.pgPools = stagedPGRead(statusFakePool(t, pgMax))

			vars := map[string]string{pgpools.ReadDSNEnv: servicesReaderDSN}
			b.servicesReader = newServicesReaderRuntime(b, srv, bootEnv(vars), log)
			b.supplyChainReader = newSupplyChainReaderRuntime(b, srv, bootEnv(vars), log)
			return applyServiceIntelligenceReportCompute(b, srv, bootEnv(vars), "key", newGraphReadRuntime(b, bootEnv(vars)), log)
		}

		share := poolbudget.PrimaryPerReplicaShare()
		if err := bootFor(t, share-1, []primaryLineTerm{{name: "wave5 probe", conns: 2}}); err == nil ||
			!strings.Contains(err.Error(), "primary-line pool budget") ||
			!strings.Contains(err.Error(), "pg pools") ||
			!strings.Contains(err.Error(), "wave5 probe") {
			t.Fatalf("(share-1) + wave5(2) overflow = %v, want refusal naming pg pools + wave5 probe", err)
		}
		if err := bootFor(t, share, nil); err != nil {
			t.Fatalf("share boundary = %v, want nil", err)
		}
		if err := bootFor(t, share-2, []primaryLineTerm{{name: "wave5 probe", conns: 2}}); err != nil {
			t.Fatalf("(share-2) + wave5(2) boundary = %v, want nil", err)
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
			var captured localquery.ServiceIntelligenceReportDeps
			var mountCalls int
			serviceIntelligenceReportMounter = func(mux *http.ServeMux, deps localquery.ServiceIntelligenceReportDeps) error {
				mountCalls++
				captured = deps
				return origMounter(mux, deps)
			}

			log, _ := bootLog()
			srv := api.NewServer("key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			vars := serviceIntelEnv(map[string]string{
				supplyChainWinnersGateEnv: tc.winnersEnv,
			})
			sharedDB := statusFakePool(t, 2)
			b.pgPools = stagedPGRead(sharedDB)
			b.servicesReader = newServicesReaderRuntime(b, srv, bootEnv(vars), log)
			b.supplyChainReader = newSupplyChainReaderRuntime(b, srv, bootEnv(vars), log)

			if err := applyServiceIntelligenceReportCompute(b, srv, bootEnv(vars), "key", newGraphReadRuntime(b, bootEnv(vars)), log); err != nil {
				t.Fatalf("applyServiceIntelligenceReportCompute: %v", err)
			}
			if mountCalls != 1 {
				t.Fatalf("mountCalls = %d, want 1", mountCalls)
			}
			// Cohesive boot (#889): both readers serve from the
			// one shared read pool; the mux still requires both
			// handles non-nil (no silent fallback).
			if captured.DB == nil || captured.SupplyChainDB == nil || captured.DB != sharedDB || captured.SupplyChainDB != sharedDB {
				t.Fatalf("captured DB=%p SupplyChainDB=%p, want both bound to the shared read pool %p", captured.DB, captured.SupplyChainDB, sharedDB)
			}
			if captured.Graph == nil || captured.GraphBackend != localquery.GraphBackendNeo4j {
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

	// Verify applyWave5Lanes rejects invalid profile when #280 stores are configured.
	t.Run("applyWave5Lanes rejects invalid profile when #280 stores configured", func(t *testing.T) {
		t.Setenv(pgpools.ReadDSNEnv, servicesReaderDSN)
		t.Setenv(g2PureQueryProfileEnv, "staging")
		s := newServer("key", slog.New(slog.DiscardHandler))
		apiSrv := api.NewServer("key")
		b := &boot{api: apiSrv}
		if err := s.applyWave5Lanes(b, apiSrv, nil); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("applyWave5Lanes = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
		}
	})
}

var errServiceIntelTestBoom = errors.New("test boom")
