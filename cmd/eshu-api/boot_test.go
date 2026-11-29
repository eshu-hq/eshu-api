// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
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
	for _, name := range []string{"admin_read", "auth_read", "graph_read"} {
		b.opened(name, func(context.Context) { order = append(order, name) })
	}
	closePools(b.pools, poolCloseTimeout, nil)
	if got := strings.Join(order, ","); got != "graph_read,auth_read,admin_read" {
		t.Errorf("close order = %s, want graph_read,auth_read,admin_read", got)
	}
}

// closeCountPool is an admin reader pool that only counts its closes.
type closeCountPool struct{ closes atomic.Int32 }

func (*closeCountPool) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("closeCountPool: no query expected")
}

func (p *closeCountPool) Close() { p.closes.Add(1) }

// TestBootFailureClosesOpenedPool pins the boot unwind: when a step
// after the admin reader pool opened refuses the boot, build returns
// the error and the already-opened pool has been closed exactly once,
// so a failed boot leaks no pool.
func TestBootFailureClosesOpenedPool(t *testing.T) {
	cases := map[string]func(t *testing.T){
		// The auth reader pool fails to open (nothing listens on port 1).
		"auth store open fails": func(t *testing.T) {
			t.Setenv("ESHU_API_AUTH_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
			t.Setenv("ESHU_API_AUTH_COMPUTE", "")
		},
		// The auth compute lane refuses a bogus bootstrap mode.
		"auth compute refuses": func(t *testing.T) {
			t.Setenv("ESHU_API_AUTH_READ_DSN", "")
			t.Setenv("ESHU_API_AUTH_COMPUTE", "1")
			t.Setenv(api.BootstrapModeEnvVar, "bogus")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ESHU_API_ADMIN_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
			t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
			setup(t)
			pool := &closeCountPool{}
			srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
			srv.openAdminRead = func(context.Context, adminread.Config) (*adminread.Store, error) {
				return adminread.NewStoreFromPool(pool), nil
			}
			if b, err := srv.build(); err == nil {
				t.Fatalf("build() = %v, want a boot refusal", b)
			}
			if got := pool.closes.Load(); got != 1 {
				t.Errorf("admin reader pool closed %d times after the failed boot, want 1", got)
			}
		})
	}
}

// TestBootNoPoolsMountedHandsBackServer pins the dark boot: no DSN and
// no graph lane opens no pool, and the boot hands back the api server
// the drain flips.
func TestBootNoPoolsMountedHandsBackServer(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
	if b.api == nil || b.handler == nil || len(b.pools) != 0 {
		t.Errorf("build() = api %v, handler %v, pools %d; want both set and no pool", b.api, b.handler, len(b.pools))
	}
}
