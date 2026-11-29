// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	ackPath  = "/api/v0/admin/collector-failures/acknowledge"
	ackAlias = "/api/v1/admin/collector-failures/acknowledge"
	ackFlag  = "ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE"
	ackBody  = `{"collector_kind":"security_alert","instance_id":"inst","scope_id":"scope","reason":"expected","idempotency_key":"k1"}`

	// The lane's writer pool variables. Test files spell them out: only the
	// allowlisted boot files import internal/adminwrite.
	ackWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_DSN"
	ackWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_MAX_CONNS"
)

// ackLaneEnv is a writer and audit environment for the acknowledge lane
// only. Open never dials, so the unreachable host is never contacted.
func ackLaneEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		ackWriterDSNEnv:   strings.Replace(unreachableDSN, "%s", "ack_role", 1),
		retireAuditDSNEnv: strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// ackWithFlag sets the acknowledge lane flag over getenv.
func ackWithFlag(getenv func(string) string, on string) func(string) string {
	return func(k string) string {
		if k == ackFlag {
			return on
		}
		return getenv(k)
	}
}

// ackServe sends one shared-key acknowledge POST to path through h.
func ackServe(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// ackAuditRecorder is a governance audit appender that records the reason
// codes core's handler appends.
type ackAuditRecorder struct {
	mu      sync.Mutex
	reasons []string
}

func (r *ackAuditRecorder) Append(_ context.Context, events []coreserve.GovernanceAuditEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range events {
		r.reasons = append(r.reasons, e.ReasonCode)
	}
	return nil
}

func (r *ackAuditRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.reasons...)
}

// ackRecordingRuntime is passingRuntime with the audit appender replaced
// by a recorder, so the reason codes core appends are observable, and the
// boot log captured.
func ackRecordingRuntime(t *testing.T, srv *api.Server, getenv func(string) string) (*adminMutationRuntime, *ackAuditRecorder, *bytes.Buffer) {
	t.Helper()
	rec := &ackAuditRecorder{}
	rt := passingRuntime(t, srv, getenv)
	log, logs := bootLog()
	rt.log = log
	rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return rec }
	return rt, rec, logs
}

// TestCollectorFailuresAcknowledgeLaneOnServesCoreHandlerLocally pins the
// configured ON lane: core's own handler runs behind its shared-principal
// guard with zero core calls. Every request here is refused before core's
// store is reached, so the refusal bodies and the reason codes the lane's
// appender receives are core's; the slash twin and a subpath get the
// library mux's 404, and a non-shared credential the host 401.
func TestCollectorFailuresAcknowledgeLaneOnServesCoreHandlerLocally(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	rt, audit, logs := ackRecordingRuntime(t, srv, ackLaneEnv(nil))
	h := laneHandler(t, srv, rt, ackWithFlag(ackLaneEnv(nil), "true"))
	for _, tc := range []struct {
		name, path, body, want string
		code                   int
	}{
		{"bad json", ackPath, `{not json`, "invalid JSON", http.StatusBadRequest},
		{"bad json alias", ackAlias, `{not json`, "invalid JSON", http.StatusBadRequest},
		{"missing ids", ackPath, `{"reason":"r","idempotency_key":"k"}`, "collector_kind, instance_id, and scope_id are required", http.StatusBadRequest},
		{"missing key", ackPath, `{"collector_kind":"security_alert","instance_id":"i","scope_id":"s","reason":"r"}`, "idempotency_key is required", http.StatusBadRequest},
		{"slash twin", ackPath + "/", ackBody, "404 page not found", http.StatusNotFound},
		{"subpath", ackPath + "/x", ackBody, "404 page not found", http.StatusNotFound},
	} {
		rec := ackServe(h, tc.path, tc.body)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("ON %s = %d %q, want %d containing %q; boot log:\n%s", tc.name, rec.Code, rec.Body.String(), tc.code, tc.want, logs.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, ackPath, strings.NewReader(ackBody))
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", rec.Code)
	}
	want := "ack_refused_invalid_request,ack_refused_missing_idempotency_key"
	if got := strings.Join(audit.got(), ","); got != want {
		t.Fatalf("audit reasons = %q, want %q (bad JSON, 404 and 401 stay silent)", got, want)
	}
}

// TestCollectorFailuresAcknowledgeLaneOffForwardsByteForByte pins the dark
// default: with the flag off the registered wirer never runs, no pool
// opens, and the route, its slash twin and the /api/v1 alias answer
// exactly what a server with no lane host step answers.
func TestCollectorFailuresAcknowledgeLaneOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Core", "acknowledge")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"acknowledged","echo":`+string(body)+`}`)
	}))
	defer core.Close()

	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	srv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, srv, ackLaneEnv(nil))
	lane := laneHandler(t, srv, rt, ackWithFlag(ackLaneEnv(nil), ""))
	if rt.pools != nil || rt.b.adminMutation != nil {
		t.Fatal("flag off must open no pool")
	}
	for _, path := range []string{ackPath, ackPath + "/", ackAlias} {
		want, got := ackServe(plain, path, ackBody), ackServe(lane, path, ackBody)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) {
			t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("core hits = %d, want every OFF request forwarded", coreHits.Load())
	}
}

// TestCollectorFailuresAcknowledgeLaneOnInjectsSharedPrincipal pins the
// principal core's handler sees and the deps the mount gets: the lane's
// own writer pool, a non-nil audit appender, and the lane instruments. It
// swaps the mount seam, so it does not run in parallel.
func TestCollectorFailuresAcknowledgeLaneOnInjectsSharedPrincipal(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, srv, ackLaneEnv(nil))
	var seen coreserve.AuthContext
	var seenOK bool
	var got coreserve.AdminMutationDeps
	prev := mountCollectorFailuresAcknowledge
	mountCollectorFailuresAcknowledge = func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
		got = deps
		mux.HandleFunc("POST "+ackPath, func(w http.ResponseWriter, r *http.Request) {
			seen, seenOK = coreserve.AuthContextFromContext(r.Context())
			w.WriteHeader(http.StatusAccepted)
		})
		return nil
	}
	t.Cleanup(func() { mountCollectorFailuresAcknowledge = prev })
	h := laneHandler(t, srv, rt, ackWithFlag(ackLaneEnv(nil), "1"))
	if rec := ackServe(h, ackPath, ackBody); rec.Code != http.StatusAccepted {
		t.Fatalf("ON = %d %q, want the mounted handler", rec.Code, rec.Body.String())
	}
	if !seenOK || seen.Mode != coreserve.AuthModeShared || seen.SubjectClass != "shared_token" || !seen.AllScopes {
		t.Fatalf("auth context = %+v (ok %v), want Mode shared, SubjectClass shared_token, AllScopes", seen, seenOK)
	}
	writer, _ := rt.writer(api.AdminMutationCollectorFailuresAcknowledge)
	if got.DB != writer || got.DB == nil || got.Audit == nil || got.Instruments == nil || got.Instruments != rt.instruments() {
		t.Fatalf("mount deps = %+v, want the lane writer pool, an audit appender, and the lane instruments", got)
	}

	// A mount error is a missing piece: the lane answers the local 503.
	mountCollectorFailuresAcknowledge = func(*http.ServeMux, coreserve.AdminMutationDeps) error { return errors.New("mount refused") }
	srv2 := api.NewServer(core.URL, "key")
	rt2, _, logs := ackRecordingRuntime(t, srv2, ackLaneEnv(nil))
	h2 := laneHandler(t, srv2, rt2, ackWithFlag(ackLaneEnv(nil), "1"))
	if rec := ackServe(h2, ackPath, ackBody); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("mount error = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "operation mount (coreserve.MountAdminCollectorFailuresAcknowledge failed)") {
		t.Fatalf("logs = %s, want the mount piece", logs.String())
	}
}

// TestCollectorFailuresAcknowledgeLaneOnUnconfigured pins every missing
// piece: each answers the local 503 with zero core contact, logs the
// piece, and never refuses the boot.
func TestCollectorFailuresAcknowledgeLaneOnUnconfigured(t *testing.T) {
	t.Parallel()

	incompatible := fixedProbe(coreserve.AdminMutationSchemaReport{}, nil)
	compatible := fixedProbe(coreserve.AdminMutationSchemaReport{LedgerRead: true}, nil)
	// The probe seam (adminMutationProbeFunc) receives the pool and the
	// grants, not the role name, so the failing role is told apart by what
	// it probes: only the audit role's grants include governance_audit_events
	// (TestCollectorFailuresAcknowledgeManifestPin pins that the writer
	// manifest grants nothing there). The role name each missing piece
	// carries comes from the wirer and is asserted in wantMissing, so a
	// swapped role fails the Contains check. A grant row count would make
	// both probes fail the day the two counts match.
	incompatibleFor := func(audit bool) adminMutationProbeFunc {
		return func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
			isAudit := false
			for _, g := range grants {
				isAudit = isAudit || g.Table == "governance_audit_events"
			}
			if isAudit == audit {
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
		{name: "writer dsn absent", env: map[string]string{ackWriterDSNEnv: ""}, probe: compatible, wantMissing: "writer pool (ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_DSN)"},
		{name: "audit dsn absent", env: map[string]string{retireAuditDSNEnv: ""}, probe: compatible, wantMissing: "audit pool (ESHU_API_ADMIN_WRITE_AUDIT_DSN)"},
		{name: "writer probe incompatible", probe: incompatibleFor(false), wantMissing: "schema probe for the collector_failures_acknowledge writer role: incompatible"},
		{name: "audit probe incompatible", probe: incompatibleFor(true), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "probe failure", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("dial")), wantMissing: "failed (reason=failed)"},
		{name: "no audit appender", probe: compatible, noAppender: true, wantMissing: "governance audit appender"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			getenv := ackLaneEnv(tc.env)
			rt := passingRuntime(t, srv, getenv)
			log, logs := bootLog()
			rt.log = log
			rt.probe = tc.probe
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			h := laneHandler(t, srv, rt, ackWithFlag(getenv, "true"))
			rec := ackServe(h, ackPath, ackBody)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
			}
			if !strings.Contains(logs.String(), "admin mutation lane is on but unconfigured") || !strings.Contains(logs.String(), tc.wantMissing) {
				t.Fatalf("logs = %s, want the missing piece %q", logs.String(), tc.wantMissing)
			}
		})
	}
}

// TestCollectorFailuresAcknowledgeLaneRollback pins OFF rollback after an
// ON boot: the same environment with the flag cleared forwards again.
func TestCollectorFailuresAcknowledgeLaneRollback(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"acknowledged"}`)
	}))
	defer core.Close()
	onSrv := api.NewServer(core.URL, "key")
	on := laneHandler(t, onSrv, passingRuntime(t, onSrv, ackLaneEnv(nil)), ackWithFlag(ackLaneEnv(nil), "true"))
	if rec := ackServe(on, ackPath, `{not json`); rec.Code != http.StatusBadRequest || coreHits.Load() != 0 {
		t.Fatalf("ON = %d with core hits %d, want core's local 400", rec.Code, coreHits.Load())
	}
	offSrv := api.NewServer(core.URL, "key")
	off := laneHandler(t, offSrv, passingRuntime(t, offSrv, ackLaneEnv(nil)), ackWithFlag(ackLaneEnv(nil), "false"))
	plain := api.NewServer(core.URL, "key").Handler(api.V0SunsetFromEnv(func(string) string { return "" }))
	got, want := ackServe(off, ackPath, ackBody), ackServe(plain, ackPath, ackBody)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || !headersEqual(got.Header(), want.Header()) || coreHits.Load() != 2 {
		t.Fatalf("rollback = %d %q, want %d %q forwarded (core hits %d)", got.Code, got.Body, want.Code, want.Body, coreHits.Load())
	}
}

// TestCollectorFailuresAcknowledgeLaneBinaryProbeFailsClosed drives the
// real build(): with the flag on and DSNs that point nowhere, the real
// probe cannot connect, the lane stays on the local 503, and core sees
// nothing.
func TestCollectorFailuresAcknowledgeLaneBinaryProbeFailsClosed(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(ackFlag, "true")
	t.Setenv(ackWriterDSNEnv, strings.Replace(unreachableDSN, "%s", "ack_role", 1))
	t.Setenv(retireAuditDSNEnv, strings.Replace(unreachableDSN, "%s", "audit_role", 1))
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	handler, err := testHandler(t, newServer(core.URL, "key", slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("build() error = %v, want nil: a failed probe never refuses the boot", err)
	}
	rec := ackServe(handler, ackPath, ackBody)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("ON with unreachable pools = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestCollectorFailuresAcknowledgeWirerDirectSeams pins the wirer's own
// guards: absent runtime seams and an Audit seam that returns neither an
// appender nor a missing piece are missing pieces, and the writer probe
// never runs without a writer pool.
func TestCollectorFailuresAcknowledgeWirerDirectSeams(t *testing.T) {
	t.Parallel()

	if h, missing, err := wireCollectorFailuresAcknowledge(adminMutationBootDeps{}); err != nil || h != nil || len(missing) != 1 {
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
	h, missing, err := wireCollectorFailuresAcknowledge(deps)
	if err != nil || h != nil || strings.Join(missing, "; ") != "writer pool; governance audit appender" {
		t.Fatalf("nil appender = %v %v %v, want the writer and appender pieces", h, missing, err)
	}
}

// TestCollectorFailuresAcknowledgeLaneCoexistsWithRetire pins that one
// lane's flag never moves the other route: the acknowledge flag alone
// leaves the retire route forwarding and opens no retire pool, and both
// flags on open both writer pools beside one audit pool.
func TestCollectorFailuresAcknowledgeLaneCoexistsWithRetire(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"count":0}`)
	}))
	defer core.Close()
	env := laneEnv(map[string]string{ackWriterDSNEnv: strings.Replace(unreachableDSN, "%s", "ack_role", 1)})

	srv := api.NewServer(core.URL, "key")
	rt := passingRuntime(t, srv, env)
	h := laneHandler(t, srv, rt, ackWithFlag(env, "true"))
	if rec := ackServe(h, ackPath, `{not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("ack ON = %d %q, want core's local 400", rec.Code, rec.Body.String())
	}
	if rec := retireServe(h, retirePath, retireBody); rec.Code != http.StatusOK || coreHits.Load() != 1 {
		t.Fatalf("retire with only the ack flag = %d (core hits %d), want the forward", rec.Code, coreHits.Load())
	}
	if db, _ := rt.writer(retireOp); db != nil {
		t.Fatal("the ack flag alone opened the retire writer pool")
	}

	both := api.NewServer(core.URL, "key")
	rtBoth := passingRuntime(t, both, env)
	hBoth := laneHandler(t, both, rtBoth, withFlag(ackWithFlag(env, "true"), "true"))
	for _, tc := range []struct{ path, body string }{{ackPath, `{not json`}, {retirePath, `{not json`}} {
		if rec := ackServe(hBoth, tc.path, tc.body); rec.Code != http.StatusBadRequest {
			t.Fatalf("both ON %s = %d %q, want core's local 400", tc.path, rec.Code, rec.Body.String())
		}
	}
	ackDB, _ := rtBoth.writer(api.AdminMutationCollectorFailuresAcknowledge)
	retireDB, _ := rtBoth.writer(retireOp)
	_, auditOK := rtBoth.pools.AuditDB()
	ackOK, retireOK := ackDB != nil, retireDB != nil
	if !ackOK || !retireOK || !auditOK || ackDB == retireDB || coreHits.Load() != 1 {
		t.Fatalf("both ON pools ack=%v retire=%v audit=%v (core hits %d), want all three and no forward", ackOK, retireOK, auditOK, coreHits.Load())
	}
	if names := strings.Join(closerNames(rtBoth.b), ","); strings.Count(names, adminMutationPoolsCloser) != 1 {
		t.Fatalf("closers = %s, want one admin mutation pools closer", names)
	}
}

// TestCollectorFailuresAcknowledgeManifestPin pins the registry row the
// wirer probes against at the pinned coreserve: one operation name across
// the host and core; the route; audits on; 9 rows and 59
// column units; and no unit on the columns and tables the record keeps
// outside the role. A coreserve bump that changes the manifest fails here,
// so the design record and the live proof are read again.
func TestCollectorFailuresAcknowledgeManifestPin(t *testing.T) {
	t.Parallel()

	// The pool family name is pinned to the api name by
	// TestAdminMutationOperationNamesAgree.
	names := []string{
		string(api.AdminMutationCollectorFailuresAcknowledge),
		string(coreserve.AdminMutationCollectorFailuresAcknowledge),
	}
	for _, n := range names {
		if n != "collector_failures_acknowledge" {
			t.Fatalf("operation names (api, coreserve) = %q, want one name", names)
		}
	}
	m, ok := adminMutationManifest(coreserve.AdminMutationCollectorFailuresAcknowledge)
	if !ok {
		t.Fatal("the pinned coreserve registry lists no collector_failures_acknowledge manifest")
	}
	if got := m.Method + " " + m.Path; got != "POST "+ackPath || !m.Audits {
		t.Fatalf("manifest route = %q audits %v, want POST %s with audits", got, m.Audits, ackPath)
	}
	units := 0
	for _, g := range m.Grants {
		units += max(1, len(g.Columns))
		if g.Table == "governance_audit_events" {
			t.Errorf("writer manifest grants %s on governance_audit_events", g.Privilege)
		}
		for _, c := range g.Columns {
			switch c {
			case "configuration", "last_failure_message", "last_failure_status_code":
				t.Errorf("writer manifest grants %s(%s) on %s", g.Privilege, c, g.Table)
			}
		}
	}
	if len(m.Grants) != 9 || units != 59 {
		t.Fatalf("manifest = %d rows, %d units; want 9 rows, 59 units", len(m.Grants), units)
	}
}
