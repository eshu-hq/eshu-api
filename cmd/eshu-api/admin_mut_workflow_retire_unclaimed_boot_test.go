// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

const (
	retirePath = "/api/v0/admin/workflow-retire-unclaimed"
	retireBody = `{"collector_kind":"git","collector_instance_id":"gone","operator_note":"proof"}`
)

// retireServe sends one shared-key retire POST to path through h.
func retireServe(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// laneHandler boots the lanes over srv with the production registry and
// deps from rt, and returns the served chain.
func laneHandler(t *testing.T, srv *api.Server, rt *adminMutationRuntime, getenv func(string) string) http.Handler {
	t.Helper()
	if err := applyAdminMutationLanes(srv, getenv, adminMutationWirers, rt.deps(), rt.log); err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
}

// passingRuntime is a retire lane runtime over staged cohesive pools
// (#889): the roles getenv configures are staged ready, so the real
// wirer mounts core's real handler.
func passingRuntime(t *testing.T, srv *api.Server, getenv func(string) string) *adminMutationRuntime {
	t.Helper()
	log, _ := bootLog()
	b := &boot{api: srv}
	stageAdminMutationPools(t, b, getenv)
	rt := newAdminMutationRuntime(b, srv, getenv, log)
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt
}

// stageAdminMutationPools stages ready cohesive admin/audit pools on b
// for the DSNs getenv sets; an unset DSN leaves its role unconfigured.
func stageAdminMutationPools(t *testing.T, b *boot, getenv func(string) string) {
	t.Helper()
	if getenv == nil {
		return
	}
	var adminDB, auditDB *sql.DB
	if getenv(pgpools.AdminWriteDSNEnv) != "" {
		adminDB = stagedDB(t, 2)
	}
	if getenv(pgpools.AuditWriteDSNEnv) != "" {
		auditDB = stagedDB(t, 2)
	}
	if adminDB == nil && auditDB == nil {
		return
	}
	stagedBootPG(b, stagedPGWrite(nil, adminDB, auditDB))
}

// stageAdminProbeUnready re-stages rt's cohesive pools with role
// ("writer" or "audit") configured but unready, carrying missing as
// the boot probe verdict.
func stageAdminProbeUnready(t *testing.T, rt *adminMutationRuntime, role, missing string) {
	t.Helper()
	p := &pgPoolsBoot{adminDB: stagedDB(t, 2), adminReady: true, auditDB: stagedDB(t, 2), auditReady: true}
	if role == "audit" {
		p.auditReady, p.auditMiss = false, []string{missing}
	} else {
		p.adminReady, p.adminMiss = false, []string{missing}
	}
	stagedBootPG(rt.b, p)
	rt.audit = nil
}

// stageUnreachableAdminWriter re-stages rt's admin writer pool as
// ready but unreachable (refuseConnect fails every dial), restoring
// the pre-#889 staged posture where a valid body reaches core's
// store and the failed dial answers core's 500. The empty-rows
// staged DB instead answers zero rows, which core reports as a
// business outcome (409/404/400). The audit pool keeps its staged
// posture.
func stageUnreachableAdminWriter(t *testing.T, rt *adminMutationRuntime) {
	t.Helper()
	db := sql.OpenDB(refuseConnect{})
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var auditDB *sql.DB
	auditReady := false
	if p := rt.b.pgPools; p != nil {
		auditDB, auditReady = p.auditDB, p.auditReady
	}
	stagedBootPG(rt.b, &pgPoolsBoot{adminDB: db, adminReady: true, auditDB: auditDB, auditReady: auditReady})
	rt.audit = nil
}

func withFlag(getenv func(string) string, on string) func(string) string {
	if on == "1" || on == "true" {
		return getenv
	}
	return func(string) string { return "" }
}

// TestRetireUnclaimedLaneOffAnswersLocal503 pins the unconfigured posture:
// with no writer DSN no pool opens, and the route answers local 503.
func TestRetireUnclaimedLaneOffAnswersLocal503(t *testing.T) {
	t.Parallel()

	plain := api.NewServer("key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer("key")
	offEnv := withFlag(laneEnv(nil), "")
	rt := passingRuntime(t, srv, offEnv)
	lane := laneHandler(t, srv, rt, offEnv)
	if rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{retirePath, retirePath + "/", "/api/v1/admin/workflow-retire-unclaimed"} {
		want, got := retireServe(plain, path, retireBody), retireServe(lane, path, retireBody)
		if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
		if path != retirePath+"/" && (got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), `"reason":"unconfigured"`)) {
			t.Fatalf("%s OFF = %d %q, want local unconfigured 503", path, got.Code, got.Body.String())
		}
	}
}

// bodiesEqual compares two response bodies, ignoring per-request
// correlation_id values in JSON error envelopes.
func bodiesEqual(a, b string) bool {
	var ma, mb map[string]any
	if json.Unmarshal([]byte(a), &ma) == nil && json.Unmarshal([]byte(b), &mb) == nil {
		delete(ma, "correlation_id")
		delete(mb, "correlation_id")
		return reflect.DeepEqual(ma, mb)
	}
	return a == b
}

// headersEqual compares two header sets, ignoring Date and the per-request
// correlation id, which differ on every response.
func headersEqual(a, b http.Header) bool {
	a, b = a.Clone(), b.Clone()
	for _, h := range []string{"Date", "X-Correlation-Id"} {
		if (a.Get(h) == "") != (b.Get(h) == "") {
			return false
		}
		a.Del(h)
		b.Del(h)
	}
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if strings.Join(v, "\x00") != strings.Join(b.Values(k), "\x00") {
			return false
		}
	}
	return true
}

// TestRetireUnclaimedLaneOnServesCoreHandlerLocally pins the configured ON
// lane: core's own handler runs behind its shared-principal guard with
// zero core calls (a malformed body reaches core's 400, which the guard
// would have answered 503 or 403 without the shared context), and the
// slash twin and a subpath get the library mux's 404.
func TestRetireUnclaimedLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	rt := passingRuntime(t, srv, laneEnv(nil))
	h := laneHandler(t, srv, rt, withFlag(laneEnv(nil), "true"))
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{retirePath, `{not json`, http.StatusBadRequest},
		{"/api/v1/admin/workflow-retire-unclaimed", `{not json`, http.StatusBadRequest},
		{retirePath, `{"collector_kind":"","collector_instance_id":""}`, http.StatusBadRequest},
		{retirePath + "/", retireBody, http.StatusNotFound},
		{retirePath + "/x", retireBody, http.StatusNotFound},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code {
			t.Fatalf("ON %s %q = %d %q, want %d", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code)
		}
	}
	if rec := retireServe(h, retirePath, `{not json`); strings.Contains(rec.Body.String(), "unconfigured") {
		t.Fatalf("configured lane answered the unconfigured 503: %s", rec.Body.String())
	}
	// A non-shared credential never reaches the handler: RequireAuth
	// answers the host 401 first.
	req := httptest.NewRequest(http.MethodPost, retirePath, strings.NewReader(retireBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestRetireUnclaimedLaneOnInjectsSharedPrincipal pins the principal core's
// handler sees, and the deps the mount gets: the lane's own writer pool,
// a non-nil audit appender, and the lane instruments. It swaps the mount
// seam, so it does not run in parallel.
func TestRetireUnclaimedLaneOnInjectsSharedPrincipal(t *testing.T) {
	srv := api.NewServer("key")
	rt := passingRuntime(t, srv, laneEnv(nil))
	var seen queryauth.AuthContext
	var seenOK bool
	var got adminmut.Deps
	prev := mountWorkflowRetireUnclaimed
	mountWorkflowRetireUnclaimed = func(mux *http.ServeMux, deps adminmut.Deps) error {
		got = deps
		mux.HandleFunc("POST "+retirePath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = queryauth.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	}
	t.Cleanup(func() { mountWorkflowRetireUnclaimed = prev })
	h := laneHandler(t, srv, rt, withFlag(laneEnv(nil), "1"))
	if rec := retireServe(h, retirePath, retireBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != queryauth.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(retireOp)
	if got.DB != writer || got.DB == nil || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}

	// A mount error is a missing piece: the lane answers the local 503.
	mountWorkflowRetireUnclaimed = func(*http.ServeMux, adminmut.Deps) error { return errors.New("mount refused") }
	srv2 := api.NewServer("key")
	h2 := laneHandler(t, srv2, passingRuntime(t, srv2, laneEnv(nil)), withFlag(laneEnv(nil), "1"))
	if rec := retireServe(h2, retirePath, retireBody); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("mount error = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestRetireUnclaimedLaneOnUnconfigured pins every missing piece: each
// answers the local 503 with zero core contact, logs the piece, and never
// refuses the boot.
func TestRetireUnclaimedLaneOnUnconfigured(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		env         map[string]string
		probeRole   string
		noAppender  bool
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{"ESHU_API_ADMIN_WRITE_DSN": ""}, wantMissing: "writer pool (ESHU_API_ADMIN_WRITE_DSN)"},
		{name: "writer probe incompatible", probeRole: "writer", wantMissing: "schema probe for the admin_write role: incompatible (missing: test)"},
		{name: "audit probe incompatible", probeRole: "audit", wantMissing: "schema probe for the audit_write role: incompatible (missing: test)"},
		{name: "probe failure", probeRole: "writer", wantMissing: "schema probe for the admin_write role: failed (reason=failed)"},
		{name: "no audit appender", noAppender: true, wantMissing: "governance audit appender"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("key")
			getenv := laneEnv(tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			if tc.probeRole != "" {
				stageAdminProbeUnready(t, rt, tc.probeRole, tc.wantMissing)
			}
			if tc.noAppender {
				rt.newAuditAppender = func(authhttp.GovernanceAuditSummaryReader) authhttp.GovernanceAuditAppender { return nil }
			}
			h := laneHandler(t, srv, rt, withFlag(getenv, "true"))
			rec := retireServe(h, retirePath, retireBody)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
			}
			if !strings.Contains(logs.String(), "admin mutation lane is unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestRetireUnclaimedLaneRollback pins unconfigured behavior after a
// configured boot: clearing the DSN restores local 503.
func TestRetireUnclaimedLaneRollback(t *testing.T) {
	t.Parallel()

	onSrv := api.NewServer("key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, laneEnv(nil)), withFlag(laneEnv(nil), "true"))
	if rec := retireServe(on, retirePath, `{not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("ON = %d, want core's local 400", rec.Code)
	}
	offSrv := api.NewServer("key")
	offEnv := withFlag(laneEnv(nil), "false")
	off := laneHandler(t, offSrv, passingRuntime(t, offSrv, offEnv), offEnv)
	plain := api.NewServer("key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, retirePath, retireBody), retireServe(plain, retirePath, retireBody)
	if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) || got.Code != http.StatusServiceUnavailable {
		t.Fatalf("rollback = %d %q, want %d %q local unconfigured 503", got.Code, got.Body, want.Code, want.Body)
	}
}

// TestRetireUnclaimedLaneBinaryProbeFailsClosed drives the real build():
// with DSNs that point nowhere, the real probe cannot connect, the lane
// stays on the local 503, and core sees nothing.
func TestRetireUnclaimedLaneBinaryProbeFailsClosed(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_WRITE_DSN", strings.Replace(unreachableDSN, "%s", "retire_role", 1))
	t.Setenv("ESHU_API_AUDIT_WRITE_DSN", strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_API_READ_DSN", "")

	handler, err := testHandler(t, newServer("key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	rec := retireServe(handler, retirePath, retireBody)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON with unreachable pools = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestRetireUnclaimedWirerDirectSeams pins the wirer's own guards: absent
// runtime seams and an Audit seam that returns neither an appender nor a
// missing piece are missing pieces, never a mounted lane.
func TestRetireUnclaimedWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireWorkflowRetireUnclaimed(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
		t.Fatalf("no seams = %v %v %v, want one missing piece", h, missing, err)
	}
	deps := adminMutationBootDeps{
		Writer: func(api.AdminMutationOp) (*sql.DB, []string) { return nil, []string{"writer pool"} },
		Audit:  func() (authhttp.GovernanceAuditAppender, []string) { return nil, nil },
		Probe: func(context.Context, string, *sql.DB, []adminmut.Grant) []string {
			t.Error("no writer pool: the writer probe must not run")
			return nil
		},
	}
	h, missing, err := wireWorkflowRetireUnclaimed(deps)
	if err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}
}
