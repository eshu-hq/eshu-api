// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Collector-acks flag-gated lane matrix (satellite eshu-hq/eshu-api#321):
// the flag, the OFF rollback, the zero-core census claim, the ON success
// path, core's answer order, the store verdicts, the unconfigured origin,
// and the gate matrix. Telemetry and the P-READ/P-FLOW proofs live in
// api/collector_acks_proof_test.go.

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

	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// TestCollectorAcksComputeFlagParses pins the flag forms: "1" or "true"
// in any case and padding switch it on; anything else, including the
// sibling collector-failures and acknowledge-mutation flags, leaves it
// off.
func TestCollectorAcksComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CollectorAcksQueryComputeEnvVar != "ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE" {
		t.Fatalf("flag name = %q", CollectorAcksQueryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CollectorAcksQueryComputeEnabled(func(key string) string {
			if key == CollectorAcksQueryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{
		CollectorFailuresQueryComputeEnvVar, "ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE",
		AuthComputeEnvVar, DeltaUnionComputeEnvVar,
	} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CollectorAcksQueryComputeEnabled(only) {
			t.Errorf("%s must not enable the collector-acks lane", sibling)
		}
	}
	acksOnly := func(key string) string {
		if key == CollectorAcksQueryComputeEnvVar {
			return "true"
		}
		return ""
	}
	if CollectorFailuresQueryComputeEnabled(acksOnly) {
		t.Error("the acks flag must not enable the collector-failures lane")
	}
	t.Setenv(CollectorAcksQueryComputeEnvVar, "")
	if CollectorAcksQueryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCollectorAcksOffRollbackAnswersLocal503 pins the OFF lane and rollback:
// flag OFF answers fail-closed local 503 with zero core hits and an
// untouched local handler, ON answers locally with zero core hits,
// and flipping OFF restores the same local 503.
func TestCollectorAcksOffRollbackAnswersLocal503(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorAckStore{records: collectorAcksTestRecords()}
	srv, handler, core := collectorAcksServer(t, store, nil)
	srv.WithCollectorAcksCompute(false)

	off := serveCollectorAcks(handler, adminCollectorAcksQueryPath, collectorAcksBody, "")
	if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) || core.hits != 0 {
		t.Fatalf("OFF = %d %q (core hits %d), want fail-closed local 503", off.Code, off.Body.String(), core.hits)
	}

	srv.WithCollectorAcksCompute(true)
	if on := serveCollectorAcks(handler, adminCollectorAcksQueryPath, collectorAcksBody, ""); on.Code != http.StatusOK || core.hits != 0 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no core hit", on.Code, core.hits)
	}

	srv.WithCollectorAcksCompute(false)
	back := serveCollectorAcks(handler, adminCollectorAcksQueryPath, collectorAcksBody, "")
	if back.Code != off.Code || !strings.Contains(back.Body.String(), `"reason":"unconfigured"`) || core.hits != 0 || store.callCount() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, store calls %d), want fail-closed local 503", back.Code, back.Body.String(), core.hits, store.callCount())
	}
}

// TestCollectorAcksCensus is the static half of the zero-core claim: the
// ON closure reaches no core sink for the shared-key class.
func TestCollectorAcksCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/admin/collector-failures/acknowledgements/query", Handler: "Server.serveAdminCollectorAcksLocal", Credential: "shared-key"},
	})
}

// TestCollectorAcksOnServesRecordsLocally pins the ON success path on
// every spelling the wave gate carries: the apilib bytes, the untrimmed
// selectors and raw limit reaching the store under a deadline no later
// than the 30 s budget, and no core contact.
func TestCollectorAcksOnServesRecordsLocally(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorAckStore{records: collectorAcksTestRecords()}
	_, handler, core := collectorAcksServer(t, store, nil)
	want := apilibCollectorAcksAnswer(&fakeCollectorAckStore{records: collectorAcksTestRecords()}, collectorAcksBody)
	if !strings.Contains(want.Body.String(), `"reason":"reason-zzz"`) || !strings.Contains(want.Body.String(), `"count":2`) {
		t.Fatalf("reference body = %q", want.Body.String())
	}
	for _, target := range []string{
		"/api/v0/admin/collector-failures/acknowledgements/query",
		"/api/v1/admin/collector-failures/acknowledgements/query",
		"/api/v0/admin/collector-failures/acknowledgements/query/",
	} {
		start := time.Now()
		rec := serveCollectorAcks(handler, target, collectorAcksBody, "")
		if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q\nwant 200 %q", target, rec.Code, rec.Body.String(), want.Body.String())
		}
		if got, wantType := rec.Header().Get("Content-Type"), want.Header().Get("Content-Type"); got != wantType {
			t.Errorf("%s: Content-Type = %q, want %q", target, got, wantType)
		}
		if store.deadline.IsZero() || store.deadline.After(start.Add(CollectorAcksRequestBudget+time.Second)) {
			t.Errorf("%s: store deadline %v, want one inside the %v budget", target, store.deadline, CollectorAcksRequestBudget)
		}
	}
	// apilib v0.5.1 reads one lookahead row past the caller limit of 7
	// to derive truncated/next_offset, so the store sees 8 from offset 0.
	wantFilter := apilibadmin.TerminalFailureAckListFilter{CollectorKind: " jira ", InstanceID: " sel-inst-zzz ", ScopeID: " sel-scope-zzz ", Limit: 8}
	if !reflect.DeepEqual(store.filters[0], wantFilter) {
		t.Errorf("filter = %+v, want %+v", store.filters[0], wantFilter)
	}
	empty := serveCollectorAcks(handler, adminCollectorAcksQueryPath, `{}`, "")
	if ref := apilibCollectorAcksAnswer(&fakeCollectorAckStore{records: collectorAcksTestRecords()}, `{}`); empty.Code != http.StatusOK || empty.Body.String() != ref.Body.String() {
		t.Errorf("{} body: %d %q, want %q", empty.Code, empty.Body.String(), ref.Body.String())
	}
	// An absent limit takes the apilib default page of 100 plus the
	// lookahead row; the selectors stay zero.
	if last := store.filters[len(store.filters)-1]; last != (apilibadmin.TerminalFailureAckListFilter{Limit: 101}) {
		t.Errorf("{} filter = %+v, want the zero selectors with the default page lookahead (Limit 101)", last)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	if CollectorAcksRequestBudget != 30*time.Second {
		t.Errorf("budget %v, want 30s", CollectorAcksRequestBudget)
	}
}

// TestCollectorAcksOnCoreOrder pins core's answer order on the ON lane
// in both Accept shapes, with the bytes apilib writes: the nil-store 503
// first, bad JSON 400 before the 403, then the 403 with core's text.
// None reaches the store.
func TestCollectorAcksOnCoreOrder(t *testing.T) {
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
		{"bad JSON for an allowed caller", true, true, `[`, http.StatusBadRequest, ""},
		{"deny", true, false, `{}`, http.StatusForbidden, "reading collector terminal failure acknowledgements requires an admin (all-scopes) token"},
		{"nil store first", false, false, `{"collector_kind":`, http.StatusServiceUnavailable, "collector terminal failure acknowledgement is not configured"},
	} {
		for _, accept := range []string{"", "application/json", EnvelopeMIME} {
			store := &fakeCollectorAckStore{records: collectorAcksTestRecords()}
			var wired apilibadmin.TerminalFailureAckReader
			if tc.store {
				wired = store
			}
			srv, _, _ := collectorAcksServer(t, wired, nil)
			rec := httptest.NewRecorder()
			srv.serveAdminCollectorAcksLocalAs(rec, collectorFailuresRequest(adminCollectorAcksQueryPath, tc.body, accept), tc.allowed)
			var ref *httptest.ResponseRecorder
			if tc.store {
				ref = httptest.NewRecorder()
				apilibadmin.ServeAcknowledgementsQueryGated(ref, collectorFailuresRequest(adminCollectorAcksQueryPath, tc.body, accept),
					&fakeCollectorAckStore{}, nil, func(*http.Request) bool { return tc.allowed })
			} else {
				ref = apilibCollectorAcksAnswer(nil, tc.body)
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

// TestCollectorAcksOnStoreVerdicts pins the store failures: a standby
// answers the nil-store 503 bytes, a not-current refusal and a grant
// failure the fixed 500, a budget expiry the fixed 500, and a client
// cancel the 499; no backend text leaks.
func TestCollectorAcksOnStoreVerdicts(t *testing.T) {
	t.Parallel()

	unconfigured := apilibCollectorAcksAnswer(nil, collectorAcksBody).Body.String()
	fixed500 := `"collector terminal failure acknowledgement query failed"`
	replica := &failureread.ReadError{Step: failureread.StepPrimary, Err: failureread.ErrReplica}
	notCurrent := &failureread.ReadError{Step: failureread.StepStore, Err: &failureread.ProjectionNotCurrentError{Kind: "jira", InstanceID: "stale"}}
	grant := &failureread.ReadError{Step: failureread.StepStore, SQLStateCode: "42501", Err: &pgconn.PgError{Code: "42501", Message: "permission denied hunter2"}}
	for _, tc := range []struct {
		name   string
		store  *fakeCollectorAckStore
		ctx    func() (context.Context, context.CancelFunc)
		status int
		body   string
	}{
		{"standby", &fakeCollectorAckStore{err: replica}, nil, http.StatusServiceUnavailable, unconfigured},
		{"not current", &fakeCollectorAckStore{err: notCurrent}, nil, http.StatusInternalServerError, fixed500},
		{"grant missing", &fakeCollectorAckStore{err: grant}, nil, http.StatusInternalServerError, fixed500},
		{"budget expiry", &fakeCollectorAckStore{waitCtx: true}, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 20*time.Millisecond)
		}, http.StatusInternalServerError, fixed500},
		{"client cancel", &fakeCollectorAckStore{waitCtx: true}, func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(20*time.Millisecond, cancel)
			return ctx, cancel
		}, 499, fixed500},
	} {
		_, handler, core := collectorAcksServer(t, tc.store, nil)
		req := collectorFailuresRequest(adminCollectorAcksQueryPath, collectorAcksBody, "")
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
		if strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "stale") || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: backend text or Retry-After leaked: %q", tc.name, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
		}
	}
}

// TestCollectorAcksOnUnconfiguredOriginFailsClosed pins the local 503
// when no core origin is configured, with zero store contact.
func TestCollectorAcksOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorAckStore{records: collectorAcksTestRecords()}
	srv := NewServer(skeletonTestKey).WithCollectorAcksCompute(true).WithCollectorAckStore(store)
	rec := serveCollectorAcks(srv.Handler(DefaultV0Sunset), adminCollectorAcksQueryPath, collectorAcksBody, "")
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d %q, want local 200 without core origin", rec.Code, rec.Body.String())
	}
	if store.callCount() != 1 {
		t.Errorf("store calls = %d, want 1", store.callCount())
	}
}

// TestCollectorAcksOnGateMatrix pins the untouched gate on the ON lane:
// foreign credential classes relay to core, credential-less and
// junk-cookie callers get the dest 401, and neither reaches the store.
// It also pins the terminal selector: with both lanes ON each route
// takes its own switch, and a nil store leaves the lane unconfigured.
func TestCollectorAcksOnGateMatrix(t *testing.T) {
	t.Parallel()

	store := &fakeCollectorAckStore{records: collectorAcksTestRecords()}
	srv, handler, core := collectorAcksServer(t, store, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer scoped-token-value"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, adminCollectorAcksQueryPath, strings.NewReader(collectorAcksBody))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("foreign %v: %d with core hits +%d, want fail-closed 401 (hits==0)", header, rec.Code, core.hits-before)
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodPost, adminCollectorAcksQueryPath, strings.NewReader(collectorAcksBody))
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

	failures := &fakeCollectorFailureStore{page: collectorFailuresTestPage()}
	srv.WithCollectorFailuresCompute(true).WithCollectorFailureStore(failures)
	before := core.hits
	// Each lane gets its own body: apilib v0.5.1 strict-decodes both
	// (as core, which delegates to it, does), so the failures body's
	// cursor is an unknown field on the acknowledgements query.
	for _, leg := range []struct{ path, body string }{
		{adminCollectorAcksQueryPath, collectorAcksBody},
		{adminCollectorFailuresQueryPath, collectorFailuresBody},
	} {
		if rec := serveCollectorAcks(handler, leg.path, leg.body, ""); rec.Code != http.StatusOK {
			t.Errorf("%s: %d, want the local 200", leg.path, rec.Code)
		}
	}
	if core.hits != before || store.callCount() != 1 || failures.callCount() != 1 {
		t.Errorf("both ON: core hits +%d, ack calls %d, failure calls %d; want 0, 1, 1", core.hits-before, store.callCount(), failures.callCount())
	}
	if srv.WithCollectorAckStore(nil).collectorAcks != nil {
		t.Error("a nil store must leave the lane unconfigured")
	}
}
