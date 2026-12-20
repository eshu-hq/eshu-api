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

// scopeRetirementsGuardRig boots the configured ON scope-retirements
// lane with core's real mount over a counting writer DB, and returns
// the served chain, the server (so a caller can replace the host
// injector), and the store-contact counter.
func scopeRetirementsGuardRig(t *testing.T) (http.Handler, *api.Server, *atomic.Int64) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	srv := api.NewServer("key")
	getenv := scopeRetirementsEnv("true", nil)
	version := func(context.Context, *sql.DB) (int, error) { return 180007, nil }
	h, err := scopeRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest,
		func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
			deps.DB = db
			return coreserve.MountAdminScopeRetirements(mux, deps)
		}, version)
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return h, srv, &connects
}

// TestScopeRetirementsLaneMountKeepsCoreGuard pins that the mounted
// scope-retirements handler carries core's RequireSharedPrincipal
// guard on BOTH routes. The other ON tests inject the shared auth
// context, so they would pass with an unguarded handler; here the host
// injector adds nothing, and core's own guard must answer its 503 (not
// the lane's unconfigured 503) before any store contact. The paired
// case injects the shared context and shows validation still precedes
// the store, so a zero count is a real signal.
func TestScopeRetirementsLaneMountKeepsCoreGuard(t *testing.T) {
	t.Parallel()

	h, srv, connects := scopeRetirementsGuardRig(t)
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })
	rec := retireServe(h, scopeRetirementsPath, scopeRetirementsBody)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "admin mutation authorization context is not configured") {
		t.Fatalf("no shared context POST = %d %q, want core's guard 503", rec.Code, body)
	}
	if strings.Contains(body, `"reason":"unconfigured"`) {
		t.Fatalf("answered the lane's unconfigured 503, not core's guard: %s", body)
	}
	rec = scopeRetirementsServeStatus(h, scopeRetirementsStatusPath)
	body = rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "admin mutation authorization context is not configured") {
		t.Fatalf("no shared context GET = %d %q, want core's guard 503", rec.Code, body)
	}
	if n := connects.Load(); n != 0 {
		t.Fatalf("store contacts = %d behind the guard, want 0", n)
	}

	h2, _, connects2 := scopeRetirementsGuardRig(t)
	rec2 := retireServe(h2, scopeRetirementsPath, `{not json`)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("shared context validation = %d %q, want core's 400", rec2.Code, rec2.Body.String())
	}
	if connects2.Load() != 0 {
		t.Fatalf("validation contacted the store %d times, want 0: the 400 must precede the store", connects2.Load())
	}
	bare := http.NewServeMux()
	if err := coreserve.MountAdminScopeRetirements(bare, coreserve.AdminMutationDeps{}); err != nil {
		t.Fatalf("bare mount = %v, want core's POST+GET mount", err)
	}
	putRec := httptest.NewRecorder()
	bare.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, scopeRetirementsPath, nil))
	if putRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT on the mount = %d %q, want 405", putRec.Code, putRec.Body.String())
	}
}

// TestScopeRetirementsLaneRegistryMissRefusesBoot pins the only boot
// refusal: a pinned coreserve whose registry lists no
// scope-retirements manifest. The error names the operation and its
// flag.
func TestScopeRetirementsLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := scopeRetirementsEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := scopeRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminScopeRetirements, scopeRetirementsServerVersion)
	if err == nil || !strings.Contains(err.Error(), "scope-retirements manifest") || !strings.Contains(err.Error(), scopeRetirementsFlag) {
		t.Fatalf("registry miss = %v, want a boot refusal naming the manifest and %s", err, scopeRetirementsFlag)
	}
}

// TestScopeRetirementsLaneOperationNamesAgree pins the op identity
// core's registry, the host table, and the writer families share, plus
// the measured shape of the row this lane mounts: one POST route with
// audits and 17 grants (coreserve v0.9.24, eshu#13073), with no
// replay-ledger or governance-audit row in the writer manifest.
func TestScopeRetirementsLaneOperationNamesAgree(t *testing.T) {
	t.Parallel()

	if string(api.AdminMutationScopeRetirements) != string(coreserve.AdminMutationScopeRetirements) {
		t.Fatalf("api op %q != coreserve op %q", api.AdminMutationScopeRetirements, coreserve.AdminMutationScopeRetirements)
	}
	manifest, ok := adminMutationManifest(coreserve.AdminMutationScopeRetirements)
	if !ok {
		t.Fatal("coreserve lists no scope_retirements operation")
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/scope-retirements" || !manifest.Audits {
		t.Fatalf("scope retirements manifest route = %s %s audits=%v", manifest.Method, manifest.Path, manifest.Audits)
	}
	if len(manifest.Grants) != 17 {
		t.Fatalf("scope retirements manifest has %d grants, want 17", len(manifest.Grants))
	}
	for _, g := range manifest.Grants {
		if g.Privilege == coreserve.AdminMutationPrivilegeDelete {
			t.Fatalf("manifest carries a DELETE grant on %q, want zero DELETE grants: Postgres purge runs in the reducer runner", g.Table)
		}
		for _, forbidden := range []string{"admin_replay_requests", "governance_audit_events"} {
			if g.Table == forbidden {
				t.Fatalf("manifest names forbidden table %q", forbidden)
			}
		}
	}
	if adminMutationWirers[api.AdminMutationScopeRetirements] == nil {
		t.Fatal("scope_retirements has no registered wirer (eshu-hq/eshu-api#878 owns it)")
	}
}
