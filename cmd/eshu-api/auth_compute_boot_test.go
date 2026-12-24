// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// bootSealStore is the minimal store behind the boot-wiring proof:
// it satisfies coreserve.AuthProviderStore and the SetupNeeded port
// the flag-ON setup-state lane asserts, so the only way the 200 body
// can carry the deployment mode is through applyAuthCompute.
type bootSealStore struct{}

func (bootSealStore) ListLoginProviders(_ context.Context, _ string) ([]coreserve.AuthProviderItem, error) {
	return []coreserve.AuthProviderItem{}, nil
}

func (bootSealStore) SetupNeeded(_ context.Context) (bool, error) { return true, nil }

// bootEnv returns a getenv over a fixed map.
func bootEnv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// authPoolsFromPG stages cohesive pools as the auth library pools:
// every configured role is ready over its own handle, mirroring a
// boot whose probes passed (#889).
func authPoolsFromPG(pools *pgpools.Pools) *authPools {
	pg := &pgPoolsBoot{pools: pools}
	pg.readDB, _ = pools.DB(pgpools.Read)
	pg.readReady = pg.readDB != nil
	pg.authDB, _ = pools.DB(pgpools.AuthWrite)
	pg.authReady = pg.authDB != nil
	pg.adminDB, _ = pools.DB(pgpools.AdminWrite)
	pg.adminReady = pg.adminDB != nil
	pg.auditDB, _ = pools.DB(pgpools.AuditWrite)
	pg.auditReady = pg.auditDB != nil
	return &authPools{pg: pg}
}

// openAuthPoolsForTest loads the cohesive pool config from vars,
// opens the pools lazily, and returns them staged as authPools. It
// mirrors the pg boot's telemetry registration (pg_* pool gauges and
// connect-failure counters) so metrics assertions read the same
// series production serves.
func openAuthPoolsForTest(t *testing.T, vars map[string]string) *authPools {
	t.Helper()
	cfg, err := pgpools.LoadConfig(bootEnv(vars))
	if err != nil {
		t.Fatalf("pgpools.LoadConfig: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tel, err := telemetryBuilder(bootEnv(vars), log)
	if err != nil {
		t.Fatalf("telemetryBuilder: %v", err)
	}
	t.Cleanup(func() { tel.shutdown(context.Background()) })
	counters := make(map[pgpools.Role]func(string), len(cfg.Configured()))
	for _, role := range cfg.Configured() {
		fn, err := tel.providers.RegisterConnectFailures(role.PoolLabel(), pgpools.ConnectReasons())
		if err != nil {
			t.Fatalf("RegisterConnectFailures: %v", err)
		}
		counters[role] = fn
	}
	pools, err := pgpools.Open(cfg, pgpools.OpenOptions{
		OnConnectFailure: func(role pgpools.Role, reason string) {
			if fn, ok := counters[role]; ok {
				fn(reason)
			}
		},
	})
	if err != nil {
		t.Fatalf("pgpools.Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	for _, role := range pools.Configured() {
		db, _ := pools.DB(role)
		if err := tel.providers.RegisterDBStats(role.PoolLabel(), db); err != nil {
			t.Fatalf("RegisterDBStats: %v", err)
		}
	}
	ap := authPoolsFromPG(pools)
	ap.pg.tel = tel
	return ap
}

// stubAuthPoolOpen swaps the cohesive pool constructor for the test
// and records each call and the pools it built.
func stubAuthPoolOpen(t *testing.T) *[]*pgpools.Pools {
	t.Helper()
	var opened []*pgpools.Pools
	prev := pgPoolsOpen
	pgPoolsOpen = func(cfg pgpools.Config, opts pgpools.OpenOptions) (*pgpools.Pools, error) {
		p, err := pgpools.Open(cfg, opts)
		if err == nil {
			opened = append(opened, p)
		}
		return p, err
	}
	t.Cleanup(func() { pgPoolsOpen = prev })
	return &opened
}

// serveBootSetupState wires a server through applyAuthCompute with
// the given env and fetches the public setup-state read.
func serveBootSetupState(t *testing.T, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	srv := api.NewServer("key").WithAuthProviderStore(bootSealStore{})
	lib, err := applyAuthCompute(srv, bootEnv(vars), "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthCompute() = %v, want no error", err)
	}
	shutdownLibraryAuth(t, lib)
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
	return rec
}

// TestApplyAuthComputeEchoesBootstrapModeWhenOn pins the boot wiring
// end to end: flag ON plus a deployment mode reaches the served 200
// body. Dropping the WithBootstrapMode call leaves the echo empty
// and fails this test.
func TestApplyAuthComputeEchoesBootstrapModeWhenOn(t *testing.T) {
	rec := serveBootSetupState(t, map[string]string{
		api.BootstrapModeEnvVar:    "sso-only",
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("flag-ON setup-state = %d, want 200 from the wired store", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"bootstrap_mode":"sso-only"`) {
		t.Fatalf("setup-state body = %q, want the sso-only mode echo", rec.Body.String())
	}
}

// TestApplyAuthComputeRefusesBogusModeWhenOn pins the fail-closed
// leg at the helper: an invalid mode returns the error that refuses boot.
func TestApplyAuthComputeRefusesBogusModeWhenOn(t *testing.T) {
	srv := api.NewServer("key")
	_, err := applyAuthCompute(srv, bootEnv(map[string]string{
		api.BootstrapModeEnvVar: "bogus",
	}), "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("applyAuthCompute() with bogus mode and flag ON = nil, want an error")
	}
}
