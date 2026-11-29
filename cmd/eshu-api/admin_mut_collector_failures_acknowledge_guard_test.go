// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// ackGuardRig boots the configured ON acknowledge lane with core's real
// mount over a counting writer DB and a recording audit appender, and
// returns the served chain, the store-contact counter and the recorder.
// The mount seam is swapped, so callers do not run in parallel.
func ackGuardRig(t *testing.T) (*api.Server, http.Handler, *atomic.Int64, *ackAuditRecorder) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	prev := mountCollectorFailuresAcknowledge
	mountCollectorFailuresAcknowledge = func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		deps.DB = db
		return coreserve.MountAdminCollectorFailuresAcknowledge(mux, deps)
	}
	t.Cleanup(func() { mountCollectorFailuresAcknowledge = prev })
	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "key")
	rt, audit, _ := ackRecordingRuntime(t, srv, ackLaneEnv(nil))
	return srv, laneHandler(t, srv, rt, ackWithFlag(ackLaneEnv(nil), "true")), &connects, audit
}

// TestCollectorFailuresAcknowledgeLaneMountKeepsCoreGuard pins that the
// mounted handler carries core's RequireSharedPrincipal guard. The other
// ON tests inject the shared auth context, so they would pass with an
// unguarded handler; here the host injector adds nothing, and core's own
// guard must answer its 503 (not the lane's unconfigured 503) before any
// store contact or audit event. The paired case injects the shared
// context and shows the same counting store is reached and the store
// fault is audited, so the zero counts are a real signal.
func TestCollectorFailuresAcknowledgeLaneMountKeepsCoreGuard(t *testing.T) {
	srv, h, connects, audit := ackGuardRig(t)
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })

	rec := ackServe(h, ackPath, ackBody)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "admin mutation authorization context is not configured") {
		t.Fatalf("no shared context = %d %q, want core's guard 503", rec.Code, body)
	}
	if strings.Contains(body, `"reason":"unconfigured"`) {
		t.Fatalf("answered the lane's unconfigured 503, not core's guard: %s", body)
	}
	if n, events := connects.Load(), audit.got(); n != 0 || len(events) != 0 {
		t.Fatalf("behind the guard: store contacts = %d, audit events = %v; want none", n, events)
	}

	// Positive pair: with the shared context the request passes the guard,
	// reaches the store, and core audits the store fault.
	_, h2, connects2, audit2 := ackGuardRig(t)
	rec2 := ackServe(h2, ackPath, ackBody)
	if connects2.Load() == 0 {
		t.Fatal("shared context never reached the store: the zero-contact assertion proves nothing")
	}
	if rec2.Code != http.StatusInternalServerError || !slices.Equal(audit2.got(), []string{"ack_failed"}) {
		t.Fatalf("shared context over a failing store = %d %q audit %v, want core's 500 and ack_failed", rec2.Code, rec2.Body.String(), audit2.got())
	}
}
