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

// The recover-generations lane's environment names, as string literals:
// leaf files may not import internal/adminwrite (guarded in
// internal/adminwrite).
const (
	recoverGenerationsPath              = "/api/v0/admin/recover-generations"
	recoverGenerationsV1Path            = "/api/v1/admin/recover-generations"
	recoverGenerationsFlag              = "ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE"
	recoverGenerationsWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN"
	recoverGenerationsWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_MAX_CONNS"
	recoverGenerationsAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	recoverGenerationsAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"
	recoverGenerationsBody              = `{"scope_ids":["scope-1"],"reason":"proof","idempotency_key":"proof-key"}`
)

// recoverGenerationsEnv is a writer and audit environment for the
// recover-generations lane with the flag set to flag. An empty extra value
// deletes the variable. Open never dials, so the unreachable host is never
// contacted at boot.
func recoverGenerationsEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		recoverGenerationsFlag:         flag,
		recoverGenerationsWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "recover_role", 1),
		recoverGenerationsAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// recoverGenerationsBootWith boots the lanes over srv with a registry
// holding only the recover-generations wirer over manifestOf and mount, and
// returns the served chain and the boot error. Nothing package-level
// changes, so callers run in parallel.
func recoverGenerationsBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf recoverGenerationsManifestFunc, mount recoverGenerationsMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationRecoverGenerations: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireRecoverGenerationsWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// recoverGenerationsWantUnconfigured fails t unless rec is the lane's local
// 503.
func recoverGenerationsWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestRecoverGenerationsLaneOffForwardsByteForByte pins the dark default:
// with the flag off and both DSNs set, the registered wirer never runs, no
// pool opens, and the route, its slash twin, and the v1 alias answer exactly
// what a server with no lane host step answers.
func TestRecoverGenerationsLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "recover")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"recovered","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := recoverGenerationsEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{recoverGenerationsPath, recoverGenerationsPath + "/", recoverGenerationsV1Path} {
		want, got := retireServe(plain, path, recoverGenerationsBody), retireServe(lane, path, recoverGenerationsBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestRecoverGenerationsLaneOnServesCoreHandlerLocally pins the configured
// ON lane over the production registry: core's own handler answers every
// validation status with zero core calls (each would be the guard's 503 or
// 403 without the shared context), the v1 alias is the lane, the slash twin
// and a subpath get the library mux's 404, a full valid body reaches core's
// store (the unreachable pool answers core's claim 500), and a non-shared
// credential gets the host 401.
func TestRecoverGenerationsLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := recoverGenerationsEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body, want string
		code             int
	}{
		{recoverGenerationsPath, `{not json`, "invalid JSON", http.StatusBadRequest},
		{recoverGenerationsV1Path, `{not json`, "invalid JSON", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":"x"}`, "invalid JSON", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":[1]}`, "invalid JSON", http.StatusBadRequest},
		{recoverGenerationsPath, `{}`, "scope_ids is required and must name at least one wedged scope", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":[]}`, "scope_ids is required and must name at least one wedged scope", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":null}`, "scope_ids is required and must name at least one wedged scope", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":["s"],"reason":"proof"}`, "idempotency_key is required", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":["s"],"idempotency_key":"k"}`, "reason is required", http.StatusBadRequest},
		{recoverGenerationsPath, `{"scope_ids":["s"],"reason":"proof","idempotency_key":"k","all_scopes":true}`, "all_scopes cannot be combined with scope_ids", http.StatusBadRequest},
		{recoverGenerationsPath + "/", recoverGenerationsBody, "", http.StatusNotFound},
		{recoverGenerationsPath + "/x", recoverGenerationsBody, "", http.StatusNotFound},
		{recoverGenerationsPath, recoverGenerationsBody, "recover-generations idempotency claim failed", http.StatusInternalServerError},
		{recoverGenerationsPath, `{"scope_ids":["a","b"],"reason":"proof","idempotency_key":"k2"}`, "recover-generations idempotency claim failed", http.StatusInternalServerError},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("ON %s %q = %d %q, want core's %d with %q", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	req := httptest.NewRequest(http.MethodPost, recoverGenerationsPath, strings.NewReader(recoverGenerationsBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestRecoverGenerationsLaneOnInjectsSharedPrincipal pins the principal
// core's handler sees, and the deps the mount gets: the lane's own writer
// pool, a non-nil audit appender, and the lane instruments.
func TestRecoverGenerationsLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := recoverGenerationsEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := recoverGenerationsBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+recoverGenerationsPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, recoverGenerationsPath, recoverGenerationsBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationRecoverGenerations)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestRecoverGenerationsLaneOnUnconfigured pins every missing piece: each
// answers the local 503 with zero core contact, logs the piece, and never
// refuses the boot.
func TestRecoverGenerationsLaneOnUnconfigured(t *testing.T) {
	t.Parallel()

	incompatible := fixedProbe(coreserve.AdminMutationSchemaReport{}, nil)
	compatible := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	unknown := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true, Findings: []coreserve.AdminMutationSchemaFinding{{Kind: coreserve.AdminMutationFindingMigrationUnrecognized}}}, nil)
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
		mount       recoverGenerationsMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{recoverGenerationsWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + recoverGenerationsWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{recoverGenerationsAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + recoverGenerationsAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the recover_generations writer role: incompatible"},
		{name: "writer probe unknown", probe: unknown, wantMissing: "schema probe for the recover_generations writer role: unknown"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminRecoverGenerations failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := recoverGenerationsEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminRecoverGenerations
			}
			h, err := recoverGenerationsBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			recoverGenerationsWantUnconfigured(t, retireServe(h, recoverGenerationsPath, recoverGenerationsBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestRecoverGenerationsLaneCrossWiredMountFails pins the cross-wired-mount
// guard: mounting another operation's handler under the recover-generations
// wirer leaves the recover-generations route unanswered, so the ON test
// above would fail.
func TestRecoverGenerationsLaneCrossWiredMountFails(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := recoverGenerationsEnv("true", nil)
	h, err := recoverGenerationsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest, coreserve.MountAdminRefinalize)
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, recoverGenerationsPath, recoverGenerationsBody); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-wired mount = %d %q, want 404 on the recover-generations route", rec.Code, rec.Body.String())
	}
}

// TestRecoverGenerationsLaneRegistryMissRefusesBoot pins the only boot
// refusal: a pinned coreserve whose registry lists no recover-generations
// manifest. The error names the operation and its flag.
func TestRecoverGenerationsLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := recoverGenerationsEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := recoverGenerationsBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminRecoverGenerations)
	want := "eshu-api: admin mutation recover_generations (" + recoverGenerationsFlag + "): the pinned coreserve registry lists no recover_generations manifest"
	if err == nil || err.Error() != want {
		t.Fatalf("registry miss = %v, want %q", err, want)
	}
}

// TestRecoverGenerationsLaneOperationNamesAgree pins the cross-wired-mount
// guard at the name level: the host operation, the adminwrite pool family,
// and core's operation agree on "recover_generations", and the manifest row
// is the measured one (POST /api/v0/admin/recover-generations, audits true,
// 21 grant rows, exactly the fence DELETE tables, each table-level with no
// columns).
func TestRecoverGenerationsLaneOperationNamesAgree(t *testing.T) {
	t.Parallel()

	if string(api.AdminMutationRecoverGenerations) != "recover_generations" || string(coreserve.AdminMutationRecoverGenerations) != "recover_generations" {
		t.Fatalf("operation names = %q %q, want recover_generations recover_generations", string(api.AdminMutationRecoverGenerations), string(coreserve.AdminMutationRecoverGenerations))
	}
	manifest, ok := adminMutationManifest(coreserve.AdminMutationRecoverGenerations)
	if !ok {
		t.Fatal("coreserve lists no recover-generations manifest")
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/recover-generations" || !manifest.Audits || len(manifest.Grants) != 21 {
		t.Fatalf("recover-generations manifest = %s %s audits=%v grants=%d, want POST /api/v0/admin/recover-generations audits=true grants=21",
			manifest.Method, manifest.Path, manifest.Audits, len(manifest.Grants))
	}
	var deletes []string
	for _, g := range manifest.Grants {
		if g.Privilege != coreserve.AdminMutationPrivilegeDelete {
			continue
		}
		deletes = append(deletes, g.Table)
		if len(g.Columns) != 0 {
			t.Fatalf("DELETE row = %+v, want a table row with no columns", g)
		}
		if _, err := g.Statement("eshu_fixture_role"); err != nil {
			t.Fatalf("DELETE row Statement = %v, want a GRANT", err)
		}
	}
	want := []string{"fact_work_items", "graph_projection_phase_state", "shared_projection_acceptance"}
	if !reflect.DeepEqual(deletes, want) {
		t.Fatalf("DELETE tables = %v, want %v", deletes, want)
	}
}

// TestRecoverGenerationsLaneRollback pins OFF rollback after an ON boot:
// the same environment with the flag cleared serves today's forward again.
func TestRecoverGenerationsLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"recovered"}`)
	}))
	defer core.Close()
	onEnv := recoverGenerationsEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, recoverGenerationsPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := recoverGenerationsEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, recoverGenerationsPath, recoverGenerationsBody), retireServe(plain, recoverGenerationsPath, recoverGenerationsBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestRecoverGenerationsLaneBinaryProbeFailsClosed drives the real build():
// with the flag on and DSNs that point nowhere, the real probe cannot
// connect, the lane stays on the local 503, and core sees nothing.
func TestRecoverGenerationsLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(recoverGenerationsFlag, "true")
	t.Setenv(recoverGenerationsWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "recover_role", 1))
	t.Setenv(recoverGenerationsAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	recoverGenerationsWantUnconfigured(t, retireServe(handler, recoverGenerationsPath, recoverGenerationsBody))
}

// TestRecoverGenerationsLaneWirerDirectSeams pins the wirer's own guards:
// absent runtime seams and an Audit seam that returns neither an appender
// nor a missing piece are missing pieces, and an absent Instruments seam
// still mounts (emission off).
func TestRecoverGenerationsLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireRecoverGenerations(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireRecoverGenerations(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := recoverGenerationsEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationRecoverGenerations}); err != nil {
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
	if h, missing, err := wireRecoverGenerations(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
	manifest, _ := adminMutationManifest(coreserve.AdminMutationRecoverGenerations)
	if probedRole != "recover_generations writer" || !reflect.DeepEqual(probedGrants, manifest.Grants) {
		t.Fatalf("writer probe = %q over %d rows, want the recover_generations writer against core's recover-generations manifest (%d rows)", probedRole, len(probedGrants), len(manifest.Grants))
	}
}
