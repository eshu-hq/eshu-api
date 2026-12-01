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

// The reindex lane's environment names, as string literals: leaf files may
// not import internal/adminwrite (guarded in internal/adminwrite).
const (
	reindexPath              = "/api/v0/admin/reindex"
	reindexV1Path            = "/api/v1/admin/reindex"
	reindexFlag              = "ESHU_API_ADMIN_MUTATION_REINDEX_COMPUTE"
	reindexWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_REINDEX_DSN"
	reindexWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_REINDEX_MAX_CONNS"
	reindexBody              = `{"ingester":"repository","scope":"workspace","force":true}`
)

// reindexEnv is a writer and audit environment for the reindex lane with
// the flag set to flag. An empty extra value deletes the variable. Open
// never dials, so the unreachable host is never contacted at boot.
func reindexEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		reindexFlag:         flag,
		reindexWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "reindex_role", 1),
		retireAuditDSNEnv:   strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// reindexBootWith boots the lanes over srv with a registry holding only
// the reindex wirer over manifestOf and mount, and returns the served
// chain and the boot error. Nothing package-level changes, so callers run
// in parallel.
func reindexBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf reindexManifestFunc, mount reindexMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReindex: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireReindexWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// reindexWantUnconfigured fails t unless rec is the lane's local 503.
func reindexWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestReindexLaneOffForwardsByteForByte pins the dark default: with the
// flag off and both DSNs set, the registered wirer never runs, no pool
// opens, and the route, its slash twin, and the v1 alias answer exactly
// what a server with no lane host step answers.
func TestReindexLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "reindex")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"accepted","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := reindexEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off opened no pool")
	}
	for _, path := range []string{reindexPath, reindexPath + "/", reindexV1Path} {
		want, got := retireServe(plain, path, reindexBody), retireServe(lane, path, reindexBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestReindexLaneOnServesCoreHandlerLocally pins the configured ON lane
// over the production registry: core's own handler answers every
// validation status with zero core calls (each would be the guard's 503
// or 403 without the shared context), the v1 alias is the lane, the
// slash twin and a subpath get the library mux's 404, full valid bodies
// reach core's store (the unreachable pool answers core's 500s), and a
// non-shared credential gets the host 401.
func TestReindexLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := reindexEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body, want string
		code             int
	}{
		{reindexPath, `{not json`, "invalid JSON", http.StatusBadRequest},
		{reindexV1Path, `{not json`, "invalid JSON", http.StatusBadRequest},
		{reindexPath, `{"scope":"workspace","path":"/src/app"}`, `unknown field`, http.StatusBadRequest},
		{reindexPath, `{}{}`, "unexpected trailing data", http.StatusBadRequest},
		{reindexPath, `{"force":false}`, "force must be true or omitted", http.StatusBadRequest},
		{reindexPath, `{"ingester":"terraform"}`, `ingester must be`, http.StatusBadRequest},
		{reindexPath, `{"scope":"tenant"}`, `must be`, http.StatusBadRequest},
		{reindexPath, `{"scope":"workspace","repositories":["s1"]}`, `requires scope`, http.StatusBadRequest},
		{reindexPath, `{"scope":"repository"}`, "1 to 100", http.StatusBadRequest},
		{reindexPath, `{"scope":"repository","repositories":[]}`, "1 to 100", http.StatusBadRequest},
		{reindexPath, `{"scope":"repository","repositories":["  "]}`, "blank", http.StatusBadRequest},
		{reindexPath + "/", reindexBody, "", http.StatusNotFound},
		{reindexPath + "/x", reindexBody, "", http.StatusNotFound},
		{reindexPath, `{}`, "reindex request failed", http.StatusInternalServerError},
		{reindexPath, `{"scope":"repository","repositories":["s1"]}`, "repository reindex selector lookup failed", http.StatusInternalServerError},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("ON %s %q = %d %q, want core's %d with %q", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	req := httptest.NewRequest(http.MethodPost, reindexPath, strings.NewReader(reindexBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestReindexLaneOnInjectsSharedPrincipal pins the principal core's
// handler sees, and the deps the mount gets: the lane's own writer pool,
// a non-nil audit appender, and the lane instruments.
func TestReindexLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := reindexEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := reindexBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+reindexPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, reindexPath, reindexBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationReindex)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestReindexLaneOnUnconfigured pins every missing piece: each answers
// the local 503 with zero core contact, logs the piece, and never
// refuses the boot.
func TestReindexLaneOnUnconfigured(t *testing.T) {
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
		mount       reindexMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{reindexWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + reindexWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{retireAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + retireAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the reindex writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminReindex failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := reindexEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminReindex
			}
			h, err := reindexBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			reindexWantUnconfigured(t, retireServe(h, reindexPath, reindexBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestReindexLaneRegistryMissRefusesBoot pins the only boot refusal: a
// pinned coreserve whose registry lists no reindex manifest. The error
// names the operation and its flag.
func TestReindexLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := reindexEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := reindexBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminReindex)
	want := "eshu-api: admin mutation reindex (" + reindexFlag + "): the pinned coreserve registry lists no reindex manifest"
	if err == nil || err.Error() != want {
		t.Fatalf("registry miss = %v, want %q", err, want)
	}
}

// TestReindexLaneRollback pins OFF rollback after an ON boot: the same
// environment with the flag cleared serves today's forward again.
func TestReindexLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"accepted"}`)
	}))
	defer core.Close()
	onEnv := reindexEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, reindexPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := reindexEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, reindexPath, reindexBody), retireServe(plain, reindexPath, reindexBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestReindexLaneBinaryProbeFailsClosed drives the real build(): with the
// flag on and DSNs that point nowhere, the real probe cannot connect, the
// lane stays on the local 503, and core sees nothing.
func TestReindexLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	for _, op := range api.AdminMutationOps() {
		t.Setenv(api.AdminMutationComputeEnvVar(op), "")
	}
	t.Setenv(reindexFlag, "true")
	t.Setenv(reindexWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "reindex_role", 1))
	t.Setenv(retireAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	reindexWantUnconfigured(t, retireServe(handler, reindexPath, reindexBody))
}

// TestReindexLaneWirerDirectSeams pins the wirer's own guards: absent
// runtime seams and an Audit seam that returns neither an appender nor a
// missing piece are missing pieces, and an absent Instruments seam still
// mounts (emission off).
func TestReindexLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireReindex(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireReindex(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := reindexEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationReindex}); err != nil {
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
	if h, missing, err := wireReindex(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
	manifest, _ := adminMutationManifest(coreserve.AdminMutationReindex)
	if probedRole != "reindex writer" || !reflect.DeepEqual(probedGrants, manifest.Grants) {
		t.Fatalf("writer probe = %q over %d rows, want the reindex writer against core's reindex manifest (%d rows)", probedRole, len(probedGrants), len(manifest.Grants))
	}
}
