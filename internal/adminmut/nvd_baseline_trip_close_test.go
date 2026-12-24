// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
)

const nvdBaselineTripCloseRoute = "/api/v0/admin/nvd-baseline-trip/close"

func TestMountNVDBaselineTripCloseRejectsNilMux(t *testing.T) {
	t.Parallel()
	if err := adminmut.MountNVDBaselineTripClose(nil, adminmut.Deps{}); err == nil {
		t.Fatal("MountNVDBaselineTripClose(nil, ...) returned nil error")
	}
}

func TestMountNVDBaselineTripCloseGuardAndNilStore(t *testing.T) {
	t.Parallel()
	requireGuardAndNilStore(t, adminmut.MountNVDBaselineTripClose, nvdBaselineTripCloseRoute,
		`{"baseline_run_id":"run-1","reason":"six quiet hours confirmed","actor":"oncall-alice"}`, nilStoreDetail)
}

func TestMountNVDBaselineTripCloseChecksStoreBeforeBody(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	if err := adminmut.MountNVDBaselineTripClose(mux, adminmut.Deps{}); err != nil {
		t.Fatalf("mount: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, nvdBaselineTripCloseRoute, strings.NewReader(`{"baseline_run_id":`))
	req = req.WithContext(authhttp.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), nilStoreDetail) {
		t.Fatalf("status = %d (%s), want 503 %q", rec.Code, rec.Body.String(), nilStoreDetail)
	}
}

func TestNVDBaselineTripCloseManifestHoldsNoInsertsDeletesOrLedger(t *testing.T) {
	t.Parallel()
	const latchTable = "vulnerability_nvd_baseline_trip_latches"
	for _, g := range operationGrants(t, adminmut.NVDBaselineTripClose) {
		switch g.Privilege {
		case adminmut.PrivilegeInsert:
			t.Fatalf("nvd_baseline_trip_close must hold no INSERT grants (Close only updates an existing open latch): %+v", g)
		case adminmut.PrivilegeDelete:
			t.Fatalf("nvd_baseline_trip_close must hold no DELETE grants: %+v", g)
		}
		if g.Table == replayLedgerTable {
			t.Fatalf("nvd_baseline_trip_close grants %s on %s; Close uses revision CAS instead of the replay ledger", g.Privilege, replayLedgerTable)
		}
		if g.Kind == adminmut.ObjectTable && g.Table != latchTable {
			t.Fatalf("nvd_baseline_trip_close grants %s on %s; expected only %s", g.Privilege, g.Table, latchTable)
		}
		if g.Privilege == adminmut.PrivilegeSelect && slices.Contains(g.Columns, "updated_at") {
			t.Fatalf("nvd_baseline_trip_close selects updated_at unnecessarily: %v", g.Columns)
		}
		if g.Privilege == adminmut.PrivilegeUpdate && slices.Contains(g.Columns, "baseline_run_id") {
			t.Fatalf("nvd_baseline_trip_close updates primary key baseline_run_id unnecessarily: %v", g.Columns)
		}
	}
}
