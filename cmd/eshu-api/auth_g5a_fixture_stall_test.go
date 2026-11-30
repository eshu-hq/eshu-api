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
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g5aLoginErrorRows counts the identity_authentication rows a failed
// (store error) login appended.
func g5aLoginErrorRows(t *testing.T, f *g5aFixture) int {
	t.Helper()
	return g5aRows(t, f.owner, `SELECT count(*) FROM governance_audit_events WHERE reason_code = 'local_login_error'`)
}

// TestFixture_AuthG5aAuditSurvivesExpiredRequest stalls only the
// identity_login pool (a wire server that answers the primary-pin probes
// and never a library query) with the session and audit pools live. An
// anonymous login then hits the lane deadline inside the credential read,
// so the library appends its local_login_error denial on a request context
// that is already over:
//
//   - the client gets the write lane's outcome-unknown 503 (no
//     Retry-After) within the budget plus slack, never the library's late
//     401;
//   - the audit row still lands on the audit pool, through the G4
//     decorator the G5a wiring reuses, and the shared counter files no
//     error.
//
// The control builds the same mux with the raw audit-pool store as the
// wiring's GovernanceAudit and serves the same login under the same
// deadline: its audit row is lost.
func TestFixture_AuthG5aAuditSurvivesExpiredRequest(t *testing.T) {
	f := newG5aFixture(t)
	core, calls := failingCore(t)
	pg := newStallPG(t, true)
	env := g5aFixtureEnv(t, f)
	env[authwrite.IdentityLoginDSNEnv] = "postgres://g5astall_login@/eshu?sslmode=disable&host=" + pg.dir
	dest, lib, pools := g5aDest(t, core.URL, env)
	login := g5aPost("login", g5aLoginPath, g5aLoginBody(g5aUser, g5aPassword, "", ""), g5aNoCred)

	start := time.Now()
	rec := g4Raw(dest, login)
	elapsed := time.Since(start)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" ||
		!strings.Contains(body, `"backend_unavailable"`) || !strings.Contains(body, "outcome unknown, verify before retrying") ||
		!strings.Contains(body, `"reason":"outcome_unknown"`) {
		t.Fatalf("stalled login = %d %s (Retry-After %q), want the outcome-unknown 503 without Retry-After",
			rec.Code, g5aRedact(body), rec.Header().Get("Retry-After"))
	}
	if limit := api.AuthG2RequestBudget + stallSlack; elapsed > limit {
		t.Errorf("stalled login took %s, want under %s", elapsed, limit)
	}
	if n := g5aLoginErrorRows(t, f); n != 1 {
		t.Fatalf("local_login_error rows = %d after an expired login, want 1: the audit row was lost", n)
	}
	if n := auditCounter(t, lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v, want 0", n)
	}

	loginDB, _ := pools.DB(authwrite.IdentityLogin)
	audit, _ := pools.DB(authwrite.Audit)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	trap, _, err := buildAuthLibraryMux(lib, authLibraryInputs{
		getenv: bootEnv(env), apiKey: g2FixtureKey, cookieSecure: coreserve.CookieSecureAuto,
		bootstrapMode: "generated", pools: pools, log: log,
	}, lib.chain, authMuxClass{wave: "trap", db: loginDB, audit: coreserve.NewGovernanceAuditStore(audit, nil, log)})
	if err != nil {
		t.Fatalf("build the raw-store control mux: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), api.AuthG2RequestBudget)
	defer cancel()
	trap.ServeHTTP(httptest.NewRecorder(), login.request().WithContext(ctx))
	if n := g5aLoginErrorRows(t, f); n != 1 {
		t.Fatalf("control: local_login_error rows = %d, want still 1: the raw store kept a row on an expired request, so the trap is not real", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
