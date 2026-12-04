// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// GET /api/v0/iac/resources graph status classes (arbiter ruling on the
// resources live claim; census docs/decisions/iac-census.md "Error
// shapes"). Each case runs through the full dest handler, the real
// pinned library handler, and a real graphread.QueryRunner over a
// session double, so the only bridge under test is the production one:
// QueryRunner re-faces a session failure as graphread.CoreGraphError,
// whose text core's handler matches against its own sentinels. These
// tests are the drift guard for that text bridge on every coreserve or
// parent pin bump: a pin whose sentinel text moves turns the 503 and
// 504 here into the fixed 500.

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// iacResourcesGraphStatus serves one resources call over graph and
// returns the answer; core must never be contacted.
func iacResourcesGraphStatus(t *testing.T, graph *iacGraphFake, budget time.Duration) (int, string, http.Header) {
	t.Helper()
	srv, handler, core, counter := iacServer(t, iacSeededMux(t, iacSeed(), graph), true, true)
	if budget > 0 {
		srv.findingsBudget = budget
	}
	rec := serveIaC(handler, iacValidRequests()[0], "", nil)
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "iac resources graph status")
	if graph.calls.Load() == 0 {
		t.Fatal("the graph leg never ran: the status class is not the graph's")
	}
	return rec.Code, rec.Body.String(), rec.Header()
}

// TestIaCResourcesGraphUnavailableIs503WithRetryAfter: a graph outage
// answers 503 with Retry-After.
func TestIaCResourcesGraphUnavailableIs503WithRetryAfter(t *testing.T) {
	t.Parallel()

	code, body, header := iacResourcesGraphStatus(t, &iacGraphFake{err: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}}, 0)
	if code != http.StatusServiceUnavailable || header.Get("Retry-After") == "" {
		t.Fatalf("outage = %d Retry-After %q %q, want 503 with Retry-After", code, header.Get("Retry-After"), body)
	}
}

// TestIaCResourcesGraphDeadlineIs504: a graph deadline answers 504.
func TestIaCResourcesGraphDeadlineIs504(t *testing.T) {
	t.Parallel()

	code, body, _ := iacResourcesGraphStatus(t, &iacGraphFake{err: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline", Code: "Neo.ClientError.Transaction.TransactionTimedOut"}}, 0)
	if code != http.StatusGatewayTimeout {
		t.Fatalf("deadline = %d %q, want 504", code, body)
	}
	if strings.Contains(body, "Neo.") {
		t.Fatalf("deadline body leaks the Neo.* code: %q", body)
	}
}

// TestIaCResourcesGraphUnclassifiedIsTheFixed500: any other graph
// failure answers the handler's fixed 500 with no driver text.
func TestIaCResourcesGraphUnclassifiedIsTheFixed500(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{
		"failed verdict": &graphread.ReadError{Sentinel: graphread.ErrGraphReadFailed, Reason: "server", Code: "Neo.DatabaseError.General.UnknownError"},
		"raw error":      errors.New("bolt: connection to internal-graph-3:7687 reset"),
	} {
		code, body, _ := iacResourcesGraphStatus(t, &iacGraphFake{err: err}, 0)
		if code != http.StatusInternalServerError || !strings.Contains(body, "IaC resource graph read failed") {
			t.Errorf("%s = %d %q, want the fixed 500", name, code, body)
		}
		if strings.Contains(body, "internal-graph-3") || strings.Contains(body, "Neo.") {
			t.Errorf("%s leaks driver text: %q", name, body)
		}
	}
}

// TestIaCResourcesBudgetExpiresInsideTheGraphLeg answers the arbiter's
// question: the seam's request budget can expire while the graph
// statement runs (the PG legs are already done). The findings runner
// (graphread.QueryRunner.ForFindingsLane, the one derivation boot and
// this fake share) follows core's caller-deadline policy: an expired
// plain caller deadline passes through as the raw
// context.DeadlineExceeded, which core's handler maps to nothing, so
// the answer is its fixed 500 "IaC resource graph read failed", as core
// answers it. Not 504 (that is only the runner's own statement budget
// or a server-side timeout) and not the seam's 503 (the library wrote).
func TestIaCResourcesBudgetExpiresInsideTheGraphLeg(t *testing.T) {
	t.Parallel()

	start := time.Now()
	code, body, _ := iacResourcesGraphStatus(t, &iacGraphFake{block: true}, 50*time.Millisecond)
	if code != http.StatusInternalServerError || !strings.Contains(body, "IaC resource graph read failed") {
		t.Fatalf("budget expiry in the graph leg = %d %q, want the fixed 500", code, body)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("returned after %v, want the budget to stop the graph statement", elapsed)
	}
}
