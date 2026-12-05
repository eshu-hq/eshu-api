// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
)

func correlationsBootCacheContains(wp weak.Pointer[boot]) bool {
	correlationsBootMu.Lock()
	defer correlationsBootMu.Unlock()
	_, ok := correlationsBootCache[wp]
	return ok
}

//go:noinline
func registerCorrelationsBootUnresolved(t *testing.T) weak.Pointer[boot] {
	t.Helper()
	b := &boot{}
	deps := waveLaneBootDeps{
		Boot:   b,
		Getenv: bootEnv(nil),
		APIKey: "key",
	}
	_ = correlationsRuntimeFor(deps)
	wp := weak.Make(b)
	if !correlationsBootCacheContains(wp) {
		t.Fatal("correlationsBootCache missing newly registered *boot entry")
	}
	runtime.KeepAlive(b)
	return wp
}

//go:noinline
func registerCorrelationsBootResolved(t *testing.T, srv *api.Server, tel *telemetry, stubDB *sql.DB) weak.Pointer[boot] {
	t.Helper()
	b := &boot{
		api:           srv,
		contentReader: &contentReaderRuntime{tel: tel},
	}
	// Capture b inside getenv to prove resolve clears transient boot inputs
	// so closures cannot indirectly keep *boot reachable from the cache.
	env := func(k string) string {
		if b == nil {
			return ""
		}
		return bootEnv(map[string]string{correlationsread.DSNEnv: corrBootTestDSN})(k)
	}
	deps := waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: env,
		APIKey: "key",
	}
	rt := correlationsRuntimeFor(deps)
	rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
		return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
	}
	rt.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
		return http.NewServeMux(), nil
	}
	h, missing, err := wireCorrelationsWaveLane(deps)
	if err != nil || len(missing) != 0 || h == nil {
		t.Fatalf("wireCorrelationsWaveLane = (%v, %v, %v), want wired handler", h, missing, err)
	}
	wp := weak.Make(b)
	if !correlationsBootCacheContains(wp) {
		t.Fatal("correlationsBootCache missing resolved *boot entry")
	}
	runtime.KeepAlive(b)
	return wp
}

func waitCorrelationsBootCacheEvicted(t *testing.T, wp weak.Pointer[boot]) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		runtime.Gosched()
		if !correlationsBootCacheContains(wp) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("correlationsBootCache entry was not evicted after *boot became unreachable (strong reference cycle)")
}

func TestCorrelationsBootCacheCleanupOnGC(t *testing.T) {
	t.Parallel()

	t.Run("unresolved_entry", func(t *testing.T) {
		t.Parallel()
		wp := registerCorrelationsBootUnresolved(t)
		waitCorrelationsBootCacheEvicted(t, wp)
	})

	t.Run("resolved_entry_clears_transient_boot_inputs", func(t *testing.T) {
		t.Parallel()
		tel, err := telemetryBuilder(bootEnv(nil), nil)
		if err != nil {
			t.Fatalf("telemetryBuilder: %v", err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })

		srv := api.NewServer("http://core.invalid", "key")
		stubDB := newCorrStubDB(t, 2)
		wp := registerCorrelationsBootResolved(t, srv, tel, stubDB)
		waitCorrelationsBootCacheEvicted(t, wp)
	})
}

func TestCorrelationsBootConcurrentWireSameBoot(t *testing.T) {
	t.Parallel()

	tel, err := telemetryBuilder(bootEnv(nil), nil)
	if err != nil {
		t.Fatalf("telemetryBuilder: %v", err)
	}
	t.Cleanup(func() { tel.shutdown(context.Background()) })

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{
		api:           srv,
		contentReader: &contentReaderRuntime{tel: tel},
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	var openCalls, probeCalls, muxCalls atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	sharedHandler := http.NewServeMux()

	deps := waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: bootEnv(map[string]string{correlationsread.DSNEnv: corrBootTestDSN}),
		APIKey: "key",
	}
	rt := correlationsRuntimeFor(deps)
	rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
		openCalls.Add(1)
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
		probeCalls.Add(1)
		return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
	}
	rt.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
		muxCalls.Add(1)
		return sharedHandler, nil
	}

	const workers = 16
	start := make(chan struct{})
	handlers := make([]http.Handler, workers)
	missings := make([][]string, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			<-start
			handlers[idx], missings[idx], errs[idx] = wireCorrelationsWaveLane(deps)
		}(i)
	}
	close(start)
	wg.Wait()

	if openCalls.Load() != 1 || probeCalls.Load() != 1 || muxCalls.Load() != 1 {
		t.Fatalf("calls open=%d probe=%d mux=%d, want 1/1/1", openCalls.Load(), probeCalls.Load(), muxCalls.Load())
	}
	if got := countClosersNamed(b, correlationsReadPoolCloser); got != 1 {
		t.Fatalf("correlations_read_pool closers = %d, want 1", got)
	}
	for i := range workers {
		if errs[i] != nil || len(missings[i]) != 0 || handlers[i] == nil {
			t.Fatalf("worker %d = (%v, %v, %v), want non-nil handler with no missing/err", i, handlers[i], missings[i], errs[i])
		}
		if handlers[i] != handlers[0] || handlers[i] != sharedHandler {
			t.Fatalf("worker %d returned distinct handler %p, want %p", i, handlers[i], sharedHandler)
		}
	}

	// Also race cold-cache insertion into correlationsBootCache on a fresh *boot.
	t.Run("cold_cache_insert", func(t *testing.T) {
		t.Parallel()
		coldBoot := &boot{}
		coldDeps := waveLaneBootDeps{
			Boot:   coldBoot,
			Getenv: bootEnv(nil),
			APIKey: "key",
		}
		coldStart := make(chan struct{})
		var coldWG sync.WaitGroup
		coldWG.Add(workers)
		for range workers {
			go func() {
				defer coldWG.Done()
				<-coldStart
				h, missing, err := wireCorrelationsWaveLane(coldDeps)
				if err != nil || h != nil || len(missing) != 1 {
					t.Errorf("cold wire = (%v, %v, %v), want missing DSN", h, missing, err)
				}
			}()
		}
		close(coldStart)
		coldWG.Wait()
	})
}
