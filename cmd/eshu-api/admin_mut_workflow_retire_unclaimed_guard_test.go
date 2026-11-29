// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// countingConnector counts every attempt to reach the store and fails it,
// so a request that touches the writer pool is observable and harmless.
type countingConnector struct{ connects *atomic.Int64 }

func (c countingConnector) Connect(context.Context) (driver.Conn, error) {
	c.connects.Add(1)
	return nil, errors.New("counting connector: no store")
}

func (c countingConnector) Driver() driver.Driver { return nil }

// guardProofRig boots the configured ON lane with core's real mount over a
// counting writer DB, and returns the served chain and the store-contact
// counter. The mount seam is swapped, so callers do not run in parallel.
func guardProofRig(t *testing.T, mount func(*http.ServeMux, coreserve.AdminMutationDeps) error) (*api.Server, *adminMutationRuntime, *atomic.Int64) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	prev := mountWorkflowRetireUnclaimed
	mountWorkflowRetireUnclaimed = func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		deps.DB = db
		return mount(mux, deps)
	}
	t.Cleanup(func() { mountWorkflowRetireUnclaimed = prev })
	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "key")
	return srv, passingRuntime(t, srv, laneEnv(nil)), &connects
}

// TestRetireUnclaimedLaneMountKeepsCoreGuard pins that the mounted handler
// carries core's RequireSharedPrincipal guard. The other ON tests inject
// the shared auth context, so they would pass with an unguarded handler;
// here the host injector adds nothing, and core's own guard must answer its
// 503 (not the lane's unconfigured 503) before any store contact. The
// paired case injects the shared context and shows the same counting store
// is reached, so a zero count is a real signal.
func TestRetireUnclaimedLaneMountKeepsCoreGuard(t *testing.T) {
	srv, rt, connects := guardProofRig(t, coreserve.MountAdminWorkflowRetireUnclaimed)
	h := laneHandler(t, srv, rt, withFlag(laneEnv(nil), "true"))
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })

	rec := retireServe(h, retirePath, retireBody)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "admin mutation authorization context is not configured") {
		t.Fatalf("no shared context = %d %q, want core's guard 503", rec.Code, body)
	}
	if strings.Contains(body, `"reason":"unconfigured"`) {
		t.Fatalf("answered the lane's unconfigured 503, not core's guard: %s", body)
	}
	if n := connects.Load(); n != 0 {
		t.Fatalf("store contacts = %d behind the guard, want 0", n)
	}

	// Positive pair: with the shared context the request passes the guard
	// and reaches the store.
	srv2, rt2, connects2 := guardProofRig(t, coreserve.MountAdminWorkflowRetireUnclaimed)
	h2 := laneHandler(t, srv2, rt2, withFlag(laneEnv(nil), "true"))
	retireServe(h2, retirePath, retireBody)
	if connects2.Load() == 0 {
		t.Fatal("shared context never reached the store: the zero-contact assertion proves nothing")
	}
}
