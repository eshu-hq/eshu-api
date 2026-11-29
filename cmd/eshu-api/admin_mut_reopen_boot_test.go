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

// The reopen lane's environment names, as string literals: leaf files may
// not import internal/adminwrite (guarded in internal/adminwrite).
const (
	reopenPath              = "/api/v0/admin/reopen"
	reopenV1Path            = "/api/v1/admin/reopen"
	reopenFlag              = "ESHU_API_ADMIN_MUTATION_REOPEN_COMPUTE"
	reopenWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_REOPEN_DSN"
	reopenWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_REOPEN_MAX_CONNS"
	reopenBody              = `{"domain":"workload_materialization","scope_id":"s","reason":"proof","idempotency_key":"k1"}`
)

// reopenEnv is a writer and audit environment for the reopen lane with the
// flag set to flag. An empty extra value deletes the variable. Open never
// dials, so the unreachable host is never contacted at boot.
func reopenEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		reopenFlag:         flag,
		reopenWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "reopen_role", 1),
		retireAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// reopenBootWith boots the lanes over srv with a registry holding only the
// reopen wirer over manifestOf and mount, and returns the served chain and
// the boot error. Nothing package-level changes, so callers run in parallel.
func reopenBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf reopenManifestFunc, mount reopenMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReopen: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireReopenWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// reopenWantUnconfigured fails t unless rec is the lane's local 503.
func reopenWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestReopenLaneOffForwardsByteForByte pins the dark default: with the
// flag off and both DSNs set, the registered wirer never runs, no pool
// opens, and the route, its slash twin, and the v1 alias answer exactly
// what a server with no lane host step answers.
func TestReopenLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "reopen")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"reopened","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := reopenEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{reopenPath, reopenPath + "/", reopenV1Path} {
		want, got := retireServe(plain, path, reopenBody), retireServe(lane, path, reopenBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestReopenLaneOnServesCoreHandlerLocally pins the configured ON lane over
// the production registry: core's own handler answers every validation
// status with zero core calls (each would be the guard's 503 or 403
// without the shared context), the v1 alias is the lane, the slash twin and
// a subpath get the library mux's 404, a full valid body reaches core's
// store (the unreachable pool answers core's resolve 500), and a non-shared
// credential gets the host 401.
func TestReopenLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := reopenEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body, want string
		code             int
	}{
		{reopenPath, `{not json`, "", http.StatusBadRequest},
		{reopenV1Path, `{not json`, "", http.StatusBadRequest},
		{reopenPath, `{"scope_id":"s","reason":"r","idempotency_key":"k"}`, "unknown reopen domain", http.StatusUnprocessableEntity},
		{reopenPath, `{"domain":"x","scope_id":"s","reason":"r","idempotency_key":"k"}`, "unknown reopen domain", http.StatusUnprocessableEntity},
		{reopenPath, `{"domain":"submodule_pin","reason":"r","idempotency_key":"k"}`, "scope_id is required", http.StatusBadRequest},
		{reopenPath, `{"domain":"submodule_pin","scope_id":"s","idempotency_key":"k"}`, "reason is required", http.StatusBadRequest},
		{reopenPath, `{"domain":"submodule_pin","scope_id":"s","reason":"r"}`, "idempotency_key is required", http.StatusBadRequest},
		{reopenPath + "/", reopenBody, "", http.StatusNotFound},
		{reopenPath + "/x", reopenBody, "", http.StatusNotFound},
		{reopenPath, reopenBody, "reopen scope resolution failed", http.StatusInternalServerError},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("ON %s %q = %d %q, want core's %d with %q", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	req := httptest.NewRequest(http.MethodPost, reopenPath, strings.NewReader(reopenBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestReopenLaneOnInjectsSharedPrincipal pins the principal core's handler
// sees, and the deps the mount gets: the lane's own writer pool, a non-nil
// audit appender, and the lane instruments.
func TestReopenLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := reopenEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := reopenBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+reopenPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, reopenPath, reopenBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationReopen)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestReopenLaneOnUnconfigured pins every missing piece: each answers the
// local 503 with zero core contact, logs the piece, and never refuses the
// boot.
func TestReopenLaneOnUnconfigured(t *testing.T) {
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
		mount       reopenMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{reopenWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + reopenWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{retireAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + retireAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the reopen writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminReopen failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := reopenEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminReopen
			}
			h, err := reopenBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			reopenWantUnconfigured(t, retireServe(h, reopenPath, reopenBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestReopenLaneRegistryMissRefusesBoot pins the only boot refusal: a
// pinned coreserve whose registry lists no reopen manifest. The error
// names the operation and its flag.
func TestReopenLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := reopenEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := reopenBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminReopen)
	want := "eshu-api: admin mutation reopen (" + reopenFlag + "): the pinned coreserve registry lists no reopen manifest"
	if err == nil || err.Error() != want {
		t.Fatalf("registry miss = %v, want %q", err, want)
	}
}

// TestReopenLaneRollback pins OFF rollback after an ON boot: the same
// environment with the flag cleared serves today's forward again.
func TestReopenLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"reopened"}`)
	}))
	defer core.Close()
	onEnv := reopenEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, reopenPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := reopenEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, reopenPath, reopenBody), retireServe(plain, reopenPath, reopenBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestReopenLaneBinaryProbeFailsClosed drives the real build(): with the
// flag on and DSNs that point nowhere, the real probe cannot connect, the
// lane stays on the local 503, and core sees nothing.
func TestReopenLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	for _, op := range api.AdminMutationOps() {
		t.Setenv(api.AdminMutationComputeEnvVar(op), "")
	}
	t.Setenv(reopenFlag, "true")
	t.Setenv(reopenWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "reopen_role", 1))
	t.Setenv(retireAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	reopenWantUnconfigured(t, retireServe(handler, reopenPath, reopenBody))
}

// TestReopenLaneWirerDirectSeams pins the wirer's own guards: absent
// runtime seams and an Audit seam that returns neither an appender nor a
// missing piece are missing pieces, and an absent Instruments seam still
// mounts (emission off).
func TestReopenLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireReopen(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireReopen(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := reopenEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationReopen}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	var probedRole string
	var probedGrants []coreserve.AdminMutationGrant
	probe := d.Probe
	d.Probe = func(ctx context.Context, role string, db *sql.DB, grants []coreserve.AdminMutationGrant) []string {
		probedRole, probedGrants = role, grants
		return probe(ctx, role, db, grants)
	}
	if h, missing, err := wireReopen(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
	manifest, _ := adminMutationManifest(coreserve.AdminMutationReopen)
	if probedRole != "reopen writer" || !reflect.DeepEqual(probedGrants, manifest.Grants) {
		t.Fatalf("writer probe = %q over %d rows, want the reopen writer against core's reopen manifest (%d rows)", probedRole, len(probedGrants), len(manifest.Grants))
	}
}
