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

// The repository-retirements lane's environment names, as string
// literals: leaf files may not import internal/adminwrite (guarded in
// internal/adminwrite).
const (
	repositoryRetirementsPath              = "/api/v0/admin/repository-retirements"
	repositoryRetirementsV1Path            = "/api/v1/admin/repository-retirements"
	repositoryRetirementsFlag              = "ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE"
	repositoryRetirementsWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_DSN"
	repositoryRetirementsWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_MAX_CONNS"
	repositoryRetirementsAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	repositoryRetirementsAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"
	repositoryRetirementsBody              = `{"repositories":["repository:r_live"],"reason":"live proof","idempotency_key":"live-key"}`
)

// repositoryRetirementsEnv is a writer and audit environment for the
// repository-retirements lane with the flag set to flag. An empty extra
// value deletes the variable. Open never dials, so the unreachable host
// is never contacted.
func repositoryRetirementsEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		repositoryRetirementsFlag:         flag,
		repositoryRetirementsWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "retirements_role", 1),
		repositoryRetirementsAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// repositoryRetirementsBootWith boots the lanes over srv with a registry
// holding only the repository-retirements wirer over manifestOf, mount,
// and serverVersion, and returns the served chain and the boot error.
// Nothing package-level changes, so callers run in parallel.
func repositoryRetirementsBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf repositoryRetirementsManifestFunc, mount repositoryRetirementsMountFunc, serverVersion repositoryRetirementsVersionFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationRepositoryRetirements: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireRepositoryRetirementsWith(d, manifestOf, mount, serverVersion)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// repositoryRetirementsLaneHandler boots the lanes over srv with the
// production registry, but with the writer seam of the
// repository-retirements op pointed at a version-answering fake DB (the
// D5 seam is the only piece the hermetic suite stubs; manifest, mount,
// probe, and audit stay production). Validation-only requests never
// touch the store, so the fake's store side is never reached.
func repositoryRetirementsLaneHandler(t *testing.T, srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, version int64) http.Handler {
	t.Helper()
	d := rt.deps()
	fake := sql.OpenDB(repositoryRetirementsVersionConnector{version: version})
	t.Cleanup(func() { _ = fake.Close() })
	inner := d.Writer
	d.Writer = func(op api.AdminMutationOp) (*sql.DB, []string) {
		if op == api.AdminMutationRepositoryRetirements {
			return fake, nil
		}
		return inner(op)
	}
	if err := applyAdminMutationLanes(srv, getenv, adminMutationWirers, d, rt.log); err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
}

// repositoryRetirementsWantUnconfigured fails t unless rec is the lane's
// local 503.
func repositoryRetirementsWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestRepositoryRetirementsLaneOffForwardsByteForByte pins the dark
// default: with the flag off and both DSNs set, the registered wirer
// never runs, no pool opens, and the route, its slash twin, and the v1
// alias answer exactly what a server with no lane host step answers.
func TestRepositoryRetirementsLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "retirements")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"retired","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := repositoryRetirementsEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{repositoryRetirementsPath, repositoryRetirementsPath + "/", repositoryRetirementsV1Path} {
		want, got := retireServe(plain, path, repositoryRetirementsBody), retireServe(lane, path, repositoryRetirementsBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestRepositoryRetirementsLaneOnServesCoreHandlerLocally pins the
// configured ON lane over the production registry: core's own handler
// answers every validation status with zero core calls (each would be
// the guard's 503 or 403 without the shared context), the v1 alias is
// the lane, the slash twin and a subpath get the library mux's 404, and
// a non-shared credential gets the host 401.
func TestRepositoryRetirementsLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := repositoryRetirementsEnv("true", nil)
	h := repositoryRetirementsLaneHandler(t, srv, passingRuntime(t, srv, getenv), getenv, 180007)
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{repositoryRetirementsPath, `{not json`, http.StatusBadRequest},
		{repositoryRetirementsV1Path, `{not json`, http.StatusBadRequest},
		{repositoryRetirementsPath, `{"repositories":[],"reason":"r","idempotency_key":"k"}`, http.StatusBadRequest},
		{repositoryRetirementsPath, `{"repositories":["repository:r_live"],"idempotency_key":"k"}`, http.StatusBadRequest},
		{repositoryRetirementsPath, `{"repositories":["repository:r_live"],"reason":"r"}`, http.StatusBadRequest},
		{repositoryRetirementsPath + "/", repositoryRetirementsBody, http.StatusNotFound},
		{repositoryRetirementsPath + "/x", repositoryRetirementsBody, http.StatusNotFound},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("ON %s %q = %d %q, want core's %d", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, repositoryRetirementsPath, strings.NewReader(repositoryRetirementsBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestRepositoryRetirementsLaneOnInjectsSharedPrincipal pins the
// principal core's handler sees, and the deps the mount gets: the
// lane's own writer pool, a non-nil audit appender, and the lane
// instruments.
func TestRepositoryRetirementsLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := repositoryRetirementsEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := repositoryRetirementsBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+repositoryRetirementsPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	}, func(context.Context, *sql.DB) (int, error) { return 180007, nil })
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, repositoryRetirementsPath, repositoryRetirementsBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationRepositoryRetirements)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestRepositoryRetirementsLaneOnUnconfigured pins every missing piece:
// each answers the local 503 with zero core contact, logs the piece,
// and never refuses the boot.
func TestRepositoryRetirementsLaneOnUnconfigured(t *testing.T) {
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
	newVersion := func(v int, err error) repositoryRetirementsVersionFunc {
		return func(context.Context, *sql.DB) (int, error) { return v, err }
	}
	cases := []struct {
		name        string
		env         map[string]string
		probe       adminMutationProbeFunc
		noAppender  bool
		mount       repositoryRetirementsMountFunc
		version     repositoryRetirementsVersionFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{repositoryRetirementsWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + repositoryRetirementsWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{repositoryRetirementsAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + repositoryRetirementsAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the repository_retirements writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminRepositoryRetirements failed)"},
		{name: "pg17 version guard", probe: compatible, version: newVersion(170000, nil), wantMissing: "postgresql 18"},
		{name: "version read error", probe: compatible, version: newVersion(0, errors.New("boom")), wantMissing: "postgresql 18"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := repositoryRetirementsEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminRepositoryRetirements
			}
			version := tc.version
			if version == nil {
				version = newVersion(180007, nil)
			}
			h, err := repositoryRetirementsBootWith(srv, rt, getenv, adminMutationManifest, mount, version)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			repositoryRetirementsWantUnconfigured(t, retireServe(h, repositoryRetirementsPath, repositoryRetirementsBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestRepositoryRetirementsLaneVersionGuard pins the D5 satellite guard:
// PostgreSQL 17 refuses the lane, a version read error refuses the
// lane, and PostgreSQL 18 mounts.
func TestRepositoryRetirementsLaneVersionGuard(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	for _, tc := range []struct {
		name    string
		version repositoryRetirementsVersionFunc
		mount   bool
	}{
		{"pg17 refuses", func(context.Context, *sql.DB) (int, error) { return 170000, nil }, false},
		{"read error refuses", func(context.Context, *sql.DB) (int, error) { return 0, errors.New("dial") }, false},
		{"just below floor refuses", func(context.Context, *sql.DB) (int, error) { return 179999, nil }, false},
		{"pg18.0 floor mounts", func(context.Context, *sql.DB) (int, error) { return 180000, nil }, true},
		{"pg18 mounts", func(context.Context, *sql.DB) (int, error) { return 180007, nil }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer(core.URL, "key")
			getenv := repositoryRetirementsEnv("true", nil)
			h, err := repositoryRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminRepositoryRetirements, tc.version)
			if err != nil {
				t.Fatalf("boot error = %v, want nil", err)
			}
			rec := retireServe(h, repositoryRetirementsPath, `{not json`)
			if tc.mount {
				if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "unconfigured") {
					t.Fatalf("pg18 = %d %q, want core's handler (its 400 here)", rec.Code, rec.Body.String())
				}
				return
			}
			repositoryRetirementsWantUnconfigured(t, rec)
		})
	}
}

// TestRepositoryRetirementsLaneCrossWiredMountFails pins that the
// production wirer mounted under another operation's mount leaves the
// route unanswered: the mount succeeds on the wrong pattern, so the
// lane's route 404s from the library mux.
func TestRepositoryRetirementsLaneCrossWiredMountFails(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := repositoryRetirementsEnv("true", nil)
	h, err := repositoryRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminSkip, func(context.Context, *sql.DB) (int, error) { return 180007, nil })
	if err != nil {
		t.Fatalf("boot error = %v, want nil", err)
	}
	if rec := retireServe(h, repositoryRetirementsPath, repositoryRetirementsBody); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-wired = %d %q, want the library mux 404", rec.Code, rec.Body.String())
	}
}

// TestRepositoryRetirementsLaneRollback pins OFF rollback after an ON
// boot: the same environment with the flag cleared serves today's
// forward again.
func TestRepositoryRetirementsLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"retired"}`)
	}))
	defer core.Close()
	onEnv := repositoryRetirementsEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := repositoryRetirementsLaneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv, 180007)
	if rec := retireServe(on, repositoryRetirementsPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := repositoryRetirementsEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, repositoryRetirementsPath, repositoryRetirementsBody), retireServe(plain, repositoryRetirementsPath, repositoryRetirementsBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestRepositoryRetirementsLaneBinaryProbeFailsClosed drives the real
// build(): with the flag on and DSNs that point nowhere, the real probe
// cannot connect, the lane stays on the local 503, and core sees
// nothing.
func TestRepositoryRetirementsLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(repositoryRetirementsFlag, "true")
	t.Setenv(retireFlag, "")
	t.Setenv(repositoryRetirementsWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "retirements_role", 1))
	t.Setenv(repositoryRetirementsAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	repositoryRetirementsWantUnconfigured(t, retireServe(handler, repositoryRetirementsPath, repositoryRetirementsBody))
}

// TestRepositoryRetirementsLaneWirerDirectSeams pins the wirer's own
// guards: absent runtime seams and an Audit seam that returns neither
// an appender nor a missing piece are missing pieces, and an absent
// Instruments seam still mounts (emission off).
func TestRepositoryRetirementsLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireRepositoryRetirements(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireRepositoryRetirements(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := repositoryRetirementsEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationRepositoryRetirements}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	fake := sql.OpenDB(repositoryRetirementsVersionConnector{version: 180007})
	t.Cleanup(func() { _ = fake.Close() })
	d.Writer = func(api.AdminMutationOp) (*sql.DB, []string) { return fake, nil }
	if h, missing, err := wireRepositoryRetirements(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
}
