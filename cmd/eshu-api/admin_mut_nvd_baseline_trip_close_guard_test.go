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

// nvdBaselineTripCloseGuardRig boots the configured ON
// nvd-baseline-trip-close lane with core's real mount over a counting
// writer DB, and returns the served chain, the server (so a caller can
// replace the host injector), and the store-contact counter.
func nvdBaselineTripCloseGuardRig(t *testing.T) (http.Handler, *api.Server, *atomic.Int64) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	srv := api.NewServer("key")
	getenv := nvdBaselineTripCloseEnv("true", nil)
	h, err := nvdBaselineTripCloseBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest,
		func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
			deps.DB = db
			return coreserve.MountAdminNVDBaselineTripClose(mux, deps)
		})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return h, srv, &connects
}

// TestNVDBaselineTripCloseLaneMountKeepsCoreGuard pins that the mounted
// nvd-baseline-trip-close handler carries core's RequireSharedPrincipal
// guard. Without the shared auth context, core's own guard answers its
// 503 (not the lane's unconfigured 503) before any store contact. Paired
// with the shared auth context, validation precedes the store (400 with
// zero contacts) and a valid request reaches the counting store.
func TestNVDBaselineTripCloseLaneMountKeepsCoreGuard(t *testing.T) {
	t.Parallel()

	h, srv, connects := nvdBaselineTripCloseGuardRig(t)
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })
	rec := retireServe(h, nvdBaselineTripClosePath, nvdBaselineTripCloseBody)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "admin mutation authorization context is not configured") {
		t.Fatalf("no shared context POST = %d %q, want core's guard 503", rec.Code, body)
	}
	if strings.Contains(body, `"reason":"unconfigured"`) {
		t.Fatalf("answered the lane's unconfigured 503, not core's guard: %s", body)
	}
	if n := connects.Load(); n != 0 {
		t.Fatalf("store contacts = %d behind the guard, want 0", n)
	}

	h2, _, connects2 := nvdBaselineTripCloseGuardRig(t)
	rec2 := retireServe(h2, nvdBaselineTripClosePath, `{not json`)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("shared context validation = %d %q, want core's 400", rec2.Code, rec2.Body.String())
	}
	if connects2.Load() != 0 {
		t.Fatalf("validation contacted the store %d times, want 0: the 400 must precede the store", connects2.Load())
	}

	h3, _, connects3 := nvdBaselineTripCloseGuardRig(t)
	retireServe(h3, nvdBaselineTripClosePath, nvdBaselineTripCloseBody)
	if connects3.Load() == 0 {
		t.Fatal("shared context with valid body never reached the store: the zero-contact assertion proves nothing")
	}

	bare := http.NewServeMux()
	if err := coreserve.MountAdminNVDBaselineTripClose(bare, coreserve.AdminMutationDeps{}); err != nil {
		t.Fatalf("bare mount = %v, want core's POST mount", err)
	}
	putRec := httptest.NewRecorder()
	bare.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, nvdBaselineTripClosePath, nil))
	if putRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT on the mount = %d %q, want 405", putRec.Code, putRec.Body.String())
	}
}

// TestNVDBaselineTripCloseLaneRegistryMissRefusesBoot pins the only boot
// refusal: a pinned coreserve whose registry lists no
// nvd-baseline-trip-close manifest. The error names the operation and
// its flag.
func TestNVDBaselineTripCloseLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := nvdBaselineTripCloseEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := nvdBaselineTripCloseBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminNVDBaselineTripClose)
	if err == nil || !strings.Contains(err.Error(), "nvd-baseline-trip-close manifest") || !strings.Contains(err.Error(), nvdBaselineTripCloseFlag) {
		t.Fatalf("registry miss = %v, want a boot refusal naming the manifest and %s", err, nvdBaselineTripCloseFlag)
	}
}

// TestNVDBaselineTripCloseLaneOperationNamesAgree pins the op identity
// core's registry, the host table, and the writer families share, plus
// the measured shape of the row this lane mounts: one POST route with
// audits and 3 grant rows totaling 19 units (coreserve v0.9.26,
// eshu#11135/#13131), with zero INSERT grants, zero DELETE grants, and
// no replay-ledger or governance-audit row in the writer manifest.
func TestNVDBaselineTripCloseLaneOperationNamesAgree(t *testing.T) {
	t.Parallel()

	if string(api.AdminMutationNVDBaselineTripClose) != string(coreserve.AdminMutationNVDBaselineTripClose) {
		t.Fatalf("api op %q != coreserve op %q", api.AdminMutationNVDBaselineTripClose, coreserve.AdminMutationNVDBaselineTripClose)
	}
	manifest, ok := adminMutationManifest(coreserve.AdminMutationNVDBaselineTripClose)
	if !ok {
		t.Fatal("coreserve lists no nvd_baseline_trip_close operation")
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/nvd-baseline-trip/close" || !manifest.Audits {
		t.Fatalf("nvd_baseline_trip_close manifest route = %s %s audits=%v", manifest.Method, manifest.Path, manifest.Audits)
	}
	if len(manifest.Grants) != 3 {
		t.Fatalf("nvd_baseline_trip_close manifest has %d grant rows, want 3", len(manifest.Grants))
	}
	units := 0
	for _, g := range manifest.Grants {
		if g.Privilege == coreserve.AdminMutationPrivilegeInsert || g.Privilege == coreserve.AdminMutationPrivilegeDelete {
			t.Fatalf("manifest carries forbidden %s grant on %q, want zero INSERT/DELETE grants", g.Privilege, g.Table)
		}
		for _, forbidden := range []string{"admin_replay_requests", "governance_audit_events"} {
			if g.Table == forbidden {
				t.Fatalf("manifest names forbidden table %q", forbidden)
			}
		}
		if len(g.Columns) == 0 {
			units++
		} else {
			units += len(g.Columns)
		}
	}
	if units != 19 {
		t.Fatalf("nvd_baseline_trip_close manifest has %d units, want 19 (1 schema USAGE + 9 SELECT + 9 UPDATE)", units)
	}
	if adminMutationWirers[api.AdminMutationNVDBaselineTripClose] == nil {
		t.Fatal("nvd_baseline_trip_close has no registered wirer")
	}
}
