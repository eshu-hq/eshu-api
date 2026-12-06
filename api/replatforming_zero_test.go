// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/replatformingread"
)

type replatformingRequest struct {
	name   string
	method string
	target string
	body   string
	spans  int
}

func replatformingValidRequests() []replatformingRequest {
	return []replatformingRequest{
		{"selectors", http.MethodGet, replatformingSelectorsPath + "?limit=50", "", 1},
		{"ownership-packets", http.MethodPost, replatformingOwnershipPacketsPath, `{"account_id":"123456789012","limit":50}`, 2},
		{"plans", http.MethodPost, replatformingPlansPath, `{"scope_kind":"account","account_id":"123456789012","limit":50}`, 2},
		{"rollups", http.MethodPost, replatformingRollupsPath, `{"account_id":"123456789012","limit":50}`, 2},
	}
}

func serveReplatformingReq(h http.Handler, in replatformingRequest, headers map[string]string) *httptest.ResponseRecorder {
	var body io.Reader
	if in.body != "" {
		body = strings.NewReader(in.body)
	}
	req := httptest.NewRequest(in.method, in.target, body)
	if in.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if headers == nil {
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	} else {
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestZeroCore_ReplatformingClaim is the static AST zero-core proof for
// #256, #435, #436, and #437: Server.serveReplatformingLocal reaches zero
// core sinks.
func TestZeroCore_ReplatformingClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/replatforming/selectors", Handler: "Server.serveReplatformingLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/replatforming/ownership-packets", Handler: "Server.serveReplatformingLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/replatforming/plans", Handler: "Server.serveReplatformingLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/replatforming/rollups", Handler: "Server.serveReplatformingLocal", Credential: "shared-key"},
	})
}

func TestReplatformingSelectorIsOneCasePerRoute(t *testing.T) {
	t.Parallel()
	srv := NewServer("http://core.invalid", skeletonTestKey)
	for _, p := range []string{
		replatformingSelectorsPath,
		replatformingOwnershipPacketsPath,
		replatformingPlansPath,
		replatformingRollupsPath,
	} {
		if srv.replatformingTerminal(p) == nil {
			t.Errorf("replatformingTerminal(%s) = nil, want routed terminal", p)
		}
	}
	for _, other := range []string{
		"/api/v0/aws/runtime-drift/findings",
		"/api/v0/terraform/config-state-drift/findings",
		"/api/v0/status/governance",
		"/api/v0/replatforming/selectors/",
		"/api/v0/replatforming/unknown",
		"",
	} {
		if srv.replatformingTerminal(other) != nil {
			t.Errorf("replatformingTerminal(%s) != nil, want nil", other)
		}
	}
}

func TestReplatformingComputeEnabledParsing(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"yes":    false,
		"1":      true,
		"true":   true,
		" TRUE ": true,
		" 1 ":    true,
	} {
		got := ReplatformingComputeEnabled(func(k string) string {
			if k == ReplatformingComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("ReplatformingComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if ReplatformingComputeEnabled(nil) {
		t.Error("ReplatformingComputeEnabled(nil) = true in clean test env, want false")
	}
}

func TestReplatformingRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()
	if ReplatformingRequestBudget != dispatchTimeout {
		t.Fatalf("ReplatformingRequestBudget = %v, want dispatchTimeout %v", ReplatformingRequestBudget, dispatchTimeout)
	}
}

func TestReplatformingReadinessGateFailsClosed(t *testing.T) {
	t.Parallel()
	var libraryHits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libraryHits++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	cases := []struct {
		name    string
		coreURL string
		lib     http.Handler
		dbReady bool
	}{
		{"nil core origin", "", lib, true},
		{"nil library", "placeholder", nil, true},
		{"db not ready", "placeholder", lib, false},
		{"neither lib nor db ready", "placeholder", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(t, core.handler())
			defer upstream.Close()
			coreURL := tc.coreURL
			if coreURL == "placeholder" {
				coreURL = upstream.URL
			}
			srv := NewServer(coreURL, skeletonTestKey).
				WithReplatformingCompute(true).
				WithReplatformingLibrary(tc.lib).
				WithReplatformingDBReady(tc.dbReady)
			h := srv.Handler(DefaultV0Sunset)

			for _, in := range replatformingValidRequests() {
				for _, slash := range []bool{false, true} {
					target := in
					if slash {
						if strings.Contains(in.target, "?") {
							target.target = strings.Replace(in.target, "?", "/?", 1)
						} else {
							target.target = in.target + "/"
						}
					}
					rec := serveReplatformingReq(h, target, nil)
					if rec.Code != http.StatusServiceUnavailable {
						t.Errorf("%s: status = %d, want 503", target.target, rec.Code)
					}
					if ra := rec.Header().Get("Retry-After"); ra != "" {
						t.Errorf("%s: Retry-After = %q, want empty on permanent local 503", target.target, ra)
					}
				}
			}
			if got := core.hits; got != 0 {
				t.Errorf("core hits = %d, want 0", got)
			}
		})
	}
	if libraryHits != 0 {
		t.Errorf("libraryHits = %d, want 0 when readiness gate fails closed", libraryHits)
	}
}

func TestReplatformingDenyBranchShapePinned(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithReplatformingCompute(true).
		WithReplatformingLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("library must not run on deny branch")
		})).
		WithReplatformingDBReady(true)

	rec := httptest.NewRecorder()
	srv.serveReplatformingLocalAs(rec, authedRequest(http.MethodGet, replatformingSelectorsPath), false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), w8aFamilyDenyMessage) {
		t.Errorf("body = %q, want %q", rec.Body.String(), w8aFamilyDenyMessage)
	}
	if got := core.hits; got != 0 {
		t.Errorf("core hits = %d, want 0", got)
	}
	snap := tel.snapshot()
	if snap.authorizer["iac"]["deny"] != 1 || snap.dispatches["iac"]["native"][outcomeDenied] != 1 {
		t.Errorf("telemetry = (auth=%v dispatch=%v), want iac deny=1 and native denied=1", snap.authorizer["iac"], snap.dispatches["iac"])
	}
}

func TestReplatformingBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithReplatformingCompute(true).
		WithReplatformingLibrary(slowLib).
		WithReplatformingDBReady(true).
		WithReplatformingRequestBudget(15 * time.Millisecond)
	h := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{"", EnvelopeMIME} {
		req := authedRequest(http.MethodGet, replatformingSelectorsPath)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("accept=%q: status = %d, want 503", accept, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != replatformingBudgetRetryAfter {
			t.Errorf("accept=%q: Retry-After = %q, want %q", accept, got, replatformingBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), replatformingBudgetMessage) {
			t.Errorf("accept=%q: body = %q, want budget message", accept, rec.Body.String())
		}
	}
	if got := core.hits; got != 0 {
		t.Errorf("core hits = %d, want 0", got)
	}

	srv.WithReplatformingRequestBudget(0)
	if got := srv.replatformingRequestBudget(); got != ReplatformingRequestBudget {
		t.Errorf("restored budget = %v, want %v", got, ReplatformingRequestBudget)
	}

	writtenThenCancel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":true}`)
		<-r.Context().Done()
	})
	srv.WithReplatformingLibrary(writtenThenCancel).WithReplatformingRequestBudget(15 * time.Millisecond)
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, replatformingSelectorsPath))
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Errorf("already-written status=%d Retry-After=%q, want 200 and no Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestReplatformingAuthMatrixAndSiblingIsolation(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var localHits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})
	h := NewServer(upstream.URL, skeletonTestKey).
		WithReplatformingCompute(true).
		WithReplatformingLibrary(lib).
		WithReplatformingDBReady(true).
		Handler(DefaultV0Sunset)

	reqs := replatformingValidRequests()
	for _, in := range reqs {
		for name, headers := range map[string]map[string]string{
			"missing cred": {},
			"junk cookie":  {"Cookie": "junk=1"},
		} {
			rec := serveReplatformingReq(h, in, headers)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: status = %d, want 401", in.name, name, rec.Code)
			}
		}
	}
	if localHits != 0 || core.hits != 0 {
		t.Fatalf("after unauth/junk: localHits=%d coreHits=%d, want 0/0", localHits, core.hits)
	}

	beforeCore := core.hits
	for _, in := range reqs {
		recScoped := serveReplatformingReq(h, in, map[string]string{"Authorization": "Bearer sc_foreign_token"})
		if recScoped.Code != http.StatusOK || !strings.Contains(recScoped.Body.String(), `"relayed":true`) {
			t.Errorf("%s scoped: status=%d body=%s, want relay", in.name, recScoped.Code, recScoped.Body.String())
		}
		recCookie := serveReplatformingReq(h, in, map[string]string{"Cookie": "eshu_session=opaque-session"})
		if recCookie.Code != http.StatusOK || !strings.Contains(recCookie.Body.String(), `"relayed":true`) {
			t.Errorf("%s session cookie: status=%d body=%s, want relay", in.name, recCookie.Code, recCookie.Body.String())
		}
	}
	if localHits != 0 || core.hits != beforeCore+2*len(reqs) {
		t.Fatalf("foreign creds: localHits=%d coreHits=%d", localHits, core.hits)
	}

	// Untouched W8a siblings still forward to core when replatforming flag is ON.
	siblings := []replatformingRequest{
		{"aws-drift", http.MethodPost, "/api/v0/aws/runtime-drift/findings", `{"scope_id":"scope_1","limit":50}`, 0},
		{"terraform-drift", http.MethodPost, "/api/v0/terraform/config-state-drift/findings", `{"scope_id":"scope_1","limit":50}`, 0},
		{"answer-narration", http.MethodGet, "/api/v0/status/answer-narration", "", 0},
		{"metrics", http.MethodGet, "/api/v0/metrics/timeseries?metric=cpu&range=1h", "", 0},
		{"semantic", http.MethodPost, "/api/v0/search/semantic", `{"query":"drift","limit":10}`, 0},
	}
	beforeCore = core.hits
	for _, sib := range siblings {
		rec := serveReplatformingReq(h, sib, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("sibling %s: status=%d body=%s, want core relay", sib.name, rec.Code, rec.Body.String())
		}
	}
	if localHits != 0 || core.hits != beforeCore+len(siblings) {
		t.Fatalf("siblings: localHits=%d coreHits=%d (want 0 local, +%d core)", localHits, core.hits, len(siblings))
	}
}

// TestReplatformingOnUsesNoCoreAndFlagOffForwards is the runtime
// zero-core proof: http.DefaultTransport tripwire stays 0, stub core
// hits = 0 on flag ON across v0, v1, and trailing-slash spellings, and
// flag OFF forwards to core. Not parallel: swaps http.DefaultTransport.
func TestReplatformingOnUsesNoCoreAndFlagOffForwards(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Errorf("%s: request missing ReplatformingRequestBudget deadline", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithReplatformingCompute(true).
		WithReplatformingLibrary(lib).
		WithReplatformingDBReady(true).
		Handler(DefaultV0Sunset)

	reqs := replatformingValidRequests()
	for _, in := range reqs {
		for _, spelling := range []string{
			in.target,
			strings.Replace(in.target, "/api/v0/", "/api/v1/", 1),
			strings.Split(in.target, "?")[0] + "/",
			strings.Replace(strings.Split(in.target, "?")[0], "/api/v0/", "/api/v1/", 1) + "/",
		} {
			s := in
			s.target = spelling
			var body io.Reader
			if s.body != "" {
				body = strings.NewReader(s.body)
			}
			req := httptest.NewRequest(s.method, s.target, body).WithContext(context.Background())
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			if s.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
				t.Errorf("ON %s: status=%d body=%s, want local 200", spelling, rec.Code, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("flag ON core hits = %d, want 0", core.hits)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Errorf("DefaultTransport tripwire = %d, want 0", got)
	}
	http.DefaultTransport = original

	offHandler := NewServer(upstream.URL, skeletonTestKey).
		WithReplatformingCompute(false).
		WithReplatformingLibrary(lib).
		WithReplatformingDBReady(true).
		Handler(DefaultV0Sunset)

	for _, in := range reqs {
		rec := serveReplatformingReq(offHandler, in, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("OFF %s: status=%d body=%s, want core relay 200", in.target, rec.Code, rec.Body.String())
		}
	}
	if got := core.hits; got != len(reqs) {
		t.Errorf("flag OFF core hits = %d, want %d", got, len(reqs))
	}
}

// TestReplatformingProofRead is the runtime P-READ proof across all four
// replatforming routes through the real coreserve library over the
// production span connector: #256 emits 1 PG read span and #435-#437
// emit 2 PG read spans each, all named replatformingread.ReadSpanName,
// with 0 Neo4j spans and 0 core calls; denials are span-silent.
func TestReplatformingProofRead(t *testing.T) {
	t.Parallel()
	library := newReplatformingParityLibrary(t)
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithReplatformingCompute(true).
		WithReplatformingLibrary(library).
		WithReplatformingDBReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	var cases []ProofCase
	for _, in := range replatformingValidRequests() {
		cases = append(cases,
			ProofCase{
				Name:         in.name + " local success",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: in.method, Path: in.target, Credential: "valid", Body: in.body}},
				WantStatuses: []int{http.StatusOK},
				WantSpans: []StoreSpanExpectation{
					{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: in.spans, Max: in.spans},
					{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 0, Max: 0},
				},
			},
			ProofCase{
				Name:         in.name + " credential-less silence",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: in.method, Path: in.target, Credential: "missing", Body: in.body}},
				WantStatuses: []int{http.StatusUnauthorized},
			},
		)
	}
	RunProof(t, handler, counter, rec, cases)
	for _, span := range rec.Snapshot() {
		if span.System != StoreSystemPostgreSQL || span.Name != replatformingread.ReadSpanName {
			t.Errorf("unexpected span %+v, want only %q postgresql spans", span, replatformingread.ReadSpanName)
		}
	}
}

func TestReplatformingProofPositiveControl(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithReplatformingCompute(false).
		WithReplatformingLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("OFF lane must not invoke library")
		})).
		WithReplatformingDBReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := serveReplatformingReq(srv.Handler(DefaultV0Sunset), replatformingValidRequests()[0], nil)
	if rec.Code != http.StatusOK || counter.Calls() != 1 || core.hits != 1 {
		t.Fatalf("OFF = %d with %d core calls (%d hits), want 1 forward", rec.Code, counter.Calls(), core.hits)
	}
}
