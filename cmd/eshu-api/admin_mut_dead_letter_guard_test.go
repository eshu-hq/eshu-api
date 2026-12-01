// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// deadLetterGuardRig boots the configured ON dead-letter lane with core's
// real mount over a counting writer DB, and returns the served chain, the
// server (so a caller can replace the host injector), and the
// store-contact counter.
func deadLetterGuardRig(t *testing.T) (http.Handler, *api.Server, *atomic.Int64) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "key")
	getenv := deadLetterEnv("true", nil)
	h, err := deadLetterBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest,
		func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
			deps.DB = db
			return coreserve.MountAdminDeadLetter(mux, deps)
		})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return h, srv, &connects
}

// TestDeadLetterLaneMountKeepsCoreGuard pins that the mounted dead-letter
// handler carries core's RequireSharedPrincipal guard. The other ON tests
// inject the shared auth context, so they would pass with an unguarded
// handler; here the host injector adds nothing, and core's own guard must
// answer its 503 (not the lane's unconfigured 503) before any store
// contact. The paired case injects the shared context and shows the same
// counting store is reached, so a zero count is a real signal.
func TestDeadLetterLaneMountKeepsCoreGuard(t *testing.T) {
	t.Parallel()

	h, srv, connects := deadLetterGuardRig(t)
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })
	rec := retireServe(h, deadLetterPath, deadLetterBody)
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

	h2, _, connects2 := deadLetterGuardRig(t)
	retireServe(h2, deadLetterPath, deadLetterBody)
	if connects2.Load() == 0 {
		t.Fatal("shared context never reached the store: the zero-contact assertion proves nothing")
	}
}
