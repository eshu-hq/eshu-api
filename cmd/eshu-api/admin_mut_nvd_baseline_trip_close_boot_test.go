// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// The nvd-baseline-trip-close lane's environment names, as string
// literals: leaf files may not import internal/adminwrite (guarded in
// internal/adminwrite).
const (
	nvdBaselineTripClosePath              = "/api/v0/admin/nvd-baseline-trip/close"
	nvdBaselineTripCloseV1Path            = "/api/v1/admin/nvd-baseline-trip/close"
	nvdBaselineTripCloseFlag              = "ESHU_API_ADMIN_MUTATION_NVD_BASELINE_TRIP_CLOSE_COMPUTE"
	nvdBaselineTripCloseWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_DSN"
	nvdBaselineTripCloseWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_MAX_CONNS"
	nvdBaselineTripCloseAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	nvdBaselineTripCloseAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"
	nvdBaselineTripCloseBody              = `{"baseline_run_id":"nvd-run-live","reason":"six quiet hours confirmed","actor":"oncall-alice"}`
)

// nvdBaselineTripCloseEnv is a writer and audit environment for the
// nvd-baseline-trip-close lane with the flag set to flag. An empty extra
// value deletes the variable. Open never dials, so the unreachable host
// is never contacted.
func nvdBaselineTripCloseEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		nvdBaselineTripCloseFlag:         flag,
		nvdBaselineTripCloseWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "nvd_baseline_trip_close_role", 1),
		nvdBaselineTripCloseAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
	}
	for k, v := range extra {
		if v == "" {
			delete(vars, k)
			continue
		}
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// nvdBaselineTripCloseBootWith boots the lanes over srv with a registry
// holding only the nvd-baseline-trip-close wirer over manifestOf and
// mount, and returns the served chain and the boot error. Nothing
// package-level changes, so callers run in parallel.
func nvdBaselineTripCloseBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf nvdBaselineTripCloseManifestFunc, mount nvdBaselineTripCloseMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationNVDBaselineTripClose: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireNVDBaselineTripCloseWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// nvdBaselineTripCloseWantUnconfigured fails t unless rec is the lane's
// local 503.
func nvdBaselineTripCloseWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestNVDBaselineTripCloseLaneOffAnswersLocal503 pins the dark default:
// with the flag off and both DSNs set, the registered wirer never runs,
// no pool opens, and the POST, its slash twin, and the v1 alias answer
// local 503 matching a server with no lane host step.
func TestNVDBaselineTripCloseLaneOffAnswersLocal503(t *testing.T) {
	t.Parallel()

	plain := api.NewServer("key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer("key")
	getenv := nvdBaselineTripCloseEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{nvdBaselineTripClosePath, nvdBaselineTripClosePath + "/", nvdBaselineTripCloseV1Path} {
		want, got := retireServe(plain, path, nvdBaselineTripCloseBody), retireServe(lane, path, nvdBaselineTripCloseBody)
		if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
		if path != nvdBaselineTripClosePath+"/" && (got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), `"reason":"unconfigured"`)) {
			t.Fatalf("%s OFF = %d %q, want local unconfigured 503", path, got.Code, got.Body.String())
		}
	}
}

// TestNVDBaselineTripCloseLaneOnServesCoreHandlerLocally pins the
// configured ON lane over the production registry: core's own handler
// answers every validation status with zero core calls, the v1 alias is
// the lane, the slash twin and a subpath get the library mux's 404, and
// a non-shared credential gets the host 401.
func TestNVDBaselineTripCloseLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := nvdBaselineTripCloseEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{nvdBaselineTripClosePath, `{not json`, http.StatusBadRequest},
		{nvdBaselineTripCloseV1Path, `{not json`, http.StatusBadRequest},
		{nvdBaselineTripClosePath, `{"reason":"r","actor":"a"}`, http.StatusBadRequest},
		{nvdBaselineTripClosePath, `{"baseline_run_id":"run-1","actor":"a"}`, http.StatusBadRequest},
		{nvdBaselineTripClosePath, `{"baseline_run_id":"run-1","reason":"r"}`, http.StatusBadRequest},
		{nvdBaselineTripClosePath, `{"baseline_run_id":"run-1","reason":"r","actor":"a","extra":true}`, http.StatusBadRequest},
		{nvdBaselineTripClosePath + "/", nvdBaselineTripCloseBody, http.StatusNotFound},
		{nvdBaselineTripClosePath + "/x", nvdBaselineTripCloseBody, http.StatusNotFound},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("ON %s %q = %d %q, want core's %d", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, nvdBaselineTripClosePath, strings.NewReader(nvdBaselineTripCloseBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestNVDBaselineTripCloseLaneOnInjectsSharedPrincipal pins the
// principal core's handler sees, and the deps the mount gets: the lane's
// own writer pool, a non-nil audit appender, and the lane instruments.
func TestNVDBaselineTripCloseLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := nvdBaselineTripCloseEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := nvdBaselineTripCloseBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+nvdBaselineTripClosePath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, nvdBaselineTripClosePath, nvdBaselineTripCloseBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationNVDBaselineTripClose)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestNVDBaselineTripCloseLaneOnUnconfigured pins every missing piece:
// each answers the local 503 with zero core contact, logs the piece, and
// never refuses the boot.
func TestNVDBaselineTripCloseLaneOnUnconfigured(t *testing.T) {
	t.Parallel()

	incompatible := fixedProbe(coreserve.AdminMutationSchemaReport{}, nil)
	compatible := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	auditGrants := coreserve.GovernanceAuditAppendGrants()
	probeFailsFor := func(role string) adminMutationProbeFunc {
		return func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
			if isAudit := reflect.DeepEqual(grants, auditGrants); isAudit == (role == "audit") {
				return incompatible(ctx, db, grants)
			}
			return compatible(ctx, db, grants)
		}
	}
	refused := func(*http.ServeMux, coreserve.AdminMutationDeps) error { return errors.New("mount refused") }
	cases := []struct {
		name        string
		env         map[string]string
		probe       adminMutationProbeFunc
		noAppender  bool
		mount       nvdBaselineTripCloseMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{nvdBaselineTripCloseWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + nvdBaselineTripCloseWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{nvdBaselineTripCloseAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + nvdBaselineTripCloseAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the nvd_baseline_trip_close writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminNVDBaselineTripClose failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("key")
			getenv := nvdBaselineTripCloseEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminNVDBaselineTripClose
			}
			h, err := nvdBaselineTripCloseBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			nvdBaselineTripCloseWantUnconfigured(t, retireServe(h, nvdBaselineTripClosePath, nvdBaselineTripCloseBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestNVDBaselineTripCloseLaneCrossWiredMountFails pins that the
// production wirer mounted under another operation's mount leaves the
// route unanswered: the mount succeeds on the wrong pattern, so the
// lane's route 404s from the library mux.
func TestNVDBaselineTripCloseLaneCrossWiredMountFails(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := nvdBaselineTripCloseEnv("true", nil)
	h, err := nvdBaselineTripCloseBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminSkip)
	if err != nil {
		t.Fatalf("boot error = %v, want nil", err)
	}
	if rec := retireServe(h, nvdBaselineTripClosePath, nvdBaselineTripCloseBody); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-wired POST = %d %q, want the library mux 404", rec.Code, rec.Body.String())
	}
}

// TestNVDBaselineTripCloseLaneRollback pins OFF rollback after an ON
// boot: the same environment with the flag cleared serves the fail-closed
// local 503 again and opens no pool.
func TestNVDBaselineTripCloseLaneRollback(t *testing.T) {
	t.Parallel()

	onEnv := nvdBaselineTripCloseEnv("true", nil)
	onSrv := api.NewServer("key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, nvdBaselineTripClosePath, `{not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("ON = %d, want core's local 400", rec.Code)
	}
	offEnv := nvdBaselineTripCloseEnv("false", nil)
	offSrv := api.NewServer("key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer("key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, nvdBaselineTripClosePath, nvdBaselineTripCloseBody), retireServe(plain, nvdBaselineTripClosePath, nvdBaselineTripCloseBody)
	if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) || got.Code != http.StatusServiceUnavailable {
		t.Fatalf("rollback = %d %q, want %d %q local unconfigured 503", got.Code, got.Body, want.Code, want.Body)
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestNVDBaselineTripCloseLaneBinaryProbeFailsClosed drives the real
// build(): with the flag on and DSNs that point nowhere, the real probe
// cannot connect, the lane stays on the local 503, and core sees nothing.
func TestNVDBaselineTripCloseLaneBinaryProbeFailsClosed(t *testing.T) {
	t.Setenv(nvdBaselineTripCloseFlag, "true")
	t.Setenv(retireFlag, "")
	t.Setenv(nvdBaselineTripCloseWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "nvd_baseline_trip_close_role", 1))
	t.Setenv(nvdBaselineTripCloseAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer("key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	nvdBaselineTripCloseWantUnconfigured(t, retireServe(handler, nvdBaselineTripClosePath, nvdBaselineTripCloseBody))
}

// TestNVDBaselineTripCloseLaneWirerDirectSeams pins the wirer's own
// guards: absent runtime seams and an Audit seam that returns neither an
// appender nor a missing piece are missing pieces, and an absent
// Instruments seam still mounts (emission off).
func TestNVDBaselineTripCloseLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireNVDBaselineTripClose(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
		t.Fatalf("no seams = %v %v %v, want one missing piece", h, missing, err)
	}
	deps := adminMutationBootDeps{
		Writer: func(api.AdminMutationOp) (*sql.DB, []string) { return nil, []string{"writer pool"} },
		Audit:  func() (coreserve.GovernanceAuditAppender, []string) { return nil, nil },
		Probe: func(context.Context, string, *sql.DB, []coreserve.AdminMutationGrant) []string {
			t.Error("no writer pool: the writer probe must not run")
			return nil
		},
	}
	if h, missing, err := wireNVDBaselineTripClose(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := nvdBaselineTripCloseEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationNVDBaselineTripClose}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	if h, missing, err := wireNVDBaselineTripClose(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
}
