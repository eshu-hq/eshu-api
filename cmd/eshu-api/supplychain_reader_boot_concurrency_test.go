// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

func TestSupplyChainReaderConcurrentSourceAndTelemetryReuse(t *testing.T) {
	t.Parallel()

	t.Run("concurrent source calls are serialized and memoized once", func(t *testing.T) {
		t.Parallel()

		rt, b, _, calls, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
		var opens atomic.Int32
		rt.open = func(cfg supplyread.Config, _ supplyread.OpenOptions) (*sql.DB, error) {
			opens.Add(1)
			return statusFakePool(t, cfg.MaxConns()), nil
		}

		const workers = 8
		var wg sync.WaitGroup
		wg.Add(workers)
		readers := make([]*supplyChainReader, workers)
		errs := make([]error, workers)
		missings := make([][]string, workers)
		start := make(chan struct{})
		for i := range workers {
			go func(idx int) {
				defer wg.Done()
				<-start
				readers[idx], missings[idx], errs[idx] = rt.source()
			}(i)
		}
		close(start)
		wg.Wait()

		if opens.Load() != 1 || calls.calls.Load() != 1 {
			t.Fatalf("opens=%d probes=%d, want 1 open and 1 probe", opens.Load(), calls.calls.Load())
		}
		for i := range workers {
			if errs[i] != nil || len(missings[i]) != 0 || readers[i] == nil || readers[i] != readers[0] {
				t.Fatalf("worker %d = (%p, %v, %v), want %p", i, readers[i], missings[i], errs[i], readers[0])
			}
		}
		if got := strings.Count(strings.Join(closerNames(b), ","), otelProvidersCloser); got != 1 {
			t.Fatalf("otel closers = %d in %v, want 1", got, closerNames(b))
		}
	})

	t.Run("lazy supplyChainReader reuses post-services and wave5 telemetry and preserves /metrics", func(t *testing.T) {
		t.Parallel()

		log, _ := bootLog()
		srv := api.NewServer("http://core.invalid", "key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

		svcRT := newServicesReaderRuntime(b, srv, servicesReaderEnv(nil), log)
		svcRT.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, cfg.MaxConns()), nil
		}
		svcRT.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
			return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
		}
		b.servicesReader = svcRT
		svcReader, missing, err := svcRT.source()
		if err != nil || len(missing) != 0 || svcReader == nil {
			t.Fatalf("services source = (%v, %v, %v), want ready reader", svcReader, missing, err)
		}

		supplyRT := newSupplyChainReaderRuntime(b, srv, supplyReaderEnv(nil), log)
		supplyRT.open = func(cfg supplyread.Config, _ supplyread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, cfg.MaxConns()), nil
		}
		supplyRT.probe = (&supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}).probe
		b.supplyChainReader = supplyRT
		scReader, missing, err := supplyRT.source()
		if err != nil || len(missing) != 0 || scReader == nil {
			t.Fatalf("supply source = (%v, %v, %v), want ready reader", scReader, missing, err)
		}

		if scReader.Instruments != svcReader.Instruments {
			t.Fatalf("supply instruments = %p, want shared %p", scReader.Instruments, svcReader.Instruments)
		}
		if got := strings.Count(strings.Join(closerNames(b), ","), otelProvidersCloser); got != 1 {
			t.Fatalf("otel closers = %d in %v, want 1", got, closerNames(b))
		}
		rec := httptest.NewRecorder()
		srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		for series, want := range map[string]int{
			`eshu_api_db_pool_max_open_connections{|pool="services_read"`:     2,
			`eshu_api_db_pool_max_open_connections{|pool="supply_chain_read"`: 2,
		} {
			name, label, _ := strings.Cut(series, "|")
			if got := ackMetric(rec.Body.String(), name, label); got != want {
				t.Errorf("GET /metrics %s%s = %d, want %d", name, label, got, want)
			}
		}

		// codeowners, compare, and wave5 telemetry must also be reused by supply and services runtimes.
		for name, setTel := range map[string]func(*boot, *telemetry){
			"codeowners": func(bt *boot, tel *telemetry) { bt.codeownersReader = &codeownersReaderRuntime{tel: tel} },
			"compare":    func(bt *boot, tel *telemetry) { bt.compareReader = &compareReaderRuntime{tel: tel} },
			"wave5":      func(bt *boot, tel *telemetry) { bt.wave5Telemetry = tel },
		} {
			priorTel, err := telemetryBuilder(bootEnv(nil), log)
			if err != nil {
				t.Fatalf("%s telemetryBuilder: %v", name, err)
			}
			bt := &boot{api: api.NewServer("http://core.invalid", "key")}
			bt.opened(otelProvidersCloser, priorTel.shutdown)
			t.Cleanup(func() { closePools(bt.closers(), poolCloseTimeout, nil) })
			setTel(bt, priorTel)

			rt := newSupplyChainReaderRuntime(bt, bt.api, supplyReaderEnv(nil), log)
			rt.open = func(cfg supplyread.Config, _ supplyread.OpenOptions) (*sql.DB, error) {
				return statusFakePool(t, cfg.MaxConns()), nil
			}
			rt.probe = (&supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}).probe
			if _, _, err := rt.source(); err != nil {
				t.Fatalf("%s supply source: %v", name, err)
			}
			if rt.tel != priorTel {
				t.Fatalf("%s: supplyChainReaderRuntime.tel = %p, want reused %p", name, rt.tel, priorTel)
			}
			if got := strings.Count(strings.Join(closerNames(bt), ","), otelProvidersCloser); got != 1 {
				t.Fatalf("%s: otel closers = %d, want 1", name, got)
			}
		}

		// When wave5Telemetry initialized first (#206 before #280), lazy servicesReader must reuse it too.
		priorTel, err := telemetryBuilder(bootEnv(nil), log)
		if err != nil {
			t.Fatalf("wave5 telemetryBuilder: %v", err)
		}
		bt := &boot{api: api.NewServer("http://core.invalid", "key"), wave5Telemetry: priorTel}
		bt.opened(otelProvidersCloser, priorTel.shutdown)
		t.Cleanup(func() { closePools(bt.closers(), poolCloseTimeout, nil) })
		lazySvc := newServicesReaderRuntime(bt, bt.api, servicesReaderEnv(nil), log)
		lazySvc.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, cfg.MaxConns()), nil
		}
		lazySvc.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
			return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
		}
		if _, _, err := lazySvc.source(); err != nil {
			t.Fatalf("lazySvc.source: %v", err)
		}
		if lazySvc.tel != priorTel {
			t.Fatalf("lazySvc.tel = %p, want reused wave5Telemetry %p", lazySvc.tel, priorTel)
		}
	})
}
