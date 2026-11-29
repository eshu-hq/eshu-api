// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Collector-failures flag-gated lane matrix (satellite
// eshu-hq/eshu-api#322): the flag, the OFF rollback, the zero-core
// census claim, the ON success path, core's answer order, the store
// verdicts, the gate matrix, and the terminal selector. Telemetry lives
// in api/terminal_failure_reads_observe_test.go and the P-READ/P-FLOW
// proofs in api/collector_failures_proof_test.go.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// TestCollectorFailuresComputeFlagParses pins the flag forms: "1" or
// "true" in any case and padding switch it on; anything else, including
// the sibling compute flags, leaves it off.
func TestCollectorFailuresComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CollectorFailuresQueryComputeEnvVar != "ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE" {
		t.Fatalf("flag name = %q", CollectorFailuresQueryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CollectorFailuresQueryComputeEnabled(func(key string) string {
			if key == CollectorFailuresQueryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CollectorFailuresQueryComputeEnabled(only) {
			t.Errorf("%s must not enable the collector-failures lane", sibling)
		}
	}
	t.Setenv(CollectorFailuresQueryComputeEnvVar, "")
	if CollectorFailuresQueryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCollectorFailuresOffRollbackRelaysByteForByte pins the OFF lane:
// with the flag off a shared-key call forwards to core and relays core
// bytes, with a store wired and zero store calls; ON answers locally;
// off again restores the same bytes.
func TestCollectorFailuresOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
	srv, handler, core, counter := collectorFailuresServer(t, store, nil)
	srv.WithCollectorFailuresCompute(false)

	off := serveCollectorFailures(handler, adminCollectorFailuresQueryPath, collectorFailuresBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || store.callCount() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, store calls %d; want 1, 1, 0", core.hits, counter.Calls(), store.callCount())
	}
	if core.lastBody != collectorFailuresBody || core.lastMethod != http.MethodPost {
		t.Errorf("OFF relay sent %s %q, want the caller's POST body", core.lastMethod, core.lastBody)
	}

	srv.WithCollectorFailuresCompute(true)
	if on := serveCollectorFailures(handler, adminCollectorFailuresQueryPath, collectorFailuresBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit", on.Code, core.hits)
	}

	srv.WithCollectorFailuresCompute(false)
	back := serveCollectorFailures(handler, adminCollectorFailuresQueryPath, collectorFailuresBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || store.callCount() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, store calls %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, store.callCount())
	}
}

// TestCollectorFailuresCensus is the static half of the zero-core
// claim: the ON closure reaches no core sink for the shared-key class.
func TestCollectorFailuresCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/admin/collector-failures/query", Handler: "Server.serveAdminCollectorFailuresLocal", Credential: "shared-key"},
	})
}

// TestCollectorFailuresOnServesPageLocally pins the ON success path on
// every spelling the wave gate carries: the apilib page bytes, the
// trimmed kind and instance with the raw limit and cursor reaching the
// store under a deadline no later than the 30 s budget, and no core
// contact.
func TestCollectorFailuresOnServesPageLocally(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
	_, handler, core, counter := collectorFailuresServer(t, store, nil)
	want := apilibCollectorFailuresAnswer(&fakeCollectorFailureStore{page: collectorFailuresTestPage()}, collectorFailuresBody)
	if !strings.Contains(want.Body.String(), `"next_cursor":"s1"`) {
		t.Fatalf("reference body = %q", want.Body.String())
	}
	for _, target := range []string{
		"/api/v0/admin/collector-failures/query",
		"/api/v1/admin/collector-failures/query",
		"/api/v0/admin/collector-failures/query/",
	} {
		start := time.Now()
		rec := serveCollectorFailures(handler, target, collectorFailuresBody, "")
		if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q\nwant 200 %q", target, rec.Code, rec.Body.String(), want.Body.String())
		}
		if got, wantType := rec.Header().Get("Content-Type"), want.Header().Get("Content-Type"); got != wantType {
			t.Errorf("%s: Content-Type = %q, want %q", target, got, wantType)
		}
		if store.deadline.IsZero() || store.deadline.After(start.Add(CollectorFailuresRequestBudget+time.Second)) {
			t.Errorf("%s: store deadline %v, want one inside the %v budget", target, store.deadline, CollectorFailuresRequestBudget)
		}
	}
	wantFilter := apilibadmin.TerminalFailureListFilter{CollectorKind: "jira", InstanceID: "inst-1", Limit: 1, Cursor: " s0 "}
	if !reflect.DeepEqual(store.filters[0], wantFilter) {
		t.Errorf("filter = %+v, want %+v", store.filters[0], wantFilter)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "collector-failures ON success")
	if CollectorFailuresRequestBudget != dispatchTimeout {
		t.Errorf("budget %v, want the relay dispatch timeout %v", CollectorFailuresRequestBudget, dispatchTimeout)
	}
}

// TestCollectorFailuresOnCoreOrder pins core's answer order on the ON
// lane in both Accept shapes, with the bytes apilib writes: bad JSON 400
// before the 403, the 403 with core's text before the field 400, the
// field 400 for an allowed caller, and the nil-store 503 first of all.
// None reaches the store.
func TestCollectorFailuresOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		store   bool
		allowed bool
		body    string
		status  int
		detail  string
	}{
		{"bad JSON before deny", true, false, `{"collector_kind":`, http.StatusBadRequest, ""},
		{"deny before fields", true, false, `{}`, http.StatusForbidden, "listing collector terminal failures requires an admin (all-scopes) token"},
		{"fields for an allowed caller", true, true, `{"collector_kind":" "}`, http.StatusBadRequest, "collector_kind and instance_id are required"},
		{"nil store first", false, false, `{"collector_kind":`, http.StatusServiceUnavailable, "collector terminal failure acknowledgement is not configured"},
	} {
		for _, accept := range []string{"", "application/json", EnvelopeMIME} {
			store := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
			var wired apilibadmin.CollectorFailureStore
			if tc.store {
				wired = store
			}
			srv, _, _, _ := collectorFailuresServer(t, wired, nil)
			rec := httptest.NewRecorder()
			srv.serveAdminCollectorFailuresLocalAs(rec, collectorFailuresRequest(adminCollectorFailuresQueryPath, tc.body, accept), tc.allowed)
			var ref *httptest.ResponseRecorder
			if tc.store {
				ref = httptest.NewRecorder()
				apilibadmin.ServeCollectorFailuresQueryGated(ref, collectorFailuresRequest(adminCollectorFailuresQueryPath, tc.body, accept),
					&fakeCollectorFailureStore{}, nil, func(*http.Request) bool { return tc.allowed })
			} else {
				ref = apilibCollectorFailuresAnswer(nil, tc.body)
			}
			if rec.Code != tc.status || rec.Body.String() != ref.Body.String() {
				t.Errorf("%s Accept %q: %d %q, want %d %q", tc.name, accept, rec.Code, rec.Body.String(), tc.status, ref.Body.String())
			}
			if tc.detail != "" && !strings.Contains(rec.Body.String(), tc.detail) {
				t.Errorf("%s: body %q lacks %q", tc.name, rec.Body.String(), tc.detail)
			}
			if rec.Header().Get("Retry-After") != "" || store.callCount() != 0 {
				t.Errorf("%s Accept %q: Retry-After %q, store calls %d", tc.name, accept, rec.Header().Get("Retry-After"), store.callCount())
			}
		}
	}
}

// TestCollectorFailuresOnStoreVerdicts pins the store failures: a
// standby answers the nil-store 503 bytes, an enabled not-current
// instance and a grant failure the fixed 500, a budget expiry the fixed
// 500, and a client cancel the 499.
func TestCollectorFailuresOnStoreVerdicts(t *testing.T) {
	t.Parallel()

	unconfigured := apilibCollectorFailuresAnswer(nil, collectorFailuresBody).Body.String()
	fixed500 := `"collector terminal failure query failed"`
	replica := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepPrimary, Err: adminread.ErrTerminalFailureReplica}
	notCurrent := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepInstance, Err: adminread.ErrCollectorInstanceProjectionNotCurrent}
	grant := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepList, SQLStateCode: "42501", Err: &pgconn.PgError{Code: "42501", Message: "permission denied hunter2"}}
	for _, tc := range []struct {
		name   string
		store  *fakeCollectorFailureStore
		ctx    func() (context.Context, context.CancelFunc)
		status int
		body   string
	}{
		{"standby", &fakeCollectorFailureStore{err: replica}, nil, http.StatusServiceUnavailable, unconfigured},
		{"not current", &fakeCollectorFailureStore{err: notCurrent}, nil, http.StatusInternalServerError, fixed500},
		{"grant missing", &fakeCollectorFailureStore{err: grant}, nil, http.StatusInternalServerError, fixed500},
		{"budget expiry", &fakeCollectorFailureStore{waitCtx: true}, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 20*time.Millisecond)
		}, http.StatusInternalServerError, fixed500},
		{"client cancel", &fakeCollectorFailureStore{waitCtx: true}, func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(20*time.Millisecond, cancel)
			return ctx, cancel
		}, 499, fixed500},
	} {
		_, handler, core, counter := collectorFailuresServer(t, tc.store, nil)
		req := collectorFailuresRequest(adminCollectorFailuresQueryPath, collectorFailuresBody, "")
		if tc.ctx != nil {
			ctx, cancel := tc.ctx()
			req = req.WithContext(ctx)
			defer cancel()
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s: %d %q, want %d containing %q", tc.name, rec.Code, rec.Body.String(), tc.status, tc.body)
		}
		if tc.name == "standby" && rec.Body.String() != unconfigured {
			t.Errorf("standby body %q, want the nil-store bytes %q", rec.Body.String(), unconfigured)
		}
		if strings.Contains(rec.Body.String(), "hunter2") || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: backend text or Retry-After leaked: %q", tc.name, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCollectorFailuresOnUnconfiguredOriginFailsClosed pins the local
// 503 when no core origin is configured, with zero store contact.
func TestCollectorFailuresOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
	srv := NewServer("", skeletonTestKey).WithCollectorFailuresCompute(true).WithCollectorFailureStore(store)
	rec := serveCollectorFailures(srv.Handler(DefaultV0Sunset), adminCollectorFailuresQueryPath, collectorFailuresBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("status = %d Retry-After %q, want the permanent 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if store.callCount() != 0 {
		t.Errorf("store calls = %d, want 0", store.callCount())
	}
}

// TestCollectorFailuresOnGateMatrix pins the untouched gate on the ON
// lane: foreign credential classes relay to core, credential-less and
// junk-cookie callers get the dest 401, and neither reaches the store.
func TestCollectorFailuresOnGateMatrix(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
	_, handler, core, _ := collectorFailuresServer(t, store, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer scoped-token-value"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, adminCollectorFailuresQueryPath, strings.NewReader(collectorFailuresBody))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if core.hits != before+1 || rec.Body.String() != core.body {
			t.Errorf("%v: core hits +%d body %q, want an explicit relay", header, core.hits-before, rec.Body.String())
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodPost, adminCollectorFailuresQueryPath, strings.NewReader(collectorFailuresBody))
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("cookie %q: %d with core hits +%d, want the dest 401", cookie, rec.Code, core.hits-before)
		}
	}
	if store.callCount() != 0 {
		t.Errorf("store calls = %d, want 0 (no shared-key call)", store.callCount())
	}
}

// TestD3WaveTerminalSelector pins the selector: the collector-failures
// entry takes the flag switch, and every other wave entry, including
// the acknowledgements query, keeps the core forward even with the
// flag on.
func TestD3WaveTerminalSelector(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
	srv, _, core, _ := collectorFailuresServer(t, store, nil)
	found := false
	for _, entry := range d3Wave {
		rec := httptest.NewRecorder()
		before := core.hits
		srv.d3WaveTerminal(entry)(rec, collectorFailuresRequest(entry.Path, collectorFailuresBody, ""))
		local := core.hits == before
		if entry.Path == adminCollectorFailuresQueryPath {
			found = true
			if !local || rec.Code != http.StatusOK {
				t.Errorf("%s: %d with core hits +%d, want the local answer", entry.Path, rec.Code, core.hits-before)
			}
			continue
		}
		if local {
			t.Errorf("%s %s: answered locally, want the core forward", entry.Method, entry.Path)
		}
	}
	if !found {
		t.Fatal("d3Wave no longer carries the collector-failures query")
	}
	if store.callCount() != 1 {
		t.Errorf("store calls = %d, want 1", store.callCount())
	}
	if srv.WithCollectorFailureStore(nil).collectorFailures != nil {
		t.Error("a nil store must leave the lane unconfigured")
	}
}
