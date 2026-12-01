// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// recoverGenerationsGuardRig boots the configured ON recover-generations
// lane with core's real mount over a counting writer DB, and returns the
// served chain, the server (so a caller can replace the host injector),
// and the store-contact counter.
func recoverGenerationsGuardRig(t *testing.T) (http.Handler, *api.Server, *atomic.Int64) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "key")
	getenv := recoverGenerationsEnv("true", nil)
	h, err := recoverGenerationsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest,
		func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
			deps.DB = db
			return coreserve.MountAdminRecoverGenerations(mux, deps)
		})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return h, srv, &connects
}

// TestRecoverGenerationsLaneMountKeepsCoreGuard pins that the mounted
// recover-generations handler carries core's RequireSharedPrincipal guard.
// The other ON tests inject the shared auth context, so they would pass
// with an unguarded handler; here the host injector adds nothing, and
// core's own guard must answer its 503 (not the lane's unconfigured 503)
// before any store contact. The paired case injects the shared context
// and shows the same counting store is reached, so a zero count is a real
// signal. A non-shared credential never reaches the lane: the host answers
// 401 first.
func TestRecoverGenerationsLaneMountKeepsCoreGuard(t *testing.T) {
	t.Parallel()

	h, srv, connects := recoverGenerationsGuardRig(t)
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })
	rec := retireServe(h, recoverGenerationsPath, recoverGenerationsBody)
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

	h2, _, connects2 := recoverGenerationsGuardRig(t)
	retireServe(h2, recoverGenerationsPath, recoverGenerationsBody)
	if connects2.Load() == 0 {
		t.Fatal("shared context never reached the store: the zero-contact assertion proves nothing")
	}

	wrong := httptest.NewRequest(http.MethodPost, recoverGenerationsPath, strings.NewReader(recoverGenerationsBody))
	wrong.Header.Set("Authorization", "Bearer wrong")
	wrongRec := httptest.NewRecorder()
	h2.ServeHTTP(wrongRec, wrong)
	if wrongRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401 before the lane", wrongRec.Code)
	}
}
