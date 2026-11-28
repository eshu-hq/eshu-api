// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// Admin changed-since poisoned-links query native termination
// (satellite eshu-hq/eshu-api#319, the fifth D3 store-backed
// promotion). TDD record: this suite failed RED before the lane
// landed (the route constant, the terminated handler, the store
// field, and the reader store method did not exist, so every
// assertion below failed at compile; the shared-key legs rode the
// generic D3 gate, so the zero-core assertions failed) and is green
// with it. This file owns the termination half: the freeze, the
// local termination, the required-field/bounds parity, the apilib
// matrix, and the zero-core P-READ proof. The v1 alias, census, deny
// branch, fail-closed origin, spec key, benchmark, and gate matrix
// live in api/admin_poisonedlinks_parity_test.go.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the D3 wave): the
// shared-key class terminates locally on the pinned apilib
// ServePoisonedLinksQuery body served from the reader-role PG store
// with zero core contact; credential classes dest cannot resolve
// (scoped tokens, OIDC bearers, browser sessions) relay explicitly on
// the untouched D3 gate so core judges them; credential-less and
// junk-cookie callers keep the standing 401 with zero core contact.
// The only dest-synthesized errors on the terminated path are the
// gate 401, the family 403, the required-field/bounds 400s, and the
// permanent local 503 when no core origin is configured (never
// Retry-After). A missing store answers the apilib local 503 (never
// a forward); a failed store answers the fixed 500 (never the
// backend text).
//
// Required fields (core parity, limit/timeout_ms enforced dest-side
// because the pinned apilib v0.3.0 defaults instead of requiring):
// limit (1-500) and timeout_ms (1-30000) are required with the
// core-identical bounds. The timeout also bounds the store call
// through the request context. The optional status validates inside
// the pinned apilib with the core-identical 400.
//
// Proof vocabulary: P-READ carries the RunProof case — success emits
// exactly 1 postgresql/read span from the production reader store
// (internal/adminread over a fake pool) through the context recorder
// with zero core-origin calls; the denial leg asserts absolute span
// silence.

// poisonedLinksAuthedPOST builds a shared-key poisoned-links query
// request with a JSON body through the full production chain.
func poisonedLinksAuthedPOST(t *testing.T, target, body string) *http.Request {
	t.Helper()
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(body))
	return req
}

// poisonedLinksValidBody is the minimal valid query body: the
// required limit and timeout bounds (status, scope_id, and cursor
// stay optional, like core).
const poisonedLinksValidBody = `{"limit":10,"timeout_ms":5000}`

// TestAdminPoisonedLinksRouteFrozen pins the promoted surface: the
// single poisoned-links query POST the lane terminates. A route
// rename or rehome fails here until the ownership map, the spec
// fragment, and this mirror move together.
func TestAdminPoisonedLinksRouteFrozen(t *testing.T) {
	t.Parallel()

	if adminPoisonedLinksRoute != "POST /api/v0/admin/changed-since/poisoned-links/query" {
		t.Fatalf("adminPoisonedLinksRoute = %q, want the frozen poisoned-links query POST", adminPoisonedLinksRoute)
	}
}

// TestAdminPoisonedLinksTerminatesLocally pins that the promoted
// route is an explicit registration ahead of the generic proxy: a
// shared-key call serves the apilib poisoned-links body on the
// native lane with zero core contact — exact path and trailing-slash
// twin alike.
func TestAdminPoisonedLinksTerminatesLocally(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	store := &fakePoisonedLinksStore{items: []apilibadmin.ChangedSincePoisonedLink{
		{ScopeID: "scope-1", Status: "poisoned", ActivationSeq: 41, AttemptCount: 3},
	}}

	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithPoisonedLinksStore(store)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{
		"/api/v0/admin/changed-since/poisoned-links/query",
		"/api/v0/admin/changed-since/poisoned-links/query/",
	} {
		req := poisonedLinksAuthedPOST(t, target, poisonedLinksValidBody)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s: status = %d, want the terminated 200", target, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Errorf("POST %s: Content-Type = %q, want the JSON document shape", target, got)
		}
		var doc struct {
			Count int `json:"count"`
			Items []struct {
				ScopeID string `json:"scope_id"`
			} `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("POST %s: body is not JSON: %v", target, rec.Body.String())
		}
		if doc.Count != 1 || len(doc.Items) != 1 || doc.Items[0].ScopeID != "scope-1" {
			t.Errorf("POST %s: body = %s, want the one store row", target, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("upstream hits = %d, want 0 (shared-key terminates locally)", core.hits)
	}
	counter.AssertZero(t, "shared-key local termination")
	if store.calls != 2 {
		t.Errorf("store calls = %d, want 2 (exact path plus twin)", store.calls)
	}
	snap := tel.snapshot()
	if got := snap.authorizer["admin"][decisionAllow]; got != 2 {
		t.Errorf("authorizer[admin][allow] = %d, want 2 (exact path plus twin)", got)
	}
	lanes, ok := snap.dispatches["admin"]
	if !ok {
		t.Fatal("family admin has no dispatch rows, want the explicit promoted route ahead of relay")
	}
	if got := lanes[viaNative][outcomeLocalOK]; got != 2 {
		t.Errorf("family admin native local_ok = %d, want 2 (exact path plus twin)", got)
	}
	if got := snap.requests["admin"]["2xx"]; got != 2 {
		t.Errorf("requests[admin][2xx] = %d, want 2", got)
	}
}

// TestAdminPoisonedLinksDeeperSubtreeTerminatesLocally pins the
// twin-subtree contract: under Go 1.22+ mux semantics the
// trailing-slash twin is a subtree match, so a deeper POST spelling
// terminates on the native lane with zero core contact — exactly
// like the wave loop's own twin registration.
func TestAdminPoisonedLinksDeeperSubtreeTerminatesLocally(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	store := &fakePoisonedLinksStore{items: []apilibadmin.ChangedSincePoisonedLink{
		{ScopeID: "scope-1", Status: "poisoned", ActivationSeq: 41, AttemptCount: 3},
	}}

	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(NewTelemetry(nil)).WithPoisonedLinksStore(store)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	req := poisonedLinksAuthedPOST(t, "/api/v0/admin/changed-since/poisoned-links/query/extra", poisonedLinksValidBody)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("deeper POST: status = %d, want the terminated 200", rec.Code)
	}
	if core.hits != 0 {
		t.Errorf("upstream hits = %d, want 0 (twin subtree terminates locally)", core.hits)
	}
	counter.AssertZero(t, "deeper-subtree local termination")
}

// TestAdminPoisonedLinksRequiredFieldsParity pins the
// required-field and bounds validation: limit (1-500) and
// timeout_ms (1-30000) are required with the core-identical bounds
// and the optional status carries the core-identical detail, in both
// negotiated shapes, with zero store contact and zero core contact.
func TestAdminPoisonedLinksRequiredFieldsParity(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		body   string
		detail string
	}{
		{"missing limit", `{"timeout_ms":5000}`, "limit is required and must be between 1 and 500"},
		{"zero limit", `{"limit":0,"timeout_ms":5000}`, "limit is required and must be between 1 and 500"},
		{"limit over bound", `{"limit":501,"timeout_ms":5000}`, "limit must be <= 500"},
		{"missing timeout", `{"limit":10}`, "timeout_ms is required and must be between 1 and 30000"},
		{"timeout over bound", `{"limit":10,"timeout_ms":30001}`, "timeout_ms must be <= 30000"},
		{"bad status", `{"limit":10,"timeout_ms":5000,"status":"wedged"}`, "status must be poisoned or retrying"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := httptest.NewServer(mux)
			defer upstream.Close()

			store := &fakePoisonedLinksStore{}
			srv := NewServer(upstream.URL, skeletonTestKey).WithPoisonedLinksStore(store)
			counter := InstallCoreCallCounter(srv)
			handler := srv.Handler(DefaultV0Sunset)

			for _, accept := range []string{EnvelopeMIME, "application/json"} {
				req := poisonedLinksAuthedPOST(t, "/api/v0/admin/changed-since/poisoned-links/query", tc.body)
				req.Header.Set("Accept", accept)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusBadRequest {
					t.Errorf("%s Accept %q: status = %d, want 400", tc.name, accept, rec.Code)
				}
				if got := poisonedLinksErrorMessage(t, rec.Body.Bytes()); got != tc.detail {
					t.Errorf("%s Accept %q: detail = %q, want %q", tc.name, accept, got, tc.detail)
				}
			}
			if store.calls != 0 {
				t.Errorf("%s: store calls = %d, want 0 (validation fails before the store)", tc.name, store.calls)
			}
			if core.hits != 0 {
				t.Errorf("%s: upstream hits = %d, want 0 (validation never forwards)", tc.name, core.hits)
			}
			counter.AssertZero(t, "required-field validation")
		})
	}
}

// TestAdminPoisonedLinksBoundedListParity pins the local matrix:
// bad JSON answers 400, a missing store answers the local 503 (never
// a forward), a failed store answers the fixed 500 with no backend
// text, and success answers the {count, items} shape with core
// field/RFC3339 parity.
func TestAdminPoisonedLinksBoundedListParity(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	serve := func(store apilibadmin.PoisonedLinkStore, body string) *httptest.ResponseRecorder {
		srv := NewServer(upstream.URL, skeletonTestKey).WithPoisonedLinksStore(store)
		rec := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(rec, poisonedLinksAuthedPOST(t, "/api/v0/admin/changed-since/poisoned-links/query", body))
		return rec
	}

	t.Run("bad JSON is 400", func(t *testing.T) {
		t.Parallel()
		if rec := serve(&fakePoisonedLinksStore{}, `{`); rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("missing store is local 503 never a forward", func(t *testing.T) {
		t.Parallel()
		rec := serve(nil, poisonedLinksValidBody)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("body is not JSON: %v", err)
		}
		if doc["error"] != "Service Unavailable" || doc["detail"] != "admin store not configured" {
			t.Errorf("body = %v, want the apilib store-absent envelope", doc)
		}
		if core.hits != 0 {
			t.Errorf("upstream hits = %d, want 0 (store-down never forwards)", core.hits)
		}
	})

	t.Run("store error is fixed 500", func(t *testing.T) {
		t.Parallel()
		rec := serve(&fakePoisonedLinksStore{err: errors.New("sql: connection refused host=db-internal password=hunter2")}, poisonedLinksValidBody)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("body is not JSON: %v", err)
		}
		if doc["detail"] != "changed-since poisoned-links query failed" {
			t.Errorf("detail = %v, want the fixed message", doc)
		}
		if strings.Contains(rec.Body.String(), "hunter2") {
			t.Errorf("backend text leaked into body: %s", rec.Body.String())
		}
	})

	t.Run("success keeps core field parity", func(t *testing.T) {
		t.Parallel()
		updated := parsePoisonedLinksTime(t, "2026-03-04T05:06:07Z")
		failureClass := "link_timeout"
		store := &fakePoisonedLinksStore{items: []apilibadmin.ChangedSincePoisonedLink{
			{
				ScopeID: "scope-1", Status: "poisoned", ActivationSeq: 41,
				AttemptCount: 3, LastFailureClass: &failureClass,
				UpdatedAt: updated,
			},
		}}
		rec := serve(store, poisonedLinksValidBody)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		var doc struct {
			Count int              `json:"count"`
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("body is not JSON: %v", err)
		}
		if doc.Count != 1 || len(doc.Items) != 1 {
			t.Fatalf("count/items = %d/%d, want 1/1 (%s)", doc.Count, len(doc.Items), rec.Body.String())
		}
		first := doc.Items[0]
		for _, key := range []string{"scope_id", "status", "activation_seq", "attempt_count", "last_failure_class", "updated_at"} {
			if _, present := first[key]; !present {
				t.Errorf("first row lacks key %q: %v", key, first)
			}
		}
		if first["scope_id"] != "scope-1" || first["status"] != "poisoned" {
			t.Errorf("first row = %v, want the poisoned link identity", first)
		}
		if first["updated_at"] != "2026-03-04T05:06:07Z" {
			t.Errorf("first row updated_at = %v, want RFC3339", first["updated_at"])
		}
		if _, present := first["next_attempt_at"]; present {
			t.Errorf("first row carries next_attempt_at without a value: %v", first)
		}
		if store.calls != 1 {
			t.Errorf("store calls = %d, want 1", store.calls)
		}
		if store.got.Limit != 10 {
			t.Errorf("limit = %d, want the caller bound", store.got.Limit)
		}
	})

	t.Run("selectors trim through", func(t *testing.T) {
		t.Parallel()
		store := &fakePoisonedLinksStore{}
		rec := serve(store, `{"status":" poisoned ","scope_id":" s1 ","cursor":" c1 ","limit":10,"timeout_ms":5000}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		if store.got.Status != "poisoned" || store.got.ScopeID != "s1" || store.got.Cursor != "c1" {
			t.Errorf("filter selectors = %+v, want trimmed poisoned/s1/c1", store.got)
		}
	})
}

// TestAdminPoisonedLinksProofRead is the zero-core proof for the
// promoted reader: a P-READ case pairing the shared-key success
// (which emits exactly 1 postgresql/read span from the production
// store path — the lane issues one bounded SELECT, no fan-out)
// with the credential-less denial (absolute span silence) through
// the full production chain with the counting transport. The store
// is the real internal/adminread reader over a fake pool — the fake
// PoisonedLinkStore emits no spans, so the success span can only
// come from the production ListChangedSincePoisonedLinks. Every leg
// asserts zero core-origin calls.
func TestAdminPoisonedLinksProofRead(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 3, 4, 6, 6, 7, 0, time.UTC)
	store := adminread.NewStoreFromPool(&fakePoisonedLinksPool{
		rows: &fakePoisonedLinksRows{staged: true, at: at},
	})
	srv := NewServer("http://core.invalid", skeletonTestKey).WithPoisonedLinksStore(store)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "poisoned-links local success",
			Kind: ProofRead,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: "/api/v0/admin/changed-since/poisoned-links/query", Credential: "valid", Body: poisonedLinksValidBody},
			},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
			},
		},
		{
			Name: "poisoned-links denial silence",
			Kind: ProofRead,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: "/api/v0/admin/changed-since/poisoned-links/query", Credential: "missing", Body: poisonedLinksValidBody},
			},
			WantStatuses: []int{http.StatusUnauthorized},
			WantSpans:    nil,
		},
	})
}

// poisonedLinksErrorMessage extracts the caller-visible error detail
// from either negotiated shape: the envelope nests it under error,
// the dest plain shape carries it as message, and the apilib plain
// shape carries it as detail (the required-field 400s render
// through the pinned apilib writer). It decodes the JSON so
// HTML-escaped bytes compare canonical.
func poisonedLinksErrorMessage(t *testing.T, body []byte) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("error body is not JSON: %v", err)
	}
	if nested, ok := doc["error"].(map[string]any); ok {
		if message, ok := nested["message"].(string); ok {
			return message
		}
	}
	if message, ok := doc["message"].(string); ok {
		return message
	}
	if detail, ok := doc["detail"].(string); ok {
		return detail
	}
	t.Fatalf("error body carries no message: %v", doc)
	return ""
}

// parsePoisonedLinksTime parses one RFC3339 instant for the parity
// fixtures. The apilib writer renders timestamps in RFC3339, so the
// fixtures pin the same rendering the success-shape case asserts.
func parsePoisonedLinksTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("bad fixture instant %q: %v", value, err)
	}
	return at
}
