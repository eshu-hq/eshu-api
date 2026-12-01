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

// The dead-letter lane's environment names, as string literals: leaf files
// may not import internal/adminwrite (guarded in internal/adminwrite).
const (
	deadLetterPath              = "/api/v0/admin/dead-letter"
	deadLetterV1Path            = "/api/v1/admin/dead-letter"
	deadLetterFlag              = "ESHU_API_ADMIN_MUTATION_DEAD_LETTER_COMPUTE"
	deadLetterWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_DEAD_LETTER_DSN"
	deadLetterWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_DEAD_LETTER_MAX_CONNS"
	deadLetterAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	deadLetterAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"
	deadLetterBody              = `{"scope_id":"s","operator_note":"proof"}`
)

// deadLetterEnv is a writer and audit environment for the dead-letter lane
// with every lane flag cleared first, then the dead-letter flag set to
// flag. An empty extra value deletes the variable. Open never dials, so
// the unreachable host is never contacted at boot.
func deadLetterEnv(flag string, extra map[string]string) func(string) string {
	vars := map[string]string{}
	for _, op := range api.AdminMutationOps() {
		vars[api.AdminMutationComputeEnvVar(op)] = ""
	}
	for k, v := range map[string]string{
		deadLetterFlag:         flag,
		deadLetterWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "dead_letter_role", 1),
		deadLetterAuditDSNEnv:  strings.Replace(unreachableDSN, "%s", "audit_role", 1),
	} {
		vars[k] = v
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

// deadLetterBootWith boots the lanes over srv with a registry holding only
// the dead-letter wirer over manifestOf and mount, and returns the served
// chain and the boot error. Nothing package-level changes, so callers run
// in parallel.
func deadLetterBootWith(srv *api.Server, rt *adminMutationRuntime, getenv func(string) string, manifestOf deadLetterManifestFunc, mount deadLetterMountFunc) (http.Handler, error) {
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationDeadLetter: func(d adminMutationBootDeps) (http.Handler, []string, error) {
			return wireDeadLetterWith(d, manifestOf, mount)
		},
	}
	err := applyAdminMutationLanes(srv, getenv, wirers, rt.deps(), rt.log)
	return srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), err
}

// deadLetterWantUnconfigured fails t unless rec is the lane's local 503.
func deadLetterWantUnconfigured(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// deadLetterServe sends one shared-key dead-letter POST to path through h,
// with the optional Idempotency-Key header when key is non-empty.
func deadLetterServe(h http.Handler, path, body, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestDeadLetterLaneOffForwardsByteForByte pins the dark default: with the
// flag off and both DSNs set, the registered wirer never runs, no pool
// opens, and the route, its slash twin, and the v1 alias answer exactly
// what a server with no lane host step answers. An Idempotency-Key header
// crosses untouched OFF (the header, not a body key).
func TestDeadLetterLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "dead-letter")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"dead-lettered","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	getenv := deadLetterEnv("", nil)
	rt := passingRuntime(t, srv, getenv)
	lane := laneHandler(t, srv, rt, getenv)
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{deadLetterPath, deadLetterPath + "/", deadLetterV1Path} {
		want, got := retireServe(plain, path, deadLetterBody), retireServe(lane, path, deadLetterBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	// The optional header key crosses the OFF forward untouched: same
	// bytes in, same bytes out, forwarded to core.
	want, got := deadLetterServe(plain, deadLetterPath, deadLetterBody, "off-key-1"), deadLetterServe(lane, deadLetterPath, deadLetterBody, "off-key-1")
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
		t.Fatalf("keyed OFF = %d %v %q, want %d %v %q", got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
	}
	if coreHits.Load() != 8 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestDeadLetterLaneOnServesCoreHandlerLocally pins the configured ON lane
// over the production registry: core's own handler answers every
// validation status with zero core calls (each would be the guard's 503 or
// 403 without the shared context), the v1 alias is the lane, the slash
// twin and a subpath get the library mux's 404, and a non-shared
// credential gets the host 401.
func TestDeadLetterLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := deadLetterEnv("true", nil)
	h := laneHandler(t, srv, passingRuntime(t, srv, getenv), getenv)
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{deadLetterPath, `{not json`, http.StatusBadRequest},
		{deadLetterV1Path, `{not json`, http.StatusBadRequest},
		{deadLetterPath, `{}`, http.StatusBadRequest},
		{deadLetterPath, `{"failure_class":"retry_exhausted"}`, http.StatusBadRequest},
		{deadLetterPath + "/", deadLetterBody, http.StatusNotFound},
		{deadLetterPath + "/x", deadLetterBody, http.StatusNotFound},
	} {
		rec := retireServe(h, tc.path, tc.body)
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("ON %s %q = %d %q, want core's %d", tc.path, tc.body, rec.Code, rec.Body.String(), tc.code)
		}
	}
	// An invalid Idempotency-Key header is refused with core's 400, never
	// the lane's unconfigured 503 and never a silent keyless fall back.
	if rec := deadLetterServe(h, deadLetterPath, deadLetterBody, "   "); rec.Code != http.StatusBadRequest ||
		strings.Contains(rec.Body.String(), "unconfigured") {
		t.Fatalf("ON invalid header = %d %q, want core's 400", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, deadLetterPath, strings.NewReader(deadLetterBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
}

// TestDeadLetterLaneOnInjectsSharedPrincipal pins the principal core's
// handler sees, and the deps the mount gets: the lane's own writer pool, a
// non-nil audit appender, and the lane instruments. A mount error is a
// missing piece: the lane answers the local 503.
func TestDeadLetterLaneOnInjectsSharedPrincipal(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	getenv := deadLetterEnv("1", nil)
	rt := passingRuntime(t, srv, getenv)
	var (
		seen   coreserve.AuthContext
		seenOK bool
		got    coreserve.AdminMutationDeps
	)
	h, err := deadLetterBootWith(srv, rt, getenv, adminMutationManifest, func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+deadLetterPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	})
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if rec := retireServe(h, deadLetterPath, deadLetterBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationDeadLetter)
	if got.DB == nil || got.DB != writer || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}

	refused := func(*http.ServeMux, coreserve.AdminMutationDeps) error { return errors.New("mount refused") }
	srv2 := api.NewServer(core.URL, "key")
	h2, err := deadLetterBootWith(srv2, passingRuntime(t, srv2, getenv), getenv, adminMutationManifest, refused)
	if err != nil {
		t.Fatalf("mount refuse boot error = %v, want nil: a mount error never refuses the boot", err)
	}
	deadLetterWantUnconfigured(t, retireServe(h2, deadLetterPath, deadLetterBody))
}

// TestDeadLetterLaneOnUnconfigured pins every missing piece: each answers
// the local 503 with zero core contact, logs the piece, and never refuses
// the boot.
func TestDeadLetterLaneOnUnconfigured(t *testing.T) {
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
	cases := []struct {
		name        string
		env         map[string]string
		probe       adminMutationProbeFunc
		noAppender  bool
		wantMissing string
	}{
		{name: "writer dsn absent", env: map[string]string{deadLetterWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (" + deadLetterWriterDSNEnv + ")"},
		{name: "audit dsn absent", env: map[string]string{deadLetterAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (" + deadLetterAuditDSNEnv + ")"},
		{name: "writer probe incompatible", probe: probeFailsFor("writer"), wantMissing: "schema probe for the dead_letter writer role: incompatible"},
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
			getenv := deadLetterEnv("true", tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			h, err := deadLetterBootWith(srv, rt, getenv, adminMutationManifest, coreserve.MountAdminDeadLetter)
			if err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			deadLetterWantUnconfigured(t, retireServe(h, deadLetterPath, deadLetterBody))
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestDeadLetterLaneRegistryMissRefusesBoot pins the only boot refusal: a
// pinned coreserve whose registry lists no dead_letter manifest. The error
// names the operation and its flag.
func TestDeadLetterLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	getenv := deadLetterEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := deadLetterBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminDeadLetter)
	if err == nil || !strings.Contains(err.Error(), "dead_letter manifest") || !strings.Contains(err.Error(), deadLetterFlag) {
		t.Fatalf("registry miss = %v, want a boot refusal naming the manifest and %s", err, deadLetterFlag)
	}
}

// TestDeadLetterLaneRollback pins OFF rollback after an ON boot: the same
// environment with the flag cleared serves today's forward again.
func TestDeadLetterLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"dead-lettered"}`)
	}))
	defer core.Close()
	onEnv := deadLetterEnv("true", nil)
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, onEnv), onEnv)
	if rec := retireServe(on, deadLetterPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offEnv := deadLetterEnv("false", nil)
	offSrv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, offSrv, offEnv)
	off := laneHandler(t, offSrv, rt, offEnv)
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := retireServe(off, deadLetterPath, deadLetterBody), retireServe(plain, deadLetterPath, deadLetterBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
	if rt.pools != nil {
		t.Fatal("rollback opened a pool")
	}
}

// TestDeadLetterLaneBinaryProbeFailsClosed drives the real build(): with
// the flag on and DSNs that point nowhere, the real probe cannot connect,
// the lane stays on the local 503, and core sees nothing.
func TestDeadLetterLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(deadLetterFlag, "true")
	t.Setenv(retireFlag, "")
	t.Setenv(replayFlag, "")
	t.Setenv(reopenFlag, "")
	t.Setenv(deadLetterWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "dead_letter_role", 1))
	t.Setenv(deadLetterAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	deadLetterWantUnconfigured(t, retireServe(handler, deadLetterPath, deadLetterBody))
}

// TestDeadLetterLaneWirerDirectSeams pins the wirer's own guards: absent
// runtime seams and an Audit seam that returns neither an appender nor a
// missing piece are missing pieces, and an absent Instruments seam still
// mounts (emission off).
func TestDeadLetterLaneWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireDeadLetter(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	if h, missing, err := wireDeadLetter(deps); err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}

	getenv := deadLetterEnv("true", nil)
	rt := passingRuntime(t, api.NewServer("http://core.invalid", "key"), getenv)
	if err := rt.prepare([]api.AdminMutationOp{api.AdminMutationDeadLetter}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	d := rt.deps()
	d.Instruments = nil
	if h, missing, err := wireDeadLetter(d); err != nil || h == nil || len(missing) != 0 {
		t.Fatalf("nil instruments seam = %v %v %v, want a mounted lane", h, missing, err)
	}
}
