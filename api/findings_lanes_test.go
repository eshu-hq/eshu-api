// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Findings lane seam (findings drive PR1, #271 posture-summary,
// #444 Terraform config-vs-state drift, #369 AWS runtime-drift
// findings, and #410 dead IaC): the six flags, the per-route selector,
// the readiness gate, the request budget, and the dispatch outcomes. The
// flipped W8a wave routes are the five secrets/IAM GETs (four PG-only,
// posture-summary PG plus graph), POST
// /api/v0/terraform/config-state-drift/findings (PG-only), and POST
// /api/v0/aws/runtime-drift/findings (PG-only). The documentation
// routes flip on their D4 entries (documentation_lane_test.go) and
// the six IaC routes (including POST /api/v0/iac/dead behind
// ESHU_API_IAC_DEAD_COMPUTE) inside RequireAuth
// (iac_compute_pattern_test.go).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// secretsIAMFlippedPaths are the four PG-only routes PR1 flips;
// posture-summary (secretsIAMPostureSummaryPath) is flipped too but
// needs the graph, so its suites live in secretsiam_summary_*_test.go.
var secretsIAMFlippedPaths = []string{
	"/api/v0/secrets-iam/identity-trust-chains",
	"/api/v0/secrets-iam/posture-gaps",
	"/api/v0/secrets-iam/privilege-posture-observations",
	"/api/v0/secrets-iam/secret-access-paths",
}

// TestFindingsFlagsParseLikeSiblings pins each flag's parse: "1" or
// "true" (trimmed, any case) is on, anything else is off, and the
// six flags are independent.
func TestFindingsFlagsParseLikeSiblings(t *testing.T) {
	t.Parallel()

	names := map[string]func(FindingsFlags) bool{
		DocumentationComputeEnvVar:   func(f FindingsFlags) bool { return f.Documentation },
		SecretsIAMComputeEnvVar:      func(f FindingsFlags) bool { return f.SecretsIAM },
		IaCComputeEnvVar:             func(f FindingsFlags) bool { return f.IaC },
		IaCDeadComputeEnvVar:         func(f FindingsFlags) bool { return f.IaCDead },
		TerraformDriftComputeEnvVar:  func(f FindingsFlags) bool { return f.TerraformDrift },
		AWSRuntimeDriftComputeEnvVar: func(f FindingsFlags) bool { return f.AWSRuntimeDrift },
	}
	want := map[string]string{
		DocumentationComputeEnvVar:   "ESHU_API_DOCUMENTATION_COMPUTE",
		SecretsIAMComputeEnvVar:      "ESHU_API_SECRETS_IAM_COMPUTE",
		IaCComputeEnvVar:             "ESHU_API_IAC_COMPUTE",
		IaCDeadComputeEnvVar:         "ESHU_API_IAC_DEAD_COMPUTE",
		TerraformDriftComputeEnvVar:  "ESHU_API_TERRAFORM_DRIFT_COMPUTE",
		AWSRuntimeDriftComputeEnvVar: "ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE",
	}
	for name, get := range names {
		if name != want[name] {
			t.Errorf("flag name %q drifted", name)
		}
		for value, on := range map[string]bool{"1": true, "true": true, " TRUE ": true, "True": true, "": false, "0": false, "yes": false, "on": false, "false": false} {
			flags := FindingsFlagsFromEnv(func(k string) string {
				if k == name {
					return value
				}
				return ""
			})
			if get(flags) != on {
				t.Errorf("%s=%q: on = %v, want %v", name, value, get(flags), on)
			}
			if flags.Any() != on {
				t.Errorf("%s=%q: Any = %v, want %v", name, value, flags.Any(), on)
			}
			for other, getOther := range names {
				if other != name && getOther(flags) {
					t.Errorf("%s=%q switched %s on too", name, value, other)
				}
			}
		}
	}
	if FindingsFlagsFromEnv(func(string) string { return "" }).Any() {
		t.Error("an empty environment must leave every findings flag off")
	}
}

// TestFindingsSelectorFlipsExactlyTheFiveRoutes (historical name kept
// for W8a contract references) pins the findings selector over the W8a
// wave table (now seven W8a routes total): secretsIAMTerminal claims only
// the five secrets/IAM GETs, terraformDriftTerminal claims only POST
// /api/v0/terraform/config-state-drift/findings, awsRuntimeDriftTerminal
// claims only POST /api/v0/aws/runtime-drift/findings (#369), and every
// other wave entry keeps its existing terminal. The documentation
// selector claims only D4 entries
// (TestDocumentationSelectorClaimsExactlyTheSixRoutes), and the IaC
// selector claims no W8a path (its routes sit in RequireAuth, pinned by
// TestIaCSelectorIsOneCasePerRoute).
func TestFindingsSelectorFlipsExactlyTheFiveRoutes(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	secretsFlipped := map[string]bool{secretsIAMPostureSummaryPath: true}
	for _, p := range secretsIAMFlippedPaths {
		secretsFlipped[p] = true
	}
	flipped := map[string]bool{
		terraformDriftFindingsPath:  true,
		awsRuntimeDriftFindingsPath: true,
	}
	for p, ok := range secretsFlipped {
		flipped[p] = ok
	}
	claimed := 0
	for _, entry := range w8aWave {
		got := srv.findingsTerminal(entry.Path) != nil
		if got {
			claimed++
		}
		if got != flipped[entry.Path] {
			t.Errorf("%s %s: findings selector claims = %v, want %v", entry.Method, entry.Path, got, flipped[entry.Path])
		}
		if gotSec := srv.secretsIAMTerminal(entry.Path) != nil; gotSec != secretsFlipped[entry.Path] {
			t.Errorf("%s %s: secretsIAM selector claims = %v, want %v", entry.Method, entry.Path, gotSec, secretsFlipped[entry.Path])
		}
		if gotDrift := srv.terraformDriftTerminal(entry.Path) != nil; gotDrift != (entry.Path == terraformDriftFindingsPath) {
			t.Errorf("%s %s: terraformDrift selector claims = %v, want %v", entry.Method, entry.Path, gotDrift, entry.Path == terraformDriftFindingsPath)
		}
		if gotAWS := srv.awsRuntimeDriftTerminal(entry.Path) != nil; gotAWS != (entry.Path == awsRuntimeDriftFindingsPath) {
			t.Errorf("%s %s: awsRuntimeDrift selector claims = %v, want %v", entry.Method, entry.Path, gotAWS, entry.Path == awsRuntimeDriftFindingsPath)
		}
		if srv.documentationTerminal(entry.Path) != nil || srv.iacTerminal(entry.Path) != nil {
			t.Errorf("%s: no W8a entry belongs to the documentation or IaC selectors", entry.Path)
		}
	}
	if claimed != len(flipped) {
		t.Errorf("wave entries claimed = %d, want %d", claimed, len(flipped))
	}
	if srv.findingsTerminal("/api/v0/iac/dead") == nil {
		t.Errorf("/api/v0/iac/dead: not claimed by the findings selector, want IaC dead routed terminal")
	}
	for _, p := range []string{
		"/api/v0/iac/dead/",
		"/api/v0/iac",
		"/api/v0/repositories",
	} {
		if srv.findingsTerminal(p) != nil {
			t.Errorf("%s: claimed by the findings selector, want nil", p)
		}
	}
}

// TestFindingsLocalGate pins the seam's readiness order: no library,
// or a library without a probed reader, answers the not-configured 503
// before the library is touched (the library answers 500 over a nil
// DB, never the lane's 503); a ready library serves.
func TestFindingsLocalGate(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		library  bool
		dbReady  bool
		wantCode int
		wantCall int64
	}{
		"no library":        {false, true, http.StatusServiceUnavailable, 0},
		"reader not probed": {true, false, http.StatusServiceUnavailable, 0},
		"ready":             {true, true, http.StatusOK, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			srv := NewServer("http://core.invalid", skeletonTestKey).WithFindingsFlags(FindingsFlags{SecretsIAM: true}).WithFindingsDBReady(tc.dbReady)
			if tc.library {
				srv.WithFindingsLibrary(library)
			}
			rec := httptest.NewRecorder()
			srv.serveFindingsLocalAs(rec, authedRequest(http.MethodGet, secretsIAMFlippedPaths[0]+"?scope_id=S&limit=10"), true, true, false)
			if rec.Code != tc.wantCode {
				t.Fatalf("code = %d %q, want %d", rec.Code, rec.Body.String(), tc.wantCode)
			}
			if tc.wantCode == http.StatusServiceUnavailable {
				if !strings.Contains(rec.Body.String(), "findings compute is not configured") || rec.Header().Get("Retry-After") != "" {
					t.Fatalf("503 = %q Retry-After %q, want the not-configured 503 without Retry-After", rec.Body.String(), rec.Header().Get("Retry-After"))
				}
			}
			if got := library.callCount(); got != tc.wantCall {
				t.Fatalf("library calls = %d, want %d", got, tc.wantCall)
			}
		})
	}
}

// TestFindingsOnStillRequiresACoreOrigin pins the sibling-lane
// convention the censuses state: flag ON makes zero core calls, but
// with no core origin every flipped route of both wired families
// answers the local 503 (no Retry-After) before the library is
// touched, even with both stores ready. Zero core calls is not core
// independence.
func TestFindingsOnStillRequiresACoreOrigin(t *testing.T) {
	t.Parallel()

	var targets []string
	for _, p := range append([]string{secretsIAMPostureSummaryPath}, secretsIAMFlippedPaths...) {
		targets = append(targets, p+"?scope_id=S&limit=10")
	}
	targets = append(targets, documentationRouteTargets...)
	for _, target := range targets {
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("", skeletonTestKey).
			WithFindingsFlags(FindingsFlags{Documentation: true, SecretsIAM: true}).
			WithFindingsLibrary(library).WithFindingsDBReady(true).WithFindingsGraphReady(true)
		rec := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") ||
			rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s = %d %q Retry-After %q, want the unconfigured-origin 503 without Retry-After",
				target, rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("%s: library calls = %d, want 0", target, got)
		}
	}
}

// TestFindingsGraphGate pins the graph half of the gate: a
// graph-legged serve answers the not-configured 503 until the boot
// reports the graph ready.
func TestFindingsGraphGate(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("http://core.invalid", skeletonTestKey).WithFindingsLibrary(library).WithFindingsDBReady(true)
	rec := httptest.NewRecorder()
	srv.serveFindingsLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/secrets-iam/posture-summary?scope_id=S"), true, true, true)
	if rec.Code != http.StatusServiceUnavailable || library.callCount() != 0 {
		t.Fatalf("graph unready = %d with %d library calls, want the 503 and none", rec.Code, library.callCount())
	}
	srv.WithFindingsGraphReady(true)
	rec = httptest.NewRecorder()
	srv.serveFindingsLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/secrets-iam/posture-summary?scope_id=S"), true, true, true)
	if rec.Code != http.StatusOK || library.callCount() != 1 {
		t.Fatalf("graph ready = %d with %d library calls, want the library 200", rec.Code, library.callCount())
	}
}

// findingsStallingLibrary returns without writing once the request context
// ends: the shape a library stuck on a dead pool takes.
type findingsStallingLibrary struct{}

func (findingsStallingLibrary) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
}

// TestFindingsRequestBudgetExpiry pins the sibling budget shape: a
// library that never answers within the budget becomes the lane's
// retryable 503 with Retry-After 1, never an empty 200.
func TestFindingsRequestBudgetExpiry(t *testing.T) {
	t.Parallel()

	if FindingsRequestBudget != 30*time.Second {
		t.Fatalf("FindingsRequestBudget = %v, want the sibling 30s", FindingsRequestBudget)
	}
	srv := NewServer("http://core.invalid", skeletonTestKey).WithFindingsLibrary(findingsStallingLibrary{}).WithFindingsDBReady(true)
	srv.findingsBudget = 20 * time.Millisecond
	rec := httptest.NewRecorder()
	srv.serveFindingsLocalAs(rec, authedRequest(http.MethodGet, secretsIAMFlippedPaths[1]+"?scope_id=S&limit=10"), true, true, false)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("expiry = %d Retry-After %q, want 503 with Retry-After 1", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "findings compute library did not answer within the request budget") {
		t.Fatalf("expiry body = %q, want the fixed budget message", rec.Body.String())
	}
}

// TestFindingsDispatchOutcomes pins the dispatch outcomes the lane
// files, as the sibling lanes do: local_ok, local_503,
// local_retryable_503, and denied, all on the native lane under the
// secrets_iam family.
func TestFindingsDispatchOutcomes(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithFindingsDBReady(true)
	target := secretsIAMFlippedPaths[2] + "?scope_id=S&limit=10"
	serve := func(library http.Handler, allScopes bool) *httptest.ResponseRecorder {
		srv.WithFindingsLibrary(library)
		rec := httptest.NewRecorder()
		srv.serveFindingsLocalAs(rec, authedRequest(http.MethodGet, target), allScopes, true, false)
		return rec
	}
	serve(&countingLibrary{body: `{"local":true}`}, true)
	serve(retryableStatusLibrary{}, true)
	serve(plainStatusLibrary{}, true)
	serve(nil, true)
	if rec := serve(&countingLibrary{body: `{"local":true}`}, false); rec.Code != http.StatusForbidden {
		t.Fatalf("deny = %d, want the family 403", rec.Code)
	}
	rows := tel.snapshot().dispatches["secrets_iam"][viaNative]
	for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalRetryable: 1, outcomeLocal503: 2, outcomeDenied: 1} {
		if got := rows[outcome]; got != want {
			t.Errorf("%s = %d, want %d (rows %v)", outcome, got, want, rows)
		}
	}
}

// TestFindingsFlagOffForwardsByteForByte is the flag-OFF control: a
// ready library attached and every findings flag off, the shared-key
// call still forwards to core exactly once and the library is never
// touched.
func TestFindingsFlagOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	for _, p := range secretsIAMFlippedPaths {
		library := &countingLibrary{body: `{"local":true}`}
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		srv := NewServer(upstream.URL, skeletonTestKey).WithFindingsLibrary(library).WithFindingsDBReady(true)
		counter := InstallCoreCallCounter(srv)
		rec := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, p+"?scope_id=S&limit=10"))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("%s: OFF = %d %q, want the core bytes", p, rec.Code, rec.Body.String())
		}
		if core.hits != 1 || counter.Calls() != 1 || library.callCount() != 0 {
			t.Errorf("%s: OFF core hits %d, counted %d, library %d; want 1, 1, 0", p, core.hits, counter.Calls(), library.callCount())
		}
		if core.lastPath != p || core.lastQuery != "scope_id=S&limit=10" {
			t.Errorf("%s: forwarded %s?%s, want the caller's path and query", p, core.lastPath, core.lastQuery)
		}
	}
}

// TestFindingsWiringsDefaultOff pins the zero-value server: every flag
// off, no library, no readiness, the sibling budget.
func TestFindingsWiringsDefaultOff(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	if srv.findingsFlags.Any() || srv.findingsLibrary != nil || srv.findingsDBReady || srv.findingsGraphReady {
		t.Fatalf("zero-value findings lane = %+v, want all off", srv.findingsLanes)
	}
	if got := srv.findingsRequestBudget(); got != FindingsRequestBudget {
		t.Fatalf("budget = %v, want %v", got, FindingsRequestBudget)
	}
}
