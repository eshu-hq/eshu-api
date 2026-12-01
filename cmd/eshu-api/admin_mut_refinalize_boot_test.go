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

// The refinalize lane's environment names, as string literals: leaf files
// may not import internal/adminwrite (guarded in internal/adminwrite).
const (
	refinalizePath              = "/api/v0/admin/refinalize"
	refinalizeV1Path            = "/api/v1/admin/refinalize"
	refinalizeFlag              = "ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE"
	refinalizeWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_REFINALIZE_DSN"
	refinalizeWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_REFINALIZE_MAX_CONNS"
	refinalizeBody              = `{"scope_ids":["scope-1"]}`
)

// refinalizeEnv is a writer environment for the refinalize lane with the
// flag set to flag. An empty extra value deletes the variable. There is
// deliberately no audit DSN: the refinalize lane mounts with Audit unset
// (D3 of docs/decisions/admin-mutations/328-refinalize.md), so the ON
// tests below are also the proof that an absent audit still serves. Open
// never dials, so the unreachable host is never contacted at boot.
func refinalizeEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		refinalizeFlag:         flag,
		refinalizeWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "refinalize_role", 1),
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

// refinalizeBootWith boots the lanes over srv with a registry holding only
// the refinalize wirer over manifestOf and mount, and returns the served
// chain and the boot error. Nothing package-level changes, so callers run
// in parallel.
func refinalizeBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf refinalizeManifestFunc, mount refinalizeMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationRefinalize: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireRefinalizeWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// refinalizeWantUnconfigured fails t unless rec is the lane's local 503.
func refinalizeWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestRefinalizeLaneOffForwardsByteForByte pins the dark default: with the
// flag off and the writer DSN set, the registered wirer never runs, no
// pool opens, and the route, its slash twin, and the v1 alias answer
// exactly what a server with no lane host step answers.
func TestRefinalizeLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "refinalize")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"accepted","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := refinalizeEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off opened no pool")
	}
	for _, path := range []string{refinalizePath, refinalizePath + "/", refinalizeV1Path} {
		want, got := retireServe(plain, path, refinalizeBody), retireServe(lane, path, refinalizeBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestRefinalizeLaneOnServesCoreHandlerLocally pins the configured ON
// lane, with no audit DSN anywhere in the environment (the D3 case): core's
// own handler answers every validation status with zero core calls (each
// would be the guard's 503 or 403 without the shared context), the v1
// alias is the lane, the slash twin and a subpath get the library mux's
// 404, full valid bodies reach core's store (the unreachable pool answers
// core's 500s), and a non-shared credential gets the host 401.
func TestRefinalizeLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := refinalizeEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body, want string
		code             int
	}{
		{refinalizePath, `{not json`, "invalid JSON", http.StatusBadRequest},
		{refinalizeV1Path, `{not json`, "invalid JSON", http.StatusBadRequest},
		{refinalizePath, `{"scope_ids":"x"}`, "invalid JSON", http.StatusBadRequest},
		{refinalizePath, `{"scope_ids":[1]}`, "invalid JSON", http.StatusBadRequest},
		{refinalizePath, `{}`, "scope_ids is required and must not be empty", http.StatusBadRequest},
		{refinalizePath, `{"scope_ids":[]}`, "scope_ids is required and must not be empty", http.StatusBadRequest},
		{refinalizePath, `{"scope_ids":null}`, "scope_ids is required and must not be empty", http.StatusBadRequest},
		{refinalizePath + "/", refinalizeBody, "", http.StatusNotFound},
		{refinalizePath + "/x", refinalizeBody, "", http.StatusNotFound},
		{refinalizePath, refinalizeBody, "refinalize failed", http.StatusInternalServerError},
		{refinalizePath, `{"scope_ids":["a","b"]}`, "refinalize failed", http.StatusInternalServerError},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("ON %s %q = %d %q, want core's %d with %q", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	req := httptest.NewRequest(http.MethodPost, refinalizePath, strings.NewReader(refinalizeBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestRefinalizeLaneOnServesWithoutAuditDSN pins the D3 load-bearing
// difference from every sibling: an audit DSN pointing at an unreachable
// host changes nothing, because the wirer never consults the audit seam.
func TestRefinalizeLaneOnServesWithoutAuditDSN(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := refinalizeEnv("true", map[string]string{
		retireAuditDSNEnv: strings.Replace(unreachableDSN, "%s", "audit_role", 1),
	})
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	rec := retireServe(h, refinalizePath, refinalizeBody)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "refinalize failed") {
		t.Fatalf("ON with an audit DSN set = %d %q, want core's 500 (the audit env is ignored)", rec.Code, rec.Body.String())
	}
}

// TestRefinalizeLaneOnInjectsSharedPrincipal pins the principal core's
// handler sees, and the deps the mount gets: the lane's own writer pool
// and the lane instruments, with Audit unset (D3: no appender is built,
// required, or passed).
func TestRefinalizeLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := refinalizeEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := refinalizeBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+refinalizePath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, refinalizePath, refinalizeBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationRefinalize)
	if got.DB == nil || got.DB != writer || got.Audit != nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, a nil audit, and the lane instruments", got)
	}
}

// TestRefinalizeLaneOnUnconfigured pins every missing piece: each answers
// the local 503 with zero core contact, logs the piece, and never
// refuses the boot. There is deliberately no audit-missing case: an absent
// audit DSN and a nil appender still serve (D3).
func TestRefinalizeLaneOnUnconfigured(t *testing.T) {
	t.Parallel()

	compatible := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	refused := func(*http.ServeMux, coreserve.AdminMutationDeps) error { return errors.New("mount refused") }
	cases := []struct {
		name        string
		env         map[string]string
		probe       adminMutationProbeFunc
		mount       refinalizeMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{refinalizeWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + refinalizeWriterDSNEnv + ")"},
		{name: "writer probe incompatible", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, nil), wantMissing: "schema probe for the refinalize writer role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminRefinalize failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := refinalizeEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminRefinalize
			}
			h, err := refinalizeBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			refinalizeWantUnconfigured(t, retireServe(h, refinalizePath, refinalizeBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestRefinalizeLaneCrossWiredMountFails pins the cross-wired-mount guard:
// mounting another operation's handler under the refinalize wirer leaves
// the refinalize route unanswered, so the ON test above would fail.
func TestRefinalizeLaneCrossWiredMountFails(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := refinalizeEnv("true", nil)
	h, err := refinalizeBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminReopen)
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, refinalizePath, refinalizeBody); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-wired mount = %d %q, want 404 on the refinalize route", rec.Code, rec.Body.String())
	}
}

// TestRefinalizeLaneRegistryMissRefusesBoot pins the only boot refusal: a
// pinned coreserve whose registry lists no refinalize manifest. The error
// names the operation and its flag.
func TestRefinalizeLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := refinalizeEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := refinalizeBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminRefinalize)
	want := "eshu-api: admin mutation refinalize (" + refinalizeFlag + "): the pinned coreserve registry lists no refinalize manifest"
	if err == nil || err.Error() != want {
		t.Fatalf("registry miss = %v, want %q", err, want)
	}
}

// TestRefinalizeLaneOperationNamesAgree pins the cross-wired-mount guard at
// the name level: the host operation, the adminwrite pool family, and
// core's operation agree on "refinalize", and the manifest row is the
// measured one (POST /api/v0/admin/refinalize, no audit, 18 grant rows).
func TestRefinalizeLaneOperationNamesAgree(t *testing.T) {
	t.Parallel()

	if string(api.AdminMutationRefinalize) != "refinalize" || string(coreserve.AdminMutationRefinalize) != "refinalize" {
		t.Fatalf("operation names = %q %q, want refinalize refinalize", string(api.AdminMutationRefinalize), string(coreserve.AdminMutationRefinalize))
	}
	manifest, ok := adminMutationManifest(coreserve.AdminMutationRefinalize)
	if !ok {
		t.Fatal("coreserve lists no refinalize manifest")
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/refinalize" || manifest.Audits || len(manifest.Grants) != 18 {
		t.Fatalf("refinalize manifest = %s %s audits=%v grants=%d, want POST /api/v0/admin/refinalize audits=false grants=18",
			manifest.Method, manifest.Path, manifest.Audits, len(manifest.Grants))
	}
}

// TestRefinalizeLaneRollback pins OFF rollback after an ON boot: the same
// environment with the flag cleared serves today's forward again.
func TestRefinalizeLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"accepted"}`)
	}))
	defer core.Close()
	onEnv := refinalizeEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, refinalizePath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := refinalizeEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, refinalizePath, refinalizeBody), retireServe(plain, refinalizePath, refinalizeBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestRefinalizeLaneBinaryProbeFailsClosed drives the real build(): with
// the flag on and a writer DSN that points nowhere, the real probe cannot
// connect, the lane stays on the local 503, and core sees nothing. No
// audit DSN is set anywhere in this test.
func TestRefinalizeLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	for _, op := range api.AdminMutationOps() {
		t.Setenv(api.AdminMutationComputeEnvVar(op), "")
	}
	t.Setenv(refinalizeFlag, "true")
	t.Setenv(refinalizeWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "refinalize_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	refinalizeWantUnconfigured(t, retireServe(handler, refinalizePath, refinalizeBody))
}

// TestRefinalizeLaneWirerDirectSeams pins the wirer's own guards: absent
// runtime seams are missing pieces, an Audit seam that returns neither an
// appender nor a missing piece still mounts (D3: the audit seam is never
// consulted), an Audit seam that would fail the test if called proves it
// is never called, and an absent Instruments seam still mounts (emission
// off).
func TestRefinalizeLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireRefinalize(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
		t.Fatalf("no seams = %v %v %v, want one missing piece", h, missing, err)
	}
	auditCalls := new(atomic.Int64)
	deps := adminMutationBootDeps{
		Writer: func(api.AdminMutationOp) (*sql.DB, []string) { return nil, []string{"writer pool"} },
		Audit: func() (coreserve.GovernanceAuditAppender, []string) {
			auditCalls.Add(1)
			return nil, nil
		},
		Probe: func(context.Context, string, *sql.DB, []coreserve.AdminMutationGrant) []string {
			t.Error("no writer pool: the writer probe must not run")
			return nil
		},
	}
	if h, missing, err := wireRefinalize(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool" {
		t.Fatalf("nil pool = %v %v %v, want only the writer piece", h, missing, err)
	}
	if got := auditCalls.Load(); got != 0 {
		t.Fatalf("audit seam calls = %d, want 0: the wirer never consults audit", got)
	}

	getenv := refinalizeEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationRefinalize}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	d.Audit = func() (coreserve.GovernanceAuditAppender, []string) {
		auditCalls.Add(1)
		return nil, []string{"governance audit appender"}
	}
	var probedRole string
	var probedGrants []coreserve.AdminMutationGrant
	probe := d.Probe
	d.Probe = func(ctx context.Context, role string, db *sql.DB, grants []coreserve.AdminMutationGrant) []string {
		probedRole, probedGrants = role, grants
		return probe(ctx, role, db, grants)
	}
	if h, missing, err := wireRefinalize(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments + failing audit seam = %v %v %v, want a mounted lane", h, missing, err)
	}
	if got := auditCalls.Load(); got != 0 {
		t.Fatalf("audit seam calls = %d, want 0: the wirer never consults audit", got)
	}
	manifest, _ := adminMutationManifest(coreserve.AdminMutationRefinalize)
	if probedRole != "refinalize writer" || !reflect.DeepEqual(probedGrants, manifest.Grants) {
		t.Fatalf("writer probe = %q over %d rows, want the refinalize writer against core's refinalize manifest (%d rows)", probedRole, len(probedGrants), len(manifest.Grants))
	}
}
