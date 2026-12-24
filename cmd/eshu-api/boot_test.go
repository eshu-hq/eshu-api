// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// testHandler boots srv the way run does and returns the handler chain,
// closing every pool the boot opened when the test ends.
func testHandler(t *testing.T, srv *server) (http.Handler, error) {
	t.Helper()
	b, err := srv.build()
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })
	return b.handler, nil
}

// TestBootOpenedClosesInReverseOpenOrder pins the close order the
// drain relies on: the last pool the boot opened closes first.
func TestBootOpenedClosesInReverseOpenOrder(t *testing.T) {
	t.Parallel()

	var order []string
	b := &boot{}
	for _, name := range []string{pgPoolsCloser, otelProvidersCloser, graphReadPoolCloser} {
		b.opened(name, func(context.Context) { order = append(order, name) })
	}
	closePools(b.pools, poolCloseTimeout, nil)
	want := graphReadPoolCloser + "," + otelProvidersCloser + "," + pgPoolsCloser
	if got := strings.Join(order, ","); got != want {
		t.Errorf("close order = %s, want %s", got, want)
	}
}

// TestBootFailureClosesOpenedPool pins the boot unwind: when a step
// after the cohesive Postgres pools opened refuses the boot, build
// returns the error and the shared read pool has been closed by the
// pg_pools closer, so a failed boot leaks no pool (#889).
func TestBootFailureClosesOpenedPool(t *testing.T) {
	cases := map[string]func(t *testing.T){
		// The auth compute lane refuses a bogus bootstrap mode.
		"auth compute refuses": func(t *testing.T) {
			t.Setenv(api.BootstrapModeEnvVar, "bogus")
		},
		// A later graph lane refuses an invalid graph URI.
		"graph lane refuses": func(t *testing.T) {
			t.Setenv("ESHU_API_GRAPH_READ_URI", ":::bogus:::")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			swapPGSeams(t, compatibleProbe)
			var captured *pgpools.Pools
			pgPoolsOpen = func(cfg pgpools.Config, opts pgpools.OpenOptions) (*pgpools.Pools, error) {
				pools, err := pgpools.Open(cfg, opts)
				captured = pools
				return pools, err
			}
			t.Setenv(pgpools.ReadDSNEnv, pgReadDSN)
			t.Setenv(pgpools.AuthWriteDSNEnv, "")
			t.Setenv(pgpools.AdminWriteDSNEnv, "")
			t.Setenv(pgpools.AuditWriteDSNEnv, "")
			setup(t)
			srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
			if b, err := srv.build(); err == nil {
				t.Fatalf("build() = %v, want a boot refusal", b)
			}
			if captured == nil {
				t.Fatal("pg pools never opened; want the refusal after openPGPools")
			}
			db, ok := captured.DB(pgpools.Read)
			if !ok || db == nil {
				t.Fatal("captured pools have no read DB")
			}
			if err := db.PingContext(context.Background()); err == nil ||
				!strings.Contains(err.Error(), "database is closed") {
				t.Errorf("read pool ping after failed boot = %v, want database is closed", err)
			}
		})
	}
}

// TestBootNoPoolsMountedHandsBackServer pins the dark boot: no DSN and
// no graph lane opens no pool, and the boot hands back the api server
// the drain flips.
func TestBootNoPoolsMountedHandsBackServer(t *testing.T) {
	t.Setenv(pgpools.ReadDSNEnv, "")
	t.Setenv(pgpools.AuthWriteDSNEnv, "")
	t.Setenv(pgpools.AdminWriteDSNEnv, "")
	t.Setenv(pgpools.AuditWriteDSNEnv, "")
	b, err := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
	if b.api == nil || b.handler == nil || len(b.pools) != 0 {
		t.Errorf("build() = api %v, handler %v, pools %d; want both set and no pool", b.api, b.handler, len(b.pools))
	}
}
