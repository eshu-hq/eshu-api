// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZeroCore_TerraformDriftClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "POST " + terraformDriftFindingsPath,
			Handler:    "Server.serveTerraformDriftFindingsLocal",
			Credential: "shared-key",
		},
	})
}

func TestTerraformDriftProofRead(t *testing.T) {
	t.Parallel()

	library := terraformDriftSeededMux(t, terraformDriftSeed())
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{TerraformDrift: true}).
		WithFindingsLibrary(library).
		WithFindingsDBReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	body := fmt.Sprintf(`{"scope_id":%q,"limit":10}`, terraformDriftMainScope)
	cases := []ProofCase{
		{
			Name:         "local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: terraformDriftFindingsPath, Credential: "valid", Body: body}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name:         "credential-less silence",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: terraformDriftFindingsPath, Credential: "missing", Body: body}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	}
	RunProof(t, handler, counter, rec, cases)
	for _, span := range rec.Snapshot() {
		if span.Name != "findings read" {
			t.Errorf("span %+v, want only the findings read label", span)
		}
	}
}

func TestTerraformDriftProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := terraformDriftServer(t, library, true, false)
	req := terraformDriftRequest(terraformDriftFindingsPath, "", fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope), nil)
	req.Header.Set("Authorization", "Bearer scoped-token-non-key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("relay counted %d core calls (%d hits, %d library), want exactly 1 and no library", counter.Calls(), core.hits, library.callCount())
	}
}

func TestTerraformDriftOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	_, handler, core, counter := terraformDriftServer(t, terraformDriftSeededMux(t, terraformDriftSeed()), true, false)
	rec := serveTerraformDrift(handler, terraformDriftFindingsPath, EnvelopeMIME, fmt.Sprintf(`{"scope_id":%q,"limit":10}`, terraformDriftMainScope), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%q, want 200", rec.Code, rec.Body.String())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Fatalf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "default client tripwire")
}

func TestTerraformDriftFlagOffForwardsUnchanged(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"findings":[],"total_count":0}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithFindingsFlags(FindingsFlags{}).
		WithFindingsLibrary(library).
		WithFindingsDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	body := fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope)
	for _, accept := range []string{"", EnvelopeMIME} {
		rec := serveTerraformDrift(handler, terraformDriftFindingsPath, accept, body, nil)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"findings":[],"total_count":0}` {
			t.Fatalf("accept=%q: status=%d body=%q, want forwarded 200", accept, rec.Code, rec.Body.String())
		}
	}
	if core.hits != 2 || library.callCount() != 0 {
		t.Fatalf("core.hits=%d library=%d, want core=2 library=0", core.hits, library.callCount())
	}
	if got := tel.snapshot().dispatches["terraform"][viaNative][outcomeCoreOK]; got != 2 {
		t.Fatalf("dispatches = %d, want 2 core_ok", got)
	}
}

func TestTerraformDriftFlagOnZeroCoreAndRelayPreservation(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithFindingsFlags(FindingsFlags{TerraformDrift: true}).
		WithFindingsLibrary(library).
		WithFindingsDBReady(true)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)
	body := fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope)

	for _, hdr := range []struct{ key, val string }{
		{"Authorization", "Bearer foreign-scoped-or-oidc-token"},
		{"Cookie", "eshu_session=sess-1"},
		{"Cookie", "__Host-eshu_session=sess-2"},
	} {
		for _, accept := range []string{"", EnvelopeMIME} {
			before := core.hits
			req := terraformDriftRequest(terraformDriftFindingsPath, accept, body, nil)
			req.Header.Del("Authorization")
			req.Header.Set(hdr.key, hdr.val)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || core.hits != before+1 {
				t.Fatalf("%s=%s accept=%q: status=%d hits=%d->%d, want 200 relay", hdr.key, hdr.val, accept, rec.Code, before, core.hits)
			}
		}
	}
	if library.callCount() != 0 {
		t.Fatalf("relay touched library %d times, want 0", library.callCount())
	}
	if got := tel.snapshot().dispatches["terraform"][viaRelay][outcomeCoreOK]; got != 6 {
		t.Fatalf("relay dispatches = %d, want 6", got)
	}

	beforeCalls := counter.Calls()
	for _, hdr := range []struct{ key, val string }{
		{"", ""},
		{"Cookie", "unrelated=value"},
	} {
		req := terraformDriftRequest(terraformDriftFindingsPath, "", body, nil)
		req.Header.Del("Authorization")
		if hdr.key != "" {
			req.Header.Set(hdr.key, hdr.val)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", hdr.key, rec.Code)
		}
	}
	if counter.Calls() != beforeCalls || library.callCount() != 0 {
		t.Fatalf("denial touched core/library: calls %d->%d library=%d", beforeCalls, counter.Calls(), library.callCount())
	}
}

func TestTerraformDriftNotReadyAndNilCoreNeverForwardOrPanic(t *testing.T) {
	t.Parallel()

	if EnvelopeMIME != "application/eshu.envelope+json" {
		t.Fatalf("EnvelopeMIME = %q, want application/eshu.envelope+json", EnvelopeMIME)
	}
	body := fmt.Sprintf(`{"scope_id":%q,"limit":10}`, terraformDriftMainScope)
	nilDBMux := terraformDriftMux(t, nil)

	nilCoreSrv := NewServer("", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{TerraformDrift: true}).
		WithFindingsLibrary(terraformDriftSeededMux(t, terraformDriftSeed())).
		WithFindingsDBReady(true)
	rec := serveTerraformDrift(nilCoreSrv.Handler(DefaultV0Sunset), terraformDriftFindingsPath, "", body, nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("nil core: status=%d Retry-After=%q, want 503 with empty Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	// Nil DB mux MUST be gated by dbReady=false: invoking nilDBMux directly would panic in queryer.
	for _, tc := range []struct {
		name       string
		library    http.Handler
		dbReady    bool
		graphReady bool
		wantCode   int
	}{
		{"unready db gating nil-DB mux", nilDBMux, false, false, http.StatusServiceUnavailable},
		{"nil library with dbReady", nil, true, false, http.StatusServiceUnavailable},
		{"dbReady without graphReady serves locally", terraformDriftSeededMux(t, terraformDriftSeed()), true, false, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, handler, core, counter := terraformDriftServer(t, tc.library, tc.dbReady, tc.graphReady)
			for _, p := range []string{terraformDriftFindingsPath, terraformDriftFindingsPath + "/"} {
				r := serveTerraformDrift(handler, p, "", body, nil)
				if tc.wantCode == http.StatusServiceUnavailable {
					if r.Code != http.StatusServiceUnavailable || r.Header().Get("Retry-After") != "" {
						t.Fatalf("%s (%s): status=%d Retry-After=%q, want 503 without Retry-After", tc.name, p, r.Code, r.Header().Get("Retry-After"))
					}
				} else if p == terraformDriftFindingsPath && r.Code != http.StatusOK {
					t.Fatalf("%s (%s): status=%d body=%q, want 200 without graph", tc.name, p, r.Code, r.Body.String())
				} else if p == terraformDriftFindingsPath+"/" && r.Code != http.StatusNotFound {
					t.Fatalf("%s (%s): status=%d, want 404 on slash twin", tc.name, p, r.Code)
				}
			}
			if core.hits != 0 {
				t.Fatalf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, tc.name)
		})
	}
}

func TestTerraformDriftParityShapedAndValidation(t *testing.T) {
	t.Parallel()

	fake := terraformDriftSeed()
	library := terraformDriftSeededMux(t, fake)
	v1Path := "/api/v1/terraform/config-state-drift/findings"

	runTerraformDriftDifferential(t, "shaped", library, []terraformDriftInput{
		{
			name: "all active findings", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftMainScope, wantTotal: 3, wantIDs: []string{"fact-1", "fact-2", "fact-3"},
		},
		{
			name: "filter outcome ambiguous", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q,"outcome":"ambiguous"}`, terraformDriftMainScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftMainScope, wantTotal: 1, wantIDs: []string{"fact-2"},
		},
		{
			name: "filter address", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q,"address":"aws_s3_bucket.logs"}`, terraformDriftMainScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftMainScope, wantTotal: 1, wantIDs: []string{"fact-1"},
		},
		{
			name: "filter drift kinds", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q,"drift_kinds":["missing_in_state","unmanaged_resource"]}`, terraformDriftMainScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftMainScope, wantTotal: 2, wantIDs: []string{"fact-2", "fact-3"},
		},
		{
			name: "pagination limit offset", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q,"limit":1,"offset":1}`, terraformDriftMainScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftMainScope, wantTotal: 3, wantIDs: []string{"fact-2"}, wantTruncated: true, wantNextOff: 2,
		},
		{
			name: "other active scope", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q}`, terraformDriftOtherScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftOtherScope, wantTotal: 1, wantIDs: []string{"fact-other"},
		},
		{
			name: "empty scope 200", target: terraformDriftFindingsPath,
			body: fmt.Sprintf(`{"scope_id":%q}`, terraformDriftEmptyScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftEmptyScope, wantTotal: 0, wantIDs: []string{},
		},
		{
			name: "missing scope 400", target: terraformDriftFindingsPath,
			body: `{}`, wantStatus: http.StatusBadRequest, wantErrDetail: "scope_id is required",
		},
		{
			name: "bad json 400", target: terraformDriftFindingsPath,
			body: `{bad`, wantStatus: http.StatusBadRequest, wantErrDetail: "invalid JSON",
		},
		{
			name: "bad scope prefix 400", target: terraformDriftFindingsPath,
			body: `{"scope_id":"repo:not-state"}`, wantStatus: http.StatusBadRequest, wantErrDetail: "scope_id must be a state_snapshot scope",
		},
		{
			name: "bad outcome 400", target: terraformDriftFindingsPath,
			body:       fmt.Sprintf(`{"scope_id":%q,"outcome":"bogus"}`, terraformDriftMainScope),
			wantStatus: http.StatusBadRequest, wantErrDetail: "outcome must be exact, derived, ambiguous, or unresolved",
		},
		{
			name: "slash twin 404", target: terraformDriftFindingsPath + "/",
			body: fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope), wantStatus: http.StatusNotFound,
		},
		{
			name: "extra subpath 404", target: terraformDriftFindingsPath + "/probe",
			body: fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope), wantStatus: http.StatusNotFound,
		},
		{
			name: "v1 alias 200", target: v1Path,
			body: fmt.Sprintf(`{"scope_id":%q,"limit":2}`, terraformDriftMainScope), wantStatus: http.StatusOK,
			wantScopeID: terraformDriftMainScope, wantTotal: 3, wantIDs: []string{"fact-1", "fact-2"}, wantTruncated: true, wantNextOff: 2,
		},
	})
	if fake.queries.Load() == 0 {
		t.Fatal("differential ran zero SQL queries: parity would be vacuous")
	}
}

func TestTerraformDriftParityStoreFailureAndRedaction(t *testing.T) {
	t.Parallel()

	sentinel := "secretdb.internal.invalid password=should-never-appear"
	fake := &terraformDriftFakeDB{err: errors.New(sentinel)}
	library := terraformDriftSeededMux(t, fake)
	runTerraformDriftDifferential(t, "store-failure", library, []terraformDriftInput{
		{
			name: "db error 500", target: terraformDriftFindingsPath,
			body:       fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope),
			wantStatus: http.StatusInternalServerError, wantErrDetail: "count Terraform config-vs-state drift findings failed",
		},
	})

	_, handler, _, counter := terraformDriftServer(t, library, true, false)
	rec := serveTerraformDrift(handler, terraformDriftFindingsPath, "", fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope), nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secretdb") || strings.Contains(rec.Body.String(), "should-never-appear") {
		t.Fatalf("error body leaked raw DB error: %q", rec.Body.String())
	}
	counter.AssertZero(t, "store failure")
}

func TestTerraformDriftDispatchOutcomes(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	body := fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope)
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithTelemetry(tel).
		WithFindingsFlags(FindingsFlags{TerraformDrift: true}).
		WithFindingsLibrary(terraformDriftSeededMux(t, terraformDriftSeed())).
		WithFindingsDBReady(true)

	rec := serveTerraformDrift(srv.Handler(DefaultV0Sunset), terraformDriftFindingsPath, "", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("local_ok status = %d, want 200", rec.Code)
	}
	srv.WithFindingsDBReady(false)
	rec = serveTerraformDrift(srv.Handler(DefaultV0Sunset), terraformDriftFindingsPath, "", body, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("local_503 status = %d, want 503", rec.Code)
	}
	srv.WithFindingsLibrary(retryableStatusLibrary{}).WithFindingsDBReady(true)
	rec = serveTerraformDrift(srv.Handler(DefaultV0Sunset), terraformDriftFindingsPath, "", body, nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("retryable status=%d Retry-After=%q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	deniedRec := httptest.NewRecorder()
	srv.serveFindingsLocalAs(deniedRec, terraformDriftRequest(terraformDriftFindingsPath, "", body, nil), false, true, false)
	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("denied status = %d, want 403", deniedRec.Code)
	}

	got := tel.snapshot().dispatches["terraform"][viaNative]
	for _, want := range []struct {
		outcome string
		count   uint64
	}{
		{outcomeLocalOK, 1},
		{outcomeLocal503, 1},
		{outcomeLocalRetryable, 1},
		{outcomeDenied, 1},
	} {
		if got[want.outcome] != want.count {
			t.Errorf("dispatches[terraform][%s][%s] = %d, want %d", viaNative, want.outcome, got[want.outcome], want.count)
		}
	}
}

func TestTerraformDriftDeadlineAndConcurrentSafe(t *testing.T) {
	t.Parallel()

	body := fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope)
	slowFake := terraformDriftSeed()
	slowFake.delay = 250 * time.Millisecond
	slowFake.delayCancelAware = true

	srv, handler, _, counter := terraformDriftServer(t, terraformDriftSeededMux(t, slowFake), true, false)
	srv.findingsBudget = 25 * time.Millisecond
	rec := serveTerraformDrift(handler, terraformDriftFindingsPath, "", body, nil)
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("db deadline: status=%d Retry-After=%q, want 500 without Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "count Terraform config-vs-state drift findings failed") {
		t.Fatalf("db deadline body = %q", rec.Body.String())
	}

	silentBlock := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	stallSrv, stallHandler, _, stallCounter := terraformDriftServer(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		silentBlock(nil, r)
	}), true, false)
	stallSrv.findingsBudget = 20 * time.Millisecond
	stallRec := serveTerraformDrift(stallHandler, terraformDriftFindingsPath, "", body, nil)
	if stallRec.Code != http.StatusServiceUnavailable || stallRec.Header().Get("Retry-After") != findingsBudgetRetryAfter {
		t.Fatalf("silent stall: status=%d Retry-After=%q, want 503 Retry-After=%s", stallRec.Code, stallRec.Header().Get("Retry-After"), findingsBudgetRetryAfter)
	}
	counter.AssertZero(t, "db deadline")
	stallCounter.AssertZero(t, "silent stall")

	lib := terraformDriftSeededMux(t, terraformDriftSeed())
	_, h1, _, c1 := terraformDriftServer(t, lib, true, false)
	_, h2, _, c2 := terraformDriftServer(t, terraformDriftSeededMux(t, terraformDriftSeed()), true, false)
	inputs := []string{
		fmt.Sprintf(`{"scope_id":%q}`, terraformDriftMainScope),
		fmt.Sprintf(`{"scope_id":%q,"outcome":"ambiguous"}`, terraformDriftMainScope),
		fmt.Sprintf(`{"scope_id":%q,"limit":1,"offset":1}`, terraformDriftMainScope),
	}
	var wg sync.WaitGroup
	for _, accept := range []string{"", EnvelopeMIME} {
		for _, in := range inputs {
			want := serveTerraformDrift(h2, terraformDriftFindingsPath, accept, in, nil)
			for range 4 {
				wg.Go(func() {
					got := serveTerraformDrift(h1, terraformDriftFindingsPath, accept, in, nil)
					assertRepositoriesParity(t, "concurrent accept="+accept, got, want)
				})
			}
		}
	}
	wg.Wait()
	c1.AssertZero(t, "concurrent instance 1")
	c2.AssertZero(t, "concurrent instance 2")
}
