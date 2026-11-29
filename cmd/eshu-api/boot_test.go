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
)

// testHandler boots srv the way run does and returns the handler chain,
// closing every pool the boot opened when the test ends.
func testHandler(t *testing.T, srv *server) (http.Handler, error) {
	t.Helper()
	b, err := srv.build()
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { closePools(b.pools, poolCloseTimeout, srv.log) })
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
