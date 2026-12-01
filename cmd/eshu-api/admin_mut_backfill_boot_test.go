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

// The backfill lane's environment names, as string literals: leaf files may
// not import internal/adminwrite (guarded in internal/adminwrite).
const (
	backfillPath              = "/api/v0/admin/backfill"
	backfillV1Path            = "/api/v1/admin/backfill"
	backfillFlag              = "ESHU_API_ADMIN_MUTATION_BACKFILL_COMPUTE"
	backfillWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_BACKFILL_DSN"
	backfillWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_BACKFILL_MAX_CONNS"
	backfillBody              = `{"scope_id":"s","generation_id":"g","operator_note":"proof"}`
)

// backfillEnv is a writer and audit environment for the backfill lane with
// the flag set to flag. An empty extra value deletes the variable. Open
// never dials, so the unreachable host is never contacted at boot.
func backfillEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{
		backfillFlag:         flag,
		backfillWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "backfill_role", 1),
		retireAuditDSNEnv:    strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// backfillBootWith boots the lanes over srv with a registry holding only
// the backfill wirer over manifestOf and mount, and returns the served chain
// and the boot error. Nothing package-level changes, so callers run in
// parallel.
func backfillBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf backfillManifestFunc, mount backfillMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationBackfill: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireBackfillWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// backfillWantUnconfigured fails t unless rec is the lane's local 503.
func backfillWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// backfillServe sends one shared-key backfill POST to path through h,
// carrying keys as the Idempotency-Key header values (nil sends none, one
// empty string sends a blank).
func backfillServe(h http.Handler, path string, keys []string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	for _, k := range keys {
		req.Header.Add("Idempotency-Key", k)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestBackfillLaneOffForwardsByteForByte pins the dark default: with the
// flag off and both DSNs set, the registered wirer never runs, no pool
// opens, and the route, its slash twin, and the v1 alias answer exactly
// what a server with no lane host step answers. The optional
// Idempotency-Key header reaches core verbatim: absent, one value, blank,
// and repeated all compare byte for byte.
func TestBackfillLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "backfill")
		w.Header().Set("X-Key", strings.Join(r.Header.Values("Idempotency-Key"), ","))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"accepted","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := backfillEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	keySets := [][]string{nil, {"k1"}, {""}, {"a", "b"}}
	for _, path := range []string{backfillPath, backfillPath + "/", backfillV1Path} {
		for _, keys := range keySets {
			want, got := backfillServe(plain, path, keys, backfillBody), backfillServe(lane, path, keys, backfillBody)
			if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
				t.Fatalf("%s keys %q OFF = %d %v %q, want %d %v %q", path, keys, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
			}
		}
	}
	if coreHits.Load() != int64(2*3*len(keySets)) {
		t.Fatalf("core hits = %d, want every OFF request forwarded (plain and lane)", coreHits.Load())
	}
}

// TestBackfillLaneOnServesCoreHandlerLocally pins the configured ON lane
// over the production registry: core's own handler answers every validation
// status with zero core calls (each would be the guard's 503 or 403
// without the shared context), the v1 alias is the lane, the slash twin and
// a subpath get the library mux's 404, a full valid body reaches core's
// store (the unreachable pool answers core's 500, never the lane's
// unconfigured 503), the optional Idempotency-Key header reaches core's
// handler (a keyed valid body fails at core's claim, an invalid header at
// core's 400), and a non-shared credential gets the host 401.
func TestBackfillLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := backfillEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body string
		keys       []string
		code       int
		want       string
	}{
		{backfillPath, `{not json`, nil, http.StatusBadRequest, ""},
		{backfillV1Path, `{not json`, nil, http.StatusBadRequest, ""},
		{backfillPath, `{}`, nil, http.StatusBadRequest, "at least one selector is required"},
		{backfillPath, `{"operator_note":"only"}`, nil, http.StatusBadRequest, "at least one selector is required"},
		{backfillPath, backfillBody, nil, http.StatusInternalServerError, "backfill request failed"},
		{backfillPath, backfillBody, []string{"k1"}, http.StatusInternalServerError, "backfill idempotency claim failed"},
		{backfillPath, backfillBody, []string{""}, http.StatusBadRequest, "Idempotency-Key must be a single value"},
		{backfillPath, backfillBody, []string{"a", "b"}, http.StatusBadRequest, "Idempotency-Key must be a single value"},
		{backfillPath + "/", backfillBody, nil, http.StatusNotFound, ""},
		{backfillPath + "/x", backfillBody, nil, http.StatusNotFound, ""},
	} {
		rec := backfillServe(h, tc.path, tc.keys, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("ON %s keys %q %q = %d %q, want core's %d with %q", tc.path, tc.keys, tc.body, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	req := httptest.NewRequest(http.MethodPost, backfillPath, strings.NewReader(backfillBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestBackfillLaneOnInjectsSharedPrincipal pins the principal core's
// handler sees, and the deps the mount gets: the lane's own writer pool, a
// non-nil audit appender, and the lane instruments.
func TestBackfillLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := backfillEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := backfillBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+backfillPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := backfillServe(h, backfillPath, nil, backfillBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationBackfill)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}
}

// TestBackfillLaneOnUnconfigured pins every missing piece: each answers the
// local 503 with zero core contact, logs the piece, and never refuses the
// boot.
func TestBackfillLaneOnUnconfigured(t *testing.T) {
	t.Parallel()

	incompatible := fixedProbe(coreserve.AdminMutationSchemaReport{}, nil)
	compatible := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	unknown := fixedProbe(coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsExpected: 398, MigrationsUnrecognized: 1,
		Findings: []coreserve.AdminMutationSchemaFinding{
			{Kind: coreserve.AdminMutationFindingMigrationUnrecognized, Migration: "399_new.sql"},
		},
	}, nil)
	inputRefused := fixedProbe(coreserve.AdminMutationSchemaReport{}, coreserve.ErrAdminMutationSchemaProbeInput)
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
		mount       backfillMountFunc
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{backfillWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + backfillWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{retireAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + retireAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the backfill writer role: incompatible"},
		{name: "audit probe incompatible", probe: probeFailsFor("audit"), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "writer probe unknown", probe: func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
			if reflect.DeepEqual(grants, auditGrants) {
				return compatible(ctx, db, grants)
			}
			return unknown(ctx, db, grants)
		}, wantMissing: "schema probe for the backfill writer role: unknown"},
		{name: "writer probe input refused", probe: func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
			if reflect.DeepEqual(grants, auditGrants) {
				return compatible(ctx, db, grants)
			}
			return inputRefused(ctx, db, grants)
		}, wantMissing: "schema probe for the backfill writer role: failed (reason=input)"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
		{name: "mount error", probe: compatible, mount: refused, wantMissing: "operation mount (coreserve.MountAdminBackfill failed)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := backfillEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			mount := tc.mount
			if mount == nil {
				mount = coreserve.MountAdminBackfill
			}
			h, err := backfillBootWith(srv, rt, getenv, adminMutationManifest, mount)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			backfillWantUnconfigured(t, backfillServe(h, backfillPath, nil, backfillBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestBackfillLaneRegistryMissRefusesBoot pins the only boot refusal: a
// pinned coreserve whose registry lists no backfill manifest. The error
// names the operation and its flag.
func TestBackfillLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := backfillEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := backfillBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminBackfill)
	want := "eshu-api: admin mutation backfill (" + backfillFlag + "): the pinned coreserve registry lists no backfill manifest"
	if err == nil || err.Error() != want {
		t.Fatalf("registry miss = %v, want %q", err, want)
	}
}

// TestBackfillLaneOperationNamesAgree pins the cross-wired-mount guard: the
// host operation, core's operation, and the manifest row agree on
// "backfill", and the row is the measured one (POST
// /api/v0/admin/backfill, audits, five grant rows), so mounting another
// operation's handler under this wirer fails the ON test.
func TestBackfillLaneOperationNamesAgree(t *testing.T) {
	t.Parallel()

	if string(api.AdminMutationBackfill) != "backfill" || string(coreserve.AdminMutationBackfill) != "backfill" {
		t.Fatalf("operation names = %q %q, want backfill backfill", string(api.AdminMutationBackfill), string(coreserve.AdminMutationBackfill))
	}
	manifest, ok := adminMutationManifest(coreserve.AdminMutationBackfill)
	if !ok {
		t.Fatal("coreserve lists no backfill manifest")
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/backfill" || !manifest.Audits || len(manifest.Grants) != 5 {
		t.Fatalf("backfill manifest = %s %s audits=%v grants=%d, want POST /api/v0/admin/backfill audits=true grants=5",
			manifest.Method, manifest.Path, manifest.Audits, len(manifest.Grants))
	}
}

// TestBackfillLaneRollback pins OFF rollback after an ON boot: the same
// environment with the flag cleared serves today's forward again.
func TestBackfillLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"accepted"}`)
	}))
	defer core.Close()
	onEnv := backfillEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := backfillServe(on, backfillPath, nil, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := backfillEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := backfillServe(off, backfillPath, nil, backfillBody), backfillServe(plain, backfillPath, nil, backfillBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestBackfillLaneBinaryProbeFailsClosed drives the real build(): with the
// flag on and DSNs that point nowhere, the real probe cannot connect, the
// lane stays on the local 503, and core sees nothing.
func TestBackfillLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	for _, op := range api.AdminMutationOps() {
		t.Setenv(api.AdminMutationComputeEnvVar(op), "")
	}
	t.Setenv(backfillFlag, "true")
	t.Setenv(backfillWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "backfill_role", 1))
	t.Setenv(retireAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	backfillWantUnconfigured(t, backfillServe(handler, backfillPath, nil, backfillBody))
}

// TestBackfillLaneWirerDirectSeams pins the wirer's own guards: absent
// runtime seams and an Audit seam that returns neither an appender nor a
// missing piece are missing pieces, and an absent Instruments seam still
// mounts (emission off).
func TestBackfillLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireBackfill(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireBackfill(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := backfillEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationBackfill}); err != nil {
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
	if h, missing, err := wireBackfill(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
	manifest, _ := adminMutationManifest(coreserve.AdminMutationBackfill)
	if probedRole != "backfill writer" || !reflect.DeepEqual(probedGrants, manifest.Grants) {
		t.Fatalf("writer probe = %q over %d rows, want the backfill writer against core's backfill manifest (%d rows)", probedRole, len(probedGrants), len(manifest.Grants))
	}
}
