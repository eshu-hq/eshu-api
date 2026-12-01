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
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// The skip lane's environment names, as string literals: leaf files may
// not import internal/adminwrite (guarded in internal/adminwrite).
const (
	skipPath              = "/api/v0/admin/skip"
	skipV1Path            = "/api/v1/admin/skip"
	skipFlag              = "ESHU_API_ADMIN_MUTATION_SKIP_COMPUTE"
	skipWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_SKIP_DSN"
	skipWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_SKIP_MAX_CONNS"
	skipAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	skipAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"
	skipBody              = `{"repository_id":"proof-scope","operator_note":"proof"}`
)

// skipEnv is a writer and audit environment for the skip lane with the
// flag set to flag. An empty extra value deletes the variable. Open never
// dials, so the unreachable host is never contacted.
func skipEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		skipFlag:         flag,
		skipWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "skip_role", 1),
		skipAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// skipBootWith boots the lanes over srv with a registry holding only the
// skip wirer over manifestOf and mount, and returns the served chain and
// the boot error. Nothing package-level changes, so callers run in parallel.
func skipBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf skipManifestFunc, mount skipMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationSkip: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireSkipWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// skipWantUnconfigured fails t unless rec is the lane's local 503.
func skipWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// skipServeWithKey sends one shared-key skip POST with extra headers
// through h.
func skipServeWithKey(h http.Handler, path, body string, headers map[string][]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	for k, vs := range headers {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestSkipLaneOffForwardsByteForByte pins the dark default: with the
// flag off and both DSNs set, the registered wirer never runs, no pool
// opens, and the route, its slash twin, and the v1 alias answer exactly
// what a server with no lane host step answers.
func TestSkipLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "skip")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"skipped","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := skipEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{skipPath, skipPath + "/", skipV1Path} {
		want, got := retireServe(plain, path, skipBody), retireServe(lane, path, skipBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestSkipLaneOnServesCoreHandlerLocally pins the configured ON lane over
// the production registry: core's own handler answers every validation
// status with zero core calls (each would be the guard's 503 or 403
// without the shared context), the v1 alias is the lane, the slash twin
// and a subpath get the library mux's 404, and a non-shared credential
// gets the host 401.
func TestSkipLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := skipEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{skipPath, `{not json`, http.StatusBadRequest},
		{skipV1Path, `{not json`, http.StatusBadRequest},
		{skipPath, `{"operator_note":"proof"}`, http.StatusBadRequest},
		{skipPath, `{"repository_id":""}`, http.StatusBadRequest},
		{skipPath, `{"repository_id":"  ","operator_note":"proof"}`, http.StatusBadRequest},
		{skipPath + "/", skipBody, http.StatusNotFound},
		{skipPath + "/x", skipBody, http.StatusNotFound},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("ON %s %q = %d %q, want core's %d", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code)
		}
	}
	// The optional Idempotency-Key is header-only: a present-but-invalid
	// header is a 400 with a deny event, never a silent keyless fall
	// back, and two values are invalid too.
	for name, headers := range map[string]map[string][]string{
		"blank":    {"Idempotency-Key": {""}},
		"space":    {"Idempotency-Key": {"two words"}},
		"repeated": {"Idempotency-Key": {"k1", "k1"}},
	} {
		if rec := skipServeWithKey(h, skipPath, skipBody, headers); rec.Code != http.StatusBadRequest {
			t.Fatalf("ON invalid key %s = %d %q, want core's 400", name, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, skipPath, strings.NewReader(skipBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestSkipLaneOnInjectsSharedPrincipal pins the principal core's handler
// sees, and the deps the mount gets: the lane's own writer pool, a non-nil
// audit appender, and the lane instruments.
func TestSkipLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := skipEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := skipBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+skipPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, skipPath, skipBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationSkip)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestSkipLaneOnUnconfigured pins every missing piece: each answers the
// local 503 with zero core contact, logs the piece, and never refuses the
// boot.
func TestSkipLaneOnUnconfigured(t *testing.T) {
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
		mount       skipMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{skipWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + skipWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{skipAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + skipAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the skip writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminSkip failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := skipEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminSkip
			}
			h, err := skipBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			skipWantUnconfigured(t, retireServe(h, skipPath, skipBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestSkipLaneRegistryMissRefusesBoot pins the only boot refusal: a
// pinned coreserve whose registry lists no skip manifest. The error
// names the operation and its flag.
func TestSkipLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := skipEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := skipBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminSkip)
	if err == nil || !strings.Contains(err.Error(), "skip manifest") || !strings.Contains(err.Error(), skipFlag) {
		t.Fatalf("registry miss = %v, want a boot refusal naming the manifest and %s", err, skipFlag)
	}
}

// TestSkipLaneRollback pins OFF rollback after an ON boot: the same
// environment with the flag cleared serves today's forward again.
func TestSkipLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"skipped"}`)
	}))
	defer core.Close()
	onEnv := skipEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, skipPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := skipEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, skipPath, skipBody), retireServe(plain, skipPath, skipBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestSkipLaneBinaryProbeFailsClosed drives the real build(): with the
// flag on and DSNs that point nowhere, the real probe cannot connect, the
// lane stays on the local 503, and core sees nothing.
func TestSkipLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(skipFlag, "true")
	t.Setenv(retireFlag, "")
	t.Setenv(skipWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "skip_role", 1))
	t.Setenv(skipAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	skipWantUnconfigured(t, retireServe(handler, skipPath, skipBody))
}

// TestSkipLaneWirerDirectSeams pins the wirer's own guards: absent
// runtime seams and an Audit seam that returns neither an appender nor a
// missing piece are missing pieces, and an absent Instruments seam still
// mounts (emission off).
func TestSkipLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireSkip(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireSkip(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := skipEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationSkip}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	if h, missing, err := wireSkip(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
}
