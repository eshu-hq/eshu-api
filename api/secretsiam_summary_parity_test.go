// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Posture-summary differential parity (eshu-hq/eshu-api#271, census
// docs/decisions/secrets-iam-census.md "Handler-valid differential
// request set" and "Error shapes"): the flag-ON answer must be
// byte-identical to the pinned library mux served standalone and to
// the flag-OFF answer relayed from a core origin running that same
// mux, with and without the envelope Accept. Covered: success with
// non-zero buckets and grant counts, the empty rollup (null bucket
// arrays, zero grants), the 400s with no store call, the slash twin,
// subtree spelling and v1 alias, a PG failure (fixed 500, graph never
// asked), the graph faces (unavailable 503 with Retry-After, deadline
// 504, unclassified fixed 500), and the relay classes.

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// secretsIAMSummaryParityTargets is the summary request set.
func secretsIAMSummaryParityTargets() []secretsIAMParityInput {
	return []secretsIAMParityInput{
		{"summary scope", secretsIAMPostureSummaryTarget},
		{"summary ignores limit", secretsIAMPostureSummaryTarget + "&limit=10"},
		{"summary no scope", secretsIAMPostureSummaryPath},
		{"summary blank scope", secretsIAMPostureSummaryPath + "?scope_id="},
		{"summary space scope", secretsIAMPostureSummaryPath + "?scope_id=%20"},
		{"summary slash twin", secretsIAMPostureSummaryPath + "/?scope_id=S"},
		{"summary subtree spelling", secretsIAMPostureSummaryPath + "/extra?scope_id=S"},
		{"summary v1 alias", "/api/v1/secrets-iam/posture-summary?scope_id=S"},
	}
}

// secretsIAMSummaryOneTarget is the single success request.
var secretsIAMSummaryOneTarget = []secretsIAMParityInput{{"summary", secretsIAMPostureSummaryTarget}}

// TestSecretsIAMSummaryParityShaped runs the summary request set over
// non-zero buckets and grant counts.
func TestSecretsIAMSummaryParityShaped(t *testing.T) {
	t.Parallel()

	db, graph := secretsIAMSummarySeed(), &secretsIAMGraphFake{}
	runSecretsIAMLibraryDifferential(t, "summary-shaped", secretsIAMSummaryMux(t, db, graph), secretsIAMSummaryParityTargets(), nil, true)
	if stmts, _ := graph.recorded(); len(stmts) == 0 || db.queries.Load() == 0 {
		t.Fatal("the shaped differential reached neither store: the parity is vacuous")
	}
}

// TestSecretsIAMSummaryStatusClasses pins that the shaped and failure
// worlds really exercise the classes the census names, so a fake that
// answered one status everywhere cannot pass the differential.
func TestSecretsIAMSummaryStatusClasses(t *testing.T) {
	t.Parallel()

	canary := errors.New("driver exploded at bolt://canary-host:7687 password=hunter2")
	for name, tc := range map[string]struct {
		db         *secretsIAMFakeDB
		graph      *secretsIAMGraphFake
		target     string
		code       int
		body       []string
		retryAfter bool
		graphRuns  int
	}{
		"shaped": {secretsIAMSummarySeed(), &secretsIAMGraphFake{}, secretsIAMPostureSummaryTarget, http.StatusOK, []string{
			`"identity_trust_chains_by_state":[{"bucket":"exact","count":2},{"bucket":"partial","count":1}]`,
			`"posture_gaps_by_gap_type":[{"bucket":"missing_binding","count":2},{"bucket":"unknown","count":1}]`,
			`"total_grants":4`, `"public_grants":1`, `"cross_account_grants":2`, `"service_principal_grants":3`,
			`"grants_by_resolution_mode":[{"bucket":"exact","count":2},{"bucket":"unknown","count":2}]`,
		}, false, 5},
		"empty": {&secretsIAMFakeDB{}, &secretsIAMGraphFake{empty: true}, secretsIAMPostureSummaryTarget, http.StatusOK, []string{
			`"identity_trust_chains_by_state":null`, `"total_grants":0`, `"grants_by_outcome":null`,
		}, false, 5},
		"no scope": {secretsIAMSummarySeed(), &secretsIAMGraphFake{}, secretsIAMPostureSummaryPath, http.StatusBadRequest, []string{`scope_id is required`}, false, 0},
		"pg failure": {&secretsIAMFakeDB{fail: true}, &secretsIAMGraphFake{}, secretsIAMPostureSummaryTarget, http.StatusInternalServerError, []string{
			`posture summary query failed`,
		}, false, 0},
		"graph unavailable": {
			secretsIAMSummarySeed(), &secretsIAMGraphFake{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}},
			secretsIAMPostureSummaryTarget, http.StatusServiceUnavailable,
			[]string{`graph temporarily unavailable`},
			true, 2,
		},
		"graph deadline": {
			secretsIAMSummarySeed(), &secretsIAMGraphFake{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}},
			secretsIAMPostureSummaryTarget, http.StatusGatewayTimeout,
			[]string{`graph query exceeded its deadline`},
			false, 1,
		},
		"graph unclassified": {
			secretsIAMSummarySeed(), &secretsIAMGraphFake{runErr: canary},
			secretsIAMPostureSummaryTarget, http.StatusInternalServerError,
			[]string{`S3 external-principal grant posture query failed`},
			false, 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, handler, core := secretsIAMServer(t, secretsIAMSummaryMux(t, tc.db, tc.graph), true)
			rec := serveSecretsIAMIdentical(handler, tc.target, "", nil)
			if rec.Code != tc.code {
				t.Fatalf("code = %d %q, want %d", rec.Code, rec.Body.String(), tc.code)
			}
			for _, want := range tc.body {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("body %q, want it to contain %q", rec.Body.String(), want)
				}
			}
			if got := rec.Header().Get("Retry-After") != ""; got != tc.retryAfter {
				t.Errorf("Retry-After present = %v, want %v", got, tc.retryAfter)
			}
			for _, leak := range []string{"canary-host", "hunter2", "bolt://", "MATCH", "internal-db-7", "fact_records"} {
				if strings.Contains(rec.Body.String(), leak) {
					t.Errorf("body leaks %q: %q", leak, rec.Body.String())
				}
			}
			if stmts, _ := tc.graph.recorded(); len(stmts) != tc.graphRuns {
				t.Errorf("graph statements = %d, want %d", len(stmts), tc.graphRuns)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
		})
	}
}

// TestSecretsIAMSummaryParityEmptyAndFailures runs the empty rollup,
// the PG failure, and every graph face through both parity legs.
func TestSecretsIAMSummaryParityEmptyAndFailures(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		db    *secretsIAMFakeDB
		graph *secretsIAMGraphFake
	}{
		"empty":              {&secretsIAMFakeDB{}, &secretsIAMGraphFake{empty: true}},
		"pg-failure":         {&secretsIAMFakeDB{fail: true}, &secretsIAMGraphFake{}},
		"graph-unavailable":  {secretsIAMSummarySeed(), &secretsIAMGraphFake{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}}},
		"graph-deadline":     {secretsIAMSummarySeed(), &secretsIAMGraphFake{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}}},
		"graph-unclassified": {secretsIAMSummarySeed(), &secretsIAMGraphFake{runErr: errors.New("driver exploded")}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runSecretsIAMLibraryDifferential(t, "summary-"+name, secretsIAMSummaryMux(t, tc.db, tc.graph), secretsIAMSummaryOneTarget, nil, true)
		})
	}
}

// TestSecretsIAMSummaryParityForeignCredentialClasses pins that foreign credential
// classes (non-key Bearers, session cookies) fail closed identically
// with local 401 on both flag-ON and flag-OFF legs, with zero core
// contact and zero library calls.
func TestSecretsIAMSummaryParityForeignCredentialClasses(t *testing.T) {
	t.Parallel()

	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
	} {
		library := secretsIAMSummaryMux(t, secretsIAMSummarySeed(), &secretsIAMGraphFake{})
		runSecretsIAMLibraryDifferential(t, "summary-relay/"+name, library, secretsIAMSummaryOneTarget, headers, false)
	}
}

// TestSecretsIAMSummaryGraphStatementsCarryOnlyTheScope pins the
// parameter bag the graph leg sends: exactly the caller's scope_id on
// each of the five statements.
func TestSecretsIAMSummaryGraphStatementsCarryOnlyTheScope(t *testing.T) {
	t.Parallel()

	graph := &secretsIAMGraphFake{}
	_, handler, _ := secretsIAMServer(t, secretsIAMSummaryMux(t, secretsIAMSummarySeed(), graph), true)
	if rec := serveSecretsIAMIdentical(handler, secretsIAMPostureSummaryPath+"?scope_id=scope-42", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("summary = %d %q", rec.Code, rec.Body.String())
	}
	stmts, params := graph.recorded()
	if len(stmts) != 5 {
		t.Fatalf("graph statements = %d, want 5", len(stmts))
	}
	for i, p := range params {
		if len(p) != 1 || p["scope_id"] != "scope-42" {
			t.Errorf("statement %d params = %v, want only scope_id=scope-42", i, p)
		}
	}
}
