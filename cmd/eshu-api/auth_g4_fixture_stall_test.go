// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// g4IssueFailedRows counts the token_lifecycle rows a failed token create
// appended.
func g4IssueFailedRows(t *testing.T, f *g4Fixture) int {
	t.Helper()
	return g4Scalar(t, f.owner, `SELECT count(*) FROM governance_audit_events
WHERE event_type = 'token_lifecycle' AND reason_code = 'api_token_issue_failed'`)
}

// TestFixture_AuthG4AuditSurvivesExpiredRequest stalls only the token
// write on the cohesive AuthWrite pool (#889: one pool serves session
// resolution, admin reads, and writes, so a stalled pool cannot be
// isolated to writes). An EXCLUSIVE lock on identity_token_metadata
// held by the owner lets SELECTs through (the chain and the policy
// read resolve) but blocks the create's INSERT, so the token create
// hits the lane deadline inside the store call and the library
// appends its token_lifecycle denial on a request context that is
// already over:
//
//   - the client gets the write lane's outcome-unknown 503 (no
//     Retry-After) within the budget plus slack, never the library's late
//     400;
//   - the audit row still lands on the audit pool, through the G4 wiring
//     decorator, and the shared counter files no error;
//   - the GET list, a read, keeps the G2 retryable 503 with Retry-After.
//
// The control builds the same mux with the raw audit-pool store as the
// wiring's GovernanceAudit (the trap the decorator closes) and serves the
// same create under the same deadline: its audit row is lost.
func TestFixture_AuthG4AuditSurvivesExpiredRequest(t *testing.T) {
	f := newG4Fixture(t)
	core, calls := failingCore(t)
	env := g4FixtureEnv(t, f)
	dest, lib, pools := g4Dest(t, core.URL, env)
	lockTokens := func(mode string) func() {
		conn, err := f.owner.Conn(context.Background())
		if err != nil {
			t.Fatalf("owner conn for lock: %v", err)
		}
		tx, err := conn.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("begin lock tx: %v", err)
		}
		if _, err := tx.ExecContext(context.Background(), "LOCK TABLE identity_token_metadata IN "+mode+" MODE"); err != nil {
			t.Fatalf("lock identity_token_metadata %s: %v", mode, err)
		}
		return func() {
			_ = tx.Rollback()
			_ = conn.Close()
		}
	}
	unlock := lockTokens("EXCLUSIVE")
	defer func() { unlock() }()
	create := g4Case{method: http.MethodPost, path: "/api/v0/auth/local/api-tokens", body: g4TokenBody("g4-stall"), apply: bearer(g2FixtureKey)}

	start := time.Now()
	rec := g4Raw(dest, create)
	elapsed := time.Since(start)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" ||
		!strings.Contains(body, `"backend_unavailable"`) || !strings.Contains(body, "outcome unknown, verify before retrying") ||
		!strings.Contains(body, `"reason":"outcome_unknown"`) {
		t.Fatalf("stalled create = %d %q (Retry-After %q), want the outcome-unknown 503 without Retry-After",
			rec.Code, body, rec.Header().Get("Retry-After"))
	}
	if limit := api.AuthG2RequestBudget + stallSlack; elapsed > limit {
		t.Errorf("stalled create took %s, want under %s", elapsed, limit)
	}
	if n := g4IssueFailedRows(t, f); n != 1 {
		t.Fatalf("api_token_issue_failed rows = %d after an expired create, want 1: the audit row was lost", n)
	}
	if n := auditCounter(t, lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v, want 0", n)
	}

	// The list is a read: only ACCESS EXCLUSIVE blocks its SELECT.
	unlock()
	unlock = lockTokens("ACCESS EXCLUSIVE")
	list := g4Raw(dest, g4Case{method: http.MethodGet, path: "/api/v0/auth/local/api-tokens", apply: csrfCookie(g2CookieValid, "")})
	if list.Code != http.StatusServiceUnavailable || list.Header().Get("Retry-After") == "" ||
		!strings.Contains(list.Body.String(), `"backend_unavailable"`) {
		t.Errorf("stalled list = %d %q (Retry-After %q), want the G2 retryable 503", list.Code, list.Body.String(), list.Header().Get("Retry-After"))
	}

	// The control create must stall at the write again, not in the
	// chain's reads: back to EXCLUSIVE (SELECTs pass, INSERT blocks).
	unlock()
	unlock = lockTokens("EXCLUSIVE")
	sw, _ := pools.DB()
	audit, _ := pools.AuditDB()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	trap, _, err := buildAuthLibraryMux(lib, authLibraryInputs{
		getenv: bootEnv(env), apiKey: g2FixtureKey, cookieSecure: coreserve.CookieSecureAuto,
		bootstrapMode: "generated", pools: pools, log: log,
	}, lib.chain, authMuxClass{wave: "trap", db: sw, audit: coreserve.NewGovernanceAuditStore(audit, nil, log)})
	if err != nil {
		t.Fatalf("build the raw-store control mux: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), api.AuthG2RequestBudget)
	defer cancel()
	trap.ServeHTTP(httptest.NewRecorder(), create.request().WithContext(ctx))
	if n := g4IssueFailedRows(t, f); n != 1 {
		t.Fatalf("control: api_token_issue_failed rows = %d, want still 1: the raw store kept a row on an expired request, so the trap is not real", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
