// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	retirePath = "/api/v0/admin/workflow-retire-unclaimed"
	retireFlag = "ESHU_API_ADMIN_MUTATION_WORKFLOW_RETIRE_UNCLAIMED_COMPUTE"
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

// passingRuntime is a retire lane runtime whose probes pass, so the real
// wirer mounts core's real handler over lazily opened pools.
func passingRuntime(t *testing.T, srv *api.Server, getenv func(string) string) *adminMutationRuntime {
	t.Helper()
	log, _ := bootLog()
	b := &boot{api: srv}
	rt := newAdminMutationRuntime(b, srv, getenv, log)
	rt.probe = fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt
}

func withFlag(getenv func(string) string, on string) func(string) string {
	return func(k string) string {
		if k == retireFlag {
			return on
		}
		return getenv(k)
	}
}

// TestRetireUnclaimedLaneOffForwardsByteForByte pins the dark default: with
// the flag off the registered wirer never runs, no pool opens, and the
// route answers exactly what a server with no lane host step answers.
func TestRetireUnclaimedLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "retire")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"retired":3,"echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, srv, laneEnv(nil))
	lane := laneHandler(t, srv, rt, withFlag(laneEnv(nil), ""))
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{retirePath, retirePath + "/", "/api/v1/admin/workflow-retire-unclaimed"} {
		want, got := retireServe(plain, path, retireBody), retireServe(lane, path, retireBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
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

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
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
	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, srv, laneEnv(nil))
	var seen coreserve.AuthContext
	var seenOK bool
	var got coreserve.AdminMutationDeps
	prev := mountWorkflowRetireUnclaimed
	mountWorkflowRetireUnclaimed = func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+retirePath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	}
	t.Cleanup(func() { mountWorkflowRetireUnclaimed = prev })
	h := laneHandler(t, srv, rt, withFlag(laneEnv(nil), "1"))
	if rec := retireServe(h, retirePath, retireBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(retireOp)
	if got.DB != writer || got.DB == nil || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}

	// A mount error is a missing piece: the lane answers the local 503.
	mountWorkflowRetireUnclaimed = func(*http.ServeMux, coreserve.AdminMutationDeps) error { return errors.New("mount refused") }
	srv2 := api.NewServer(core.URL, "key")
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

	incompatible := fixedProbe(coreserve.AdminMutationSchemaReport{}, nil)
	compatible := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	probeFailsFor := func(role string) adminMutationProbeFunc {
		return func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
			if len(grants) == len(coreserve.GovernanceAuditAppendGrants()) && role == "audit" {
				return incompatible(ctx, db, grants)
			}
			if len(grants) != len(coreserve.GovernanceAuditAppendGrants()) && role == "writer" {
				return incompatible(ctx, db, grants)
			}
			return compatible(ctx, db, grants)
		}
	}
	cases := []struct {
		name        string
		env         map[string]string
		probe       adminMutationProbeFunc
		noAppender  bool
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{"ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN": ""}, probe: compatible, wantMissing: "writer pool (ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN)"},
		{name: "audit dsn absent", env: map[string]string{"ESHU_API_ADMIN_WRITE_AUDIT_DSN": ""}, probe: compatible, wantMissing: "audit pool (ESHU_API_ADMIN_WRITE_AUDIT_DSN)"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the workflow_retire_unclaimed writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := laneEnv(tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			h := laneHandler(t, srv, rt, withFlag(getenv, "true"))
			rec := retireServe(h, retirePath, retireBody)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
			}
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestRetireUnclaimedLaneRollback pins OFF rollback after an ON boot: the
// same environment with the flag cleared serves today's forward again.
func TestRetireUnclaimedLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"retired":1}`)
	}))
	defer core.Close()
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, laneEnv(nil)), withFlag(laneEnv(nil), "true"))
	if rec := retireServe(on, retirePath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offSrv := api.NewServer(core.URL, "key")
	off := laneHandler(t, offSrv, passingRuntime(t, offSrv, laneEnv(nil)), withFlag(laneEnv(nil), "false"))
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, retirePath, retireBody), retireServe(plain, retirePath, retireBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
}

// TestRetireUnclaimedLaneBinaryProbeFailsClosed drives the real build():
// with the flag on and DSNs that point nowhere, the real probe cannot
// connect, the lane stays on the local 503, and core sees nothing.
func TestRetireUnclaimedLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(retireFlag, "true")
	t.Setenv("ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN", strings.Replace(unreachableDSN, "%s", "retire_role", 1))
	t.Setenv("ESHU_API_ADMIN_WRITE_AUDIT_DSN", strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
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
		Audit:  func() (coreserve.GovernanceAuditAppender, []string) { return nil, nil },
		Probe: func(context.Context, string, *sql.DB, []coreserve.AdminMutationGrant) []string {
			t.Error("no writer pool: the writer probe must not run")
			return nil
		},
	}
	h, missing, err := wireWorkflowRetireUnclaimed(deps)
	if err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}
}
