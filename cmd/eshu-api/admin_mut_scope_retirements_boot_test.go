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

// The scope-retirements lane's environment names, as string literals:
// leaf files may not import internal/adminwrite (guarded in
// internal/adminwrite).
const (
	scopeRetirementsPath              = "/api/v0/admin/scope-retirements"
	scopeRetirementsStatusPath        = "/api/v0/admin/scope-retirements/sr_live_1"
	scopeRetirementsV1Path            = "/api/v1/admin/scope-retirements"
	scopeRetirementsFlag              = "ESHU_API_ADMIN_MUTATION_SCOPE_RETIREMENTS_COMPUTE"
	scopeRetirementsWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_SCOPE_RETIREMENTS_DSN"
	scopeRetirementsWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_SCOPE_RETIREMENTS_MAX_CONNS"
	scopeRetirementsAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	scopeRetirementsAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"
	scopeRetirementsBody              = `{"scope_ids":["aws-account-scope:live"],"reason":"live proof","idempotency_key":"live-key","dry_run":true}`
)

// scopeRetirementsEnv is a writer and audit environment for the
// scope-retirements lane with the flag set to flag. An empty extra
// value deletes the variable. Open never dials, so the unreachable
// host is never contacted.
func scopeRetirementsEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		scopeRetirementsFlag:         flag,
		scopeRetirementsWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "scope_retirements_role", 1),
		scopeRetirementsAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// scopeRetirementsBootWith boots the lanes over srv with a registry
// holding only the scope-retirements wirer over manifestOf, mount, and
// serverVersion, and returns the served chain and the boot error.
// Nothing package-level changes, so callers run in parallel.
func scopeRetirementsBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf scopeRetirementsManifestFunc, mount scopeRetirementsMountFunc, serverVersion scopeRetirementsVersionFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationScopeRetirements: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireScopeRetirementsWith(d, manifestOf, mount, serverVersion)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// scopeRetirementsLaneHandler boots the lanes over srv with the
// production registry, but with the writer seam of the
// scope-retirements op pointed at a version-answering fake DB (the D5
// seam is the only piece the hermetic suite stubs; manifest, mount,
// probe, and audit stay production). Validation-only requests never
// touch the store, so the fake's store side is never reached.
func scopeRetirementsLaneHandler(t *testing.T, srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, version int64) http.Handler {
	t.Helper()
	d := rt.deps()
	fake := sql.OpenDB(repositoryRetirementsVersionConnector{version: version})
	t.Cleanup(func() { _ = fake.Close() })
	inner := d.Writer
	d.Writer = func(op api.AdminMutationOp) (*sql.DB, []string) {
		if op == api.AdminMutationScopeRetirements {
			return fake, nil
		}
		return inner(op)
	}
	if err := applyAdminMutationLanes(srv, getenv, adminMutationWirers, d, rt.log); err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
}

// scopeRetirementsWantUnconfigured fails t unless rec is the lane's
// local 503.
func scopeRetirementsWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// scopeRetirementsServeStatus issues one shared-key GET against the
// status route.
func scopeRetirementsServeStatus(h http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestScopeRetirementsLaneOffForwardsByteForByte pins the dark
// default: with the flag off and both DSNs set, the registered wirer
// never runs, no pool opens, and the POST, its slash twin, the v1
// alias, and the status GET answer exactly what a server with no lane
// host step answers.
func TestScopeRetirementsLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	plain := api.NewServer("key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer("key")
	getenv := scopeRetirementsEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{scopeRetirementsPath, scopeRetirementsPath + "/", scopeRetirementsV1Path} {
		want, got := retireServe(plain, path, scopeRetirementsBody), retireServe(lane, path, scopeRetirementsBody)
		if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
		if path != scopeRetirementsPath+"/" && (got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), `"reason":"unconfigured"`)) {
			t.Fatalf("%s OFF = %d %q, want local unconfigured 503", path, got.Code, got.Body.String())
		}
	}
	want, got := scopeRetirementsServeStatus(plain, scopeRetirementsStatusPath), scopeRetirementsServeStatus(lane, scopeRetirementsStatusPath)
	if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) {
		t.Fatalf("status OFF = %d %v %q, want %d %v %q", got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
	}
	if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("status OFF = %d %q, want local unconfigured 503", got.Code, got.Body.String())
	}
}

// TestScopeRetirementsLaneOnServesCoreHandlerLocally pins the
// configured ON lane over the production registry: core's own handler
// answers every validation status with zero core calls (each would be
// the guard's 503 or 403 without the shared context), the v1 alias is
// the lane, the slash twins and a subpath get the library mux's 404,
// and a non-shared credential gets the host 401.
func TestScopeRetirementsLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := scopeRetirementsEnv("true", nil)
	h := scopeRetirementsLaneHandler(t, srv, passingRuntime(t, srv, getenv), getenv, 180007)
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{scopeRetirementsPath, `{not json`, http.StatusBadRequest},
		{scopeRetirementsV1Path, `{not json`, http.StatusBadRequest},
		{scopeRetirementsPath, `{"scope_ids":[],"reason":"r","idempotency_key":"k"}`, http.StatusBadRequest},
		{scopeRetirementsPath, `{"scope_ids":["s1"],"idempotency_key":"k","dry_run":false,"confirm_scope_ids":["s1"]}`, http.StatusBadRequest},
		{scopeRetirementsPath, `{"scope_ids":["s1"],"reason":"r","dry_run":false,"confirm_scope_ids":["s1"]}`, http.StatusBadRequest},
		{scopeRetirementsPath + "/", scopeRetirementsBody, http.StatusNotFound},
		// POST onto the GET {id} pattern is the library mux's 405, proof
		// the pair mounted together on the one lane.
		{scopeRetirementsPath + "/x", scopeRetirementsBody, http.StatusMethodNotAllowed},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("ON %s %q = %d %q, want core's %d", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, scopeRetirementsPath, strings.NewReader(scopeRetirementsBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestScopeRetirementsLaneOnInjectsSharedPrincipal pins the principal
// core's handler sees on both routes, and the deps the mount gets: the
// lane's own writer pool, a non-nil audit appender, and the lane
// instruments. The stub mount registers the POST and GET pair exactly
// as core's mount does, proving both ride the one lane.
func TestScopeRetirementsLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := scopeRetirementsEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	record := func(w http.ResponseWriter, r *http.Request) {
		seen, seenOK = coreserve.AuthContextFromContext(r.Context())
		w.WriteHeader(http.StatusAccepted)
	}
	h, err := scopeRetirementsBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+scopeRetirementsPath, record)
		mux.HandleFunc("GET /api/v0/admin/scope-retirements/{id}", record)
		return nil
	}, func(context.Context, *sql.DB) (int, error) { return 180007, nil })
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, scopeRetirementsPath, scopeRetirementsBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON POST = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	if rec := scopeRetirementsServeStatus(h, scopeRetirementsStatusPath); rec.Code != http.StatusAccepted {
		t.Fatalf("ON GET = %d %q, want the mounted handler on the same lane", rec.Code, rec.Body.String())
	}
	writer, _ := rt.writer(api.AdminMutationScopeRetirements)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestScopeRetirementsLaneOnUnconfigured pins every missing piece:
// each answers the local 503 with zero core contact on both routes,
// logs the piece, and never refuses the boot.
func TestScopeRetirementsLaneOnUnconfigured(t *testing.T) {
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
	newVersion := func(v int, err error) scopeRetirementsVersionFunc {
		return func(context.Context, *sql.DB) (int, error) { return v, err }
	}
	cases := []struct {
		name        string
		env         map[string]string
		probe       adminMutationProbeFunc
		noAppender  bool
		mount       scopeRetirementsMountFunc
		version     scopeRetirementsVersionFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{scopeRetirementsWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + scopeRetirementsWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{scopeRetirementsAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + scopeRetirementsAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the scope_retirements writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminScopeRetirements failed)"},
		{name: "pg17 version guard", probe: compatible, version: newVersion(170000, nil), wantMissing: "postgresql 18"},
		{name: "version read error", probe: compatible, version: newVersion(0, errors.New("boom")), wantMissing: "postgresql 18"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("key")
			getenv := scopeRetirementsEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminScopeRetirements
			}
			version := tc.version
			if version == nil {
				version = newVersion(180007, nil)
			}
			h, err := scopeRetirementsBootWith(srv, rt, getenv, adminMutationManifest, mount, version)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			scopeRetirementsWantUnconfigured(t, retireServe(h, scopeRetirementsPath, scopeRetirementsBody))
			scopeRetirementsWantUnconfigured(t, scopeRetirementsServeStatus(h, scopeRetirementsStatusPath))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestScopeRetirementsLaneVersionGuard pins the D5 satellite guard:
// PostgreSQL 17 refuses the lane, a version read error refuses the
// lane, and PostgreSQL 18 mounts.
func TestScopeRetirementsLaneVersionGuard(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		version scopeRetirementsVersionFunc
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
			srv := api.NewServer("key")
			getenv := scopeRetirementsEnv("true", nil)
			h, err := scopeRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminScopeRetirements, tc.version)
			if err != nil {
				t.Fatalf("boot error = %v, want nil", err)
			}
			rec := retireServe(h, scopeRetirementsPath, `{not json`)
			if tc.mount {
				if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "unconfigured") {
					t.Fatalf("pg18 = %d %q, want core's handler (its 400 here)", rec.Code, rec.Body.String())
				}
				return
			}
			scopeRetirementsWantUnconfigured(t, rec)
		})
	}
}

// TestScopeRetirementsLaneCrossWiredMountFails pins that the
// production wirer mounted under another operation's mount leaves the
// routes unanswered: the mount succeeds on the wrong pattern, so the
// lane's routes 404 from the library mux.
func TestScopeRetirementsLaneCrossWiredMountFails(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := scopeRetirementsEnv("true", nil)
	h, err := scopeRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminSkip, func(context.Context, *sql.DB) (int, error) { return 180007, nil })
	if err != nil {
		t.Fatalf("boot error = %v, want nil", err)
	}
	if rec := retireServe(h, scopeRetirementsPath, scopeRetirementsBody); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-wired POST = %d %q, want the library mux 404", rec.Code, rec.Body.String())
	}
	if rec := scopeRetirementsServeStatus(h, scopeRetirementsStatusPath); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-wired GET = %d %q, want the library mux 404", rec.Code, rec.Body.String())
	}
}

// TestScopeRetirementsLaneRollback pins OFF rollback after an ON
// boot: the same environment with the flag cleared serves today's
// forward again.
func TestScopeRetirementsLaneRollback(t *testing.T) {
	t.Parallel()

	onEnv := scopeRetirementsEnv("true", nil)
	onSrv := api.NewServer("key")
	on := scopeRetirementsLaneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv, 180007)
	if rec := retireServe(on, scopeRetirementsPath, `{not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("ON = %d, want core's local 400", rec.Code)
	}
	offEnv := scopeRetirementsEnv("false", nil)
	offSrv := api.NewServer("key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer("key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, scopeRetirementsPath, scopeRetirementsBody), retireServe(plain, scopeRetirementsPath, scopeRetirementsBody)
	if got.Code != want.Code || !bodiesEqual(got.Body.String(), want.Body.String()) || !headersEqual(got.Header(), want.Header()) || got.Code != http.StatusServiceUnavailable {
		t.Fatalf("rollback = %d %q, want %d %q local unconfigured 503", got.Code, got.Body, want.Code, want.Body)
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestScopeRetirementsLaneBinaryProbeFailsClosed drives the real
// build(): with the flag on and DSNs that point nowhere, the real
// probe cannot connect, the lane stays on the local 503, and core sees
// nothing.
func TestScopeRetirementsLaneBinaryProbeFailsClosed(t *testing.T) {
	t.Setenv(scopeRetirementsFlag, "true")
	t.Setenv(retireFlag, "")
	t.Setenv(scopeRetirementsWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "scope_retirements_role", 1))
	t.Setenv(scopeRetirementsAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer("key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	scopeRetirementsWantUnconfigured(t, retireServe(handler, scopeRetirementsPath, scopeRetirementsBody))
	scopeRetirementsWantUnconfigured(t, scopeRetirementsServeStatus(handler, scopeRetirementsStatusPath))
}

// TestScopeRetirementsLaneWirerDirectSeams pins the wirer's own
// guards: absent runtime seams and an Audit seam that returns neither
// an appender nor a missing piece are missing pieces, and an absent
// Instruments seam still mounts (emission off).
func TestScopeRetirementsLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireScopeRetirements(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireScopeRetirements(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := scopeRetirementsEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationScopeRetirements}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	fake := sql.OpenDB(repositoryRetirementsVersionConnector{version: 180007})
	t.Cleanup(func() { _ = fake.Close() })
	d.Writer = func(api.AdminMutationOp) (*sql.DB, []string) { return fake, nil }
	if h, missing, err := wireScopeRetirements(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
}
