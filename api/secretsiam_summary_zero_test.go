// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Posture-summary zero-core and readiness proof
// (eshu-hq/eshu-api#271): the static claim under AssertNoCorePath,
// the runtime P-READ proof (five findings PG spans and five findings
// graph spans per success, silence on 401), the local 503 for each
// unready store before the library is touched, relay preservation,
// the flag-OFF forward, the dispatch outcomes, and replica safety
// under -race.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestZeroCore_SecretsIAMPostureSummaryClaim is the static zero-core
// half for the summary's local terminal.
func TestZeroCore_SecretsIAMPostureSummaryClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/secrets-iam/posture-summary", Handler: "Server.serveSecretsIAMPostureSummaryLocal", Credential: "shared-key"},
	})
}

// TestSecretsIAMSummaryProofRead is the runtime P-READ proof: a
// shared-key success emits exactly five findings PG read spans and
// five findings graph read spans with zero core calls; the
// credential-less and wrong-key denials are span-silent.
func TestSecretsIAMSummaryProofRead(t *testing.T) {
	t.Parallel()

	library := secretsIAMSummaryMux(t, secretsIAMSummarySeed(), &secretsIAMGraphFake{})
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true}).WithFindingsLibrary(library).
		WithFindingsDBReady(true).WithFindingsGraphReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "summary local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: secretsIAMPostureSummaryTarget, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 5, Max: 5},
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 5, Max: 5},
			},
		},
		{
			Name: "summary credential-less silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: secretsIAMPostureSummaryTarget, Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
	for _, span := range rec.Snapshot() {
		switch span.System {
		case StoreSystemPostgreSQL:
			if span.Name != "findings read" {
				t.Errorf("PG span %+v, want the findings read label", span)
			}
		case StoreSystemNeo4j:
			if span.Name != graphread.FindingsSpanName {
				t.Errorf("graph span %+v, want %s (never the impact name)", span, graphread.FindingsSpanName)
			}
		default:
			t.Errorf("unexpected span %+v", span)
		}
	}
}

// TestSecretsIAMSummaryNotReadyNeverRelays pins the readiness gate:
// with either store unready the summary and its slash twin answer the
// local not-configured 503 before the library is touched, with zero
// core contact.
func TestSecretsIAMSummaryNotReadyNeverRelays(t *testing.T) {
	t.Parallel()

	for name, ready := range map[string][2]bool{
		"db not ready":    {false, true},
		"graph not ready": {true, false},
		"neither ready":   {false, false},
	} {
		for _, target := range []string{secretsIAMPostureSummaryTarget, secretsIAMPostureSummaryPath + "/"} {
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, counter := secretsIAMSummaryServer(t, library, ready[0], ready[1])
			rec := serveSecretsIAMIdentical(handler, target, "", nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s = %d %q, want the not-configured 503 without Retry-After", name, target, rec.Code, rec.Body.String())
			}
			if core.hits != 0 || library.callCount() != 0 {
				t.Errorf("%s %s: core %d library %d, want 0 and 0", name, target, core.hits, library.callCount())
			}
			counter.AssertZero(t, "secrets-iam summary "+name)
		}
	}
	// The PG-only routes need only the DB: an unready graph leaves
	// them serving.
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, _, _ := secretsIAMSummaryServer(t, library, true, false)
	if rec := serveSecretsIAMIdentical(handler, secretsIAMFlippedPaths[0]+"?scope_id=S&limit=10", "", nil); rec.Code != http.StatusOK || library.callCount() != 1 {
		t.Errorf("PG-only route with graph unready = %d (%d library calls), want served", rec.Code, library.callCount())
	}
}

// TestSecretsIAMSummaryFlagOnRelayPreservation pins that flag ON does
// not move the gate for the summary.
func TestSecretsIAMSummaryFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := secretsIAMSummaryServer(t, library, true, true)
	serve := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, secretsIAMPostureSummaryTarget, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
		"wrong key":       {"Authorization": "Bearer wrong-key"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
		"host-prefixed":   {"Cookie": "__Host-eshu_session=secure"},
	} {
		before := core.hits
		if rec := serve(headers); core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: %d %q, want the explicit relay", name, rec.Code, rec.Body.String())
		}
	}
	for name, headers := range map[string]map[string]string{
		"junk cookie":     {"Cookie": "tracking=abc"},
		"credential-less": {},
	} {
		before := core.hits
		if rec := serve(headers); rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("%s: %d, want the standing 401 and no core contact", name, rec.Code)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0", got)
	}
}

// TestSecretsIAMSummaryFlagOffForwards is the flag-OFF control: both
// stores ready and the flag off, the summary forwards exactly once with
// the caller's path and query, and the library is never touched.
func TestSecretsIAMSummaryFlagOffForwards(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).WithFindingsLibrary(library).
		WithFindingsDBReady(true).WithFindingsGraphReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, secretsIAMPostureSummaryTarget))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
		t.Errorf("OFF = %d %q, want the core bytes", rec.Code, rec.Body.String())
	}
	if core.hits != 1 || counter.Calls() != 1 || library.callCount() != 0 {
		t.Errorf("OFF core hits %d, counted %d, library %d; want 1, 1, 0", core.hits, counter.Calls(), library.callCount())
	}
	if core.lastPath != secretsIAMPostureSummaryPath || core.lastQuery != "scope_id=S" {
		t.Errorf("forwarded %s?%s, want the caller's path and query", core.lastPath, core.lastQuery)
	}
}

// TestSecretsIAMSummaryDispatchOutcomes pins the outcomes the summary
// files from the real answer: local_ok on success and on the graph
// deadline 504, local_retryable_503 on the graph-unavailable 503
// (Retry-After), and local_503 on an unready graph.
func TestSecretsIAMSummaryDispatchOutcomes(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true}).WithFindingsDBReady(true)
	serve := func(graph *secretsIAMGraphFake, graphReady bool) int {
		srv.WithFindingsLibrary(secretsIAMSummaryMux(t, secretsIAMSummarySeed(), graph)).WithFindingsGraphReady(graphReady)
		rec := httptest.NewRecorder()
		srv.serveSecretsIAMPostureSummaryLocal(rec, authedRequest(http.MethodGet, secretsIAMPostureSummaryTarget))
		return rec.Code
	}
	for _, step := range []struct {
		graph *secretsIAMGraphFake
		ready bool
		code  int
	}{
		{&secretsIAMGraphFake{}, true, http.StatusOK},
		{&secretsIAMGraphFake{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}}, true, http.StatusServiceUnavailable},
		{&secretsIAMGraphFake{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}}, true, http.StatusGatewayTimeout},
		{&secretsIAMGraphFake{}, false, http.StatusServiceUnavailable},
	} {
		if got := serve(step.graph, step.ready); got != step.code {
			t.Fatalf("serve = %d, want %d", got, step.code)
		}
	}
	rows := tel.snapshot().dispatches["secrets_iam"][viaNative]
	for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalError: 1, outcomeLocalRetryable: 1, outcomeLocal503: 1} {
		if got := rows[outcome]; got != want {
			t.Errorf("%s = %d, want %d (rows %v)", outcome, got, want, rows)
		}
	}
}

// TestSecretsIAMSummaryConcurrentAndReplicaSafe runs 16 concurrent
// summaries on one ON instance against the serial baseline (under
// -race), then pins that two independent instances over the same data
// answer identical bytes in both Accept shapes.
func TestSecretsIAMSummaryConcurrentAndReplicaSafe(t *testing.T) {
	t.Parallel()

	_, first, _, counter := secretsIAMServer(t, secretsIAMSummaryMux(t, secretsIAMSummarySeed(), &secretsIAMGraphFake{}), true)
	_, second, _, _ := secretsIAMServer(t, secretsIAMSummaryMux(t, secretsIAMSummarySeed(), &secretsIAMGraphFake{}), true)
	targets := []string{secretsIAMPostureSummaryTarget, secretsIAMPostureSummaryPath}
	baseline := map[string]string{}
	for _, target := range targets {
		rec := serveSecretsIAMIdentical(first, target, "", nil)
		baseline[target] = fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 16*len(targets))
	for round := 0; round < 16; round++ {
		for _, target := range targets {
			wg.Add(1)
			go func(target string) {
				defer wg.Done()
				rec := serveSecretsIAMIdentical(first, target, "", nil)
				if got := fmt.Sprintf("%d %s", rec.Code, rec.Body.String()); got != baseline[target] {
					errs <- fmt.Sprintf("%s: concurrent %q, serial %q", target, got, baseline[target])
				}
			}(target)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	counter.AssertZero(t, "secrets-iam summary concurrent serve")
	for _, in := range secretsIAMSummaryParityTargets() {
		for _, accept := range []string{"", EnvelopeMIME} {
			a := serveSecretsIAMIdentical(first, in.target, accept, nil)
			b := serveSecretsIAMIdentical(second, in.target, accept, nil)
			assertRepositoriesParity(t, "summary-two-instances/"+in.name+"/accept="+accept, a, b)
		}
	}
}

// secretsIAMGrantPostureFailed is the pinned handler's fixed 500 text
// for a failed grant-posture read (pin secrets/handler_tracing.go).
const secretsIAMGrantPostureFailed = "secrets/IAM S3 external-principal grant posture query failed"

// assertSecretsIAMGraphLegDeadline500 checks the answer core gives when
// a plain caller deadline expires inside the graph leg: the handler's
// fixed grant-posture 500, never the 504 graph-deadline envelope and
// never the seam's budget 503, after one stalled statement and no core
// call.
func assertSecretsIAMGraphLegDeadline500(t *testing.T, rec *httptest.ResponseRecorder, graph *secretsIAMGraphFake, core *stubCore, counter *CoreCallCounter) {
	t.Helper()
	body := rec.Body.String()
	if rec.Code != http.StatusInternalServerError || !strings.Contains(body, secretsIAMGrantPostureFailed) {
		t.Fatalf("deadline in the graph leg = %d %q, want the fixed grant-posture 500", rec.Code, body)
	}
	if strings.Contains(body, "graph query exceeded its deadline") || strings.Contains(body, "request budget") || rec.Header().Get("Retry-After") != "" {
		t.Errorf("answer %q (Retry-After %q) carries the 504 face or the seam budget 503, want the library's 500 alone", body, rec.Header().Get("Retry-After"))
	}
	if stmts, _ := graph.recorded(); len(stmts) != 1 {
		t.Errorf("graph statements = %d, want 1 (the first stalls past the deadline)", len(stmts))
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "secrets-iam summary deadline in the graph leg")
}

// TestSecretsIAMSummaryBudgetExpiresInGraphLeg pins what the lane
// answers when the seam's request budget expires inside the graph leg
// (docs/decisions/secrets-iam-graph-errors.md, "Deadlines inside the
// graph leg"): the findings runner keeps a plain caller deadline raw,
// as pinned core's reader does, so the handler writes its fixed
// grant-posture 500; because the library wrote, the seam's own budget
// 503 does not fire.
func TestSecretsIAMSummaryBudgetExpiresInGraphLeg(t *testing.T) {
	t.Parallel()

	graph := &secretsIAMGraphFake{stall: true}
	srv, handler, core, counter := secretsIAMServer(t, secretsIAMSummaryMux(t, secretsIAMSummarySeed(), graph), true)
	srv.findingsBudget = 50 * time.Millisecond
	rec := serveSecretsIAMIdentical(handler, secretsIAMPostureSummaryTarget, "", nil)
	assertSecretsIAMGraphLegDeadline500(t, rec, graph, core, counter)
}

// TestSecretsIAMSummaryHandlerBoundExpiresInGraphLeg pins the same 500
// under the default 30 s seam budget: the pinned grant-posture store
// bounds its five statements with a plain 10 s deadline of its own,
// which expires first (the runner's 10 s statement budget is derived
// after it, so it never fires first) and stays raw.
func TestSecretsIAMSummaryHandlerBoundExpiresInGraphLeg(t *testing.T) {
	t.Parallel()

	graph := &secretsIAMGraphFake{stall: true}
	_, handler, core, counter := secretsIAMServer(t, secretsIAMSummaryMux(t, secretsIAMSummarySeed(), graph), true)
	start := time.Now()
	rec := serveSecretsIAMIdentical(handler, secretsIAMPostureSummaryTarget, "", nil)
	if elapsed := time.Since(start); elapsed < 9*time.Second || elapsed > 20*time.Second {
		t.Fatalf("answer after %v, want the handler's 10 s bound", elapsed)
	}
	assertSecretsIAMGraphLegDeadline500(t, rec, graph, core, counter)
}
