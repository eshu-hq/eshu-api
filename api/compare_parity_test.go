// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

type compareParityInput struct {
	name   string
	target string
	body   string
	accept string
}

func compareEnvResponses(t *testing.T, label string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Fatalf("%s: status = %d, want %d\ngot:  %s\nwant: %s", label, got.Code, want.Code, got.Body.String(), want.Body.String())
	}
	if got.Body.String() != want.Body.String() {
		t.Fatalf("%s: body differs\ngot:  %s\nwant: %s", label, got.Body.String(), want.Body.String())
	}
	for _, hdr := range []string{"Content-Type", "Retry-After"} {
		if got.Header().Get(hdr) != want.Header().Get(hdr) {
			t.Errorf("%s: header %s = %q, want %q", label, hdr, got.Header().Get(hdr), want.Header().Get(hdr))
		}
	}
}

// runCompareDualDifferential proves each input against TWO baselines
// over the exact same pinned library mux:
//  1. flag ON through full Server.Handler vs standalone coreserve mux
//  2. flag ON through full Server.Handler vs flag OFF forwarding to the
//     same pinned coreserve mux as core origin
func runCompareDualDifferential(t *testing.T, inputs []compareParityInput, library http.Handler) {
	t.Helper()
	upstream := newLingerServer(t, library)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(skeletonTestKey).
		WithCompareCompute(true).
		WithCompareLibrary(library).
		WithCompareGraphReady(true).
		WithCompareDBReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).
		Handler(DefaultV0Sunset)

	for _, in := range inputs {
		t.Run(in.name, func(t *testing.T) {
			gotOn := serveCompareReq(onHandler, in.target, in.body, in.accept)
			gotOff := serveCompareReq(offHandler, in.target, in.body, in.accept)
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("OFF (%s) = %d %q, want local 503 unconfigured", in.name, gotOff.Code, gotOff.Body.String())
			}

			directTarget := strings.Replace(in.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serveCompareReq(library, directTarget, in.body, in.accept)
			compareEnvResponses(t, "ON vs direct library ("+in.name+")", gotOn, gotDirect)
		})
	}
}

// TestCompareRequestBudgetMatchesDispatchTimeout pins the seam budget
// to the relay dispatch timeout (30 s).
func TestCompareRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()
	if CompareRequestBudget != dispatchTimeout {
		t.Fatalf("CompareRequestBudget = %v, want dispatchTimeout %v", CompareRequestBudget, dispatchTimeout)
	}
}

// TestCompareEnvironmentsParity pins byte-identical differential parity
// across materialized diffs, identical environments, inferred
// environments (exercising PG content_files), unsupported
// environments, missing workloads, handle ladder fallback
// (fetchWorkloadByName), limit truncation, 400 validation errors,
// trailing-slash twin, /api/v1 alias, and both Accept headers.
func TestCompareEnvironmentsParity(t *testing.T) {
	t.Parallel()
	graph := newCompareFakeGraph()
	pg := newCompareFakePG()
	library := compareLibraryOver(t, comparePGDB(t, pg), graph)

	const (
		diffBody        = `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod"}`
		identicalBody   = `{"workload_id":"workload:repo-2:billing","left":"qa","right":"prod"}`
		inferredBody    = `{"workload_id":"workload:repo-1:orders","left":"staging","right":"prod"}`
		unsupportedBody = `{"workload_id":"workload:repo-1:orders","left":"dev","right":"prod"}`
		missingBody     = `{"workload_id":"workload:nope","left":"qa","right":"prod"}`
		handleBody      = `{"workload_id":"workload:orders","left":"qa","right":"prod"}`
		limitBody       = `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod","limit":1}`
	)

	inputs := []compareParityInput{
		{"materialized diff plain", compareTarget, diffBody, ""},
		{"materialized diff envelope", compareTarget, diffBody, EnvelopeMIME},
		{"identical environments plain", compareTarget, identicalBody, ""},
		{"identical environments envelope", compareTarget, identicalBody, EnvelopeMIME},
		{"inferred environment plain", compareTarget, inferredBody, ""},
		{"inferred environment envelope", compareTarget, inferredBody, EnvelopeMIME},
		{"unsupported environment plain", compareTarget, unsupportedBody, ""},
		{"missing workload plain", compareTarget, missingBody, ""},
		{"missing workload envelope", compareTarget, missingBody, EnvelopeMIME},
		{"handle ladder fallback plain", compareTarget, handleBody, ""},
		{"handle ladder fallback envelope", compareTarget, handleBody, EnvelopeMIME},
		{"limit truncation plain", compareTarget, limitBody, ""},
		{"v1 alias plain", "/api/v1/compare/environments", diffBody, ""},
		{"v1 alias envelope", "/api/v1/compare/environments", inferredBody, EnvelopeMIME},
		{"trailing slash 404", compareTarget + "/", diffBody, ""},
		{"trailing slash envelope 404", compareTarget + "/", diffBody, EnvelopeMIME},
		{"v1 trailing slash 404", "/api/v1/compare/environments/", diffBody, ""},
		// 400 validation errors
		{"truncated json", compareTarget, `{"workload_id":`, ""},
		{"truncated json envelope", compareTarget, `{"workload_id":`, EnvelopeMIME},
		{"missing workload_id", compareTarget, `{"left":"qa","right":"prod"}`, ""},
		{"missing left", compareTarget, `{"workload_id":"workload:repo-1:orders","right":"prod"}`, ""},
		{"missing right", compareTarget, `{"workload_id":"workload:repo-1:orders","left":"qa"}`, ""},
	}
	runCompareDualDifferential(t, inputs, library)

	// Assert semantic content of key answers so parity cannot pass on broken empties.
	recDiff := serveCompareReq(library, compareTarget, diffBody, "")
	if recDiff.Code != http.StatusOK || !strings.Contains(recDiff.Body.String(), `"change":"added"`) ||
		!strings.Contains(recDiff.Body.String(), `"change":"removed"`) || strings.Contains(recDiff.Body.String(), "ignored-key") {
		t.Fatalf("diff = %d %s, want added+removed without appsync key", recDiff.Code, recDiff.Body.String())
	}
	recIdent := serveCompareReq(library, compareTarget, identicalBody, "")
	if recIdent.Code != http.StatusOK || !strings.Contains(recIdent.Body.String(), `"confidence":1`) {
		t.Fatalf("identical = %d %s, want confidence 1", recIdent.Code, recIdent.Body.String())
	}
	recInferred := serveCompareReq(library, compareTarget, inferredBody, "")
	if recInferred.Code != http.StatusOK || !strings.Contains(recInferred.Body.String(), `"status":"inferred"`) ||
		!strings.Contains(recInferred.Body.String(), `"confidence":0.35`) {
		t.Fatalf("inferred = %d %s, want status=inferred and confidence=0.35", recInferred.Code, recInferred.Body.String())
	}
	recMissing := serveCompareReq(library, compareTarget, missingBody, "")
	if recMissing.Code != http.StatusOK || !strings.Contains(recMissing.Body.String(), `"Workload 'workload:nope' not found"`) {
		t.Fatalf("missing = %d %s, want not found", recMissing.Code, recMissing.Body.String())
	}
	recHandle := serveCompareReq(library, compareTarget, handleBody, "")
	if recHandle.Code != http.StatusOK || !strings.Contains(recHandle.Body.String(), `"workload:repo-1:orders"`) {
		t.Fatalf("handle = %d %s, want resolved workload:repo-1:orders", recHandle.Code, recHandle.Body.String())
	}
	recSlash := serveCompareReq(library, compareTarget+"/", diffBody, "")
	if recSlash.Code != http.StatusNotFound || !strings.Contains(recSlash.Body.String(), "404 page not found") {
		t.Fatalf("trailing slash = %d %q, want plain 404 page not found", recSlash.Code, recSlash.Body.String())
	}
}

// TestCompareEnvironmentsParityStoreErrors pins error shapes and parity
// across PG list/get failures (fixed 500), unclassified graph failures
// (fixed 500 per step), graph deadline expiry (504), and graph outage
// (503 with Retry-After).
func TestCompareEnvironmentsParityStoreErrors(t *testing.T) {
	t.Parallel()
	const (
		marker = "compare-secret-backend-detail"
		body   = `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod"}`
	)
	for _, tc := range []struct {
		name           string
		inject         func(*compareFakePG, *compareFakeGraph)
		wantStatus     int
		wantSubstr     string
		wantRetryAfter bool
	}{
		{
			name: "pg list files error",
			inject: func(pg *compareFakePG, _ *compareFakeGraph) {
				pg.listErr = errors.New(marker)
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "environment comparison service evidence read failed",
		},
		{
			name: "pg get file content error",
			inject: func(pg *compareFakePG, _ *compareFakeGraph) {
				pg.getErr = errors.New(marker)
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "environment comparison service evidence read failed",
		},
		{
			name: "graph workload lookup error",
			inject: func(_ *compareFakePG, g *compareFakeGraph) {
				g.fail = map[string]error{"MATCH (w:Workload)": errors.New(marker)}
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "environment comparison workload lookup failed",
		},
		{
			name: "graph snapshot lookup error",
			inject: func(_ *compareFakePG, g *compareFakeGraph) {
				g.fail = map[string]error{"MATCH (i:WorkloadInstance)": errors.New(marker)}
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "environment comparison left environment snapshot read failed",
		},
		{
			name: "graph deadline exceeded",
			inject: func(_ *compareFakePG, g *compareFakeGraph) {
				g.fail = map[string]error{"MATCH (w:Workload)": context.DeadlineExceeded}
			},
			wantStatus: http.StatusGatewayTimeout,
			wantSubstr: "graph",
		},
		{
			name: "graph unavailable 503 with Retry-After",
			inject: func(_ *compareFakePG, g *compareFakeGraph) {
				g.fail = map[string]error{"MATCH (w:Workload)": apilibadmin.ErrGraphUnavailable}
			},
			wantStatus:     http.StatusServiceUnavailable,
			wantSubstr:     "graph",
			wantRetryAfter: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pg := newCompareFakePG()
			graph := newCompareFakeGraph()
			tc.inject(pg, graph)
			library := compareLibraryOver(t, comparePGDB(t, pg), graph)
			inputs := []compareParityInput{
				{"plain", compareTarget, body, ""},
				{"envelope", compareTarget, body, EnvelopeMIME},
			}
			runCompareDualDifferential(t, inputs, library)
			rec := serveCompareReq(library, compareTarget, body, "")
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d %q, want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
			if !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.wantSubstr)) {
				t.Errorf("body = %q, want substring %q", rec.Body.String(), tc.wantSubstr)
			}
			if strings.Contains(rec.Body.String(), marker) {
				t.Errorf("body leaked backend error detail: %q", rec.Body.String())
			}
			if tc.wantRetryAfter && rec.Header().Get("Retry-After") == "" {
				t.Errorf("Retry-After empty on graph outage 503")
			}
		})
	}
}

// TestCompareEnvironmentsBudgetExpiry pins the 30 s budget expiry 503
// with Retry-After: 1 and outcomeLocalRetryable telemetry for both
// plain JSON and envelope Accept headers.
func TestCompareEnvironmentsBudgetExpiry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		accept     string
		wantSubstr string
	}{
		{"plain", "", `"error_code":"backend_unavailable"`},
		{"envelope", EnvelopeMIME, `"error":{"code":"backend_unavailable"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCompareHarness(t, silentRepositoriesLibrary{}, true, true)
			h.srv.WithCompareRequestBudget(20 * time.Millisecond)

			rec := serveCompareReq(h.handler, compareTarget, compareParityBody, tc.accept)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d %q, want 503", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != compareBudgetRetryAfter {
				t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), compareBudgetRetryAfter)
			}
			body := rec.Body.String()
			if !strings.Contains(body, tc.wantSubstr) ||
				!strings.Contains(body, "did not answer within the request budget") ||
				!strings.Contains(body, `"reason":"timeout"`) {
				t.Errorf("body = %q, want %q, budget expiry message, and timeout reason", body, tc.wantSubstr)
			}
			if got := h.tel.snapshot().dispatches["compare"][viaNative][outcomeLocalRetryable]; got != 1 {
				t.Errorf("local_retryable_503 = %d, want 1", got)
			}
			if h.core.hits != 0 {
				t.Errorf("core hits = %d, want 0", h.core.hits)
			}
		})
	}
}
