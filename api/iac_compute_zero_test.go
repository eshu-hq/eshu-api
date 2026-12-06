// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// IaC zero-core proof (eshu-hq/eshu-api#230, #411–#414): the static
// claim per flipped route under AssertNoCorePath, the selector's one
// case per route (dead excluded), the runtime P-READ proof through the
// real library over the production span connector, a positive control
// on the same counter, the RequireAuth preservation (flag ON keeps the
// 401 for every credential but the shared key, with no relay), the
// readiness 503s, and the DefaultTransport tripwire.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// iacFlippedPaths are the five routes ESHU_API_IAC_COMPUTE flips.
var iacFlippedPaths = []string{
	iacResourcesPath,
	iacUnmanagedResourcesPath,
	iacManagementStatusPath,
	iacManagementStatusExplainPath,
	iacTerraformImportPlanCandidatesPath,
}

// iacValidRequests is one handler-valid shared-key request per flipped
// route.
func iacValidRequests() []iacRequest {
	const arn = "arn:aws:s3:::bucket-a"
	return []iacRequest{
		{"resources", http.MethodGet, iacResourcesPath + "?limit=10", ""},
		{"unmanaged", http.MethodPost, iacUnmanagedResourcesPath, `{"account_id":"123456789012","limit":10}`},
		{"status", http.MethodPost, iacManagementStatusPath, `{"account_id":"123456789012","arn":"` + arn + `"}`},
		{"explain", http.MethodPost, iacManagementStatusExplainPath, `{"account_id":"123456789012","arn":"` + arn + `"}`},
		{"tfplan", http.MethodPost, iacTerraformImportPlanCandidatesPath, `{"account_id":"123456789012","resource_id":"` + arn + `"}`},
	}
}

// TestZeroCore_IaCClaims is the static zero-core half: each flipped
// route's local terminal reaches no core sink.
func TestZeroCore_IaCClaims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/iac/resources", Handler: "Server.serveIaCResourcesLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/iac/unmanaged-resources", Handler: "Server.serveIaCUnmanagedResourcesLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/iac/management-status", Handler: "Server.serveIaCManagementStatusLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/iac/management-status/explain", Handler: "Server.serveIaCManagementStatusExplainLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/iac/terraform-import-plan/candidates", Handler: "Server.serveIaCTerraformImportPlanCandidatesLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/iac/dead", Handler: "Server.serveIaCDeadLocal", Credential: "shared-key"},
	})
}

// TestIaCSelectorIsOneCasePerRoute pins the selector: all six IaC
// paths (the five ESHU_API_IAC_COMPUTE paths plus /api/v0/iac/dead)
// each have a terminal, and every other path has none.
// The pattern hook resolves every registered IaC pattern and slash twin
// to the same answer, and nothing else.
func TestIaCSelectorIsOneCasePerRoute(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	for _, p := range append(append([]string(nil), iacFlippedPaths...), iacRoutePath(iacDeadRoute)) {
		if srv.iacTerminal(p) == nil {
			t.Errorf("iacTerminal(%s) = nil, want the routed terminal", p)
		}
	}
	for _, p := range []string{"/api/v0/iac/dead/", "/api/v0/iac/resources/", "/api/v0/iac", "/api/v0/secrets-iam/posture-gaps"} {
		if srv.iacTerminal(p) != nil {
			t.Errorf("iacTerminal(%s) != nil, want no claim", p)
		}
	}
	for _, route := range append(append([]string(nil), iacNativeRoutes...), iacResourcesRoutes...) {
		for _, pattern := range []string{route, route + "/"} {
			if got := srv.iacPatternTerminal(pattern) != nil; !got {
				t.Errorf("iacPatternTerminal(%q) claims = %v, want true", pattern, got)
			}
		}
	}
	for _, pattern := range []string{"", "/", "GET /api/v0/iac/dead", "POST /api/v0/iac/resources", "GET /api/v0/secrets-iam/posture-gaps"} {
		if srv.iacPatternTerminal(pattern) != nil {
			t.Errorf("iacPatternTerminal(%q) != nil, want no claim", pattern)
		}
	}
}

// TestIaCProofRead is the runtime P-READ proof per flipped route:
// shared-key ON success emits exactly the census statement count of
// findings postgresql read spans with zero core calls (resources:
// readiness and search; the management POSTs: count and list), and
// resources alone emits one neo4j read span from the production
// QueryRunner, named graphread.FindingsSpanName (census finding 4); the
// credential-less denial is span-silent with zero core
// calls.
func TestIaCProofRead(t *testing.T) {
	t.Parallel()

	library := iacSeededMux(t, iacSeed(), &iacGraphFake{})
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).WithFindingsLibrary(library).
		WithFindingsDBReady(true).WithFindingsGraphReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	var cases []ProofCase
	for i, in := range iacValidRequests() {
		graphSpans := 0
		if i == 0 {
			graphSpans = 1 // resources hydrates its one candidate page
		}
		cases = append(cases,
			ProofCase{
				Name: in.name + " local success", Kind: ProofRead,
				Requests:     []ProofRequest{{Method: in.method, Path: in.target, Credential: "valid", Body: in.body}},
				WantStatuses: []int{http.StatusOK},
				WantSpans: []StoreSpanExpectation{
					{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 2, Max: 2},
					{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: graphSpans, Max: graphSpans},
				},
			},
			ProofCase{
				Name: in.name + " credential-less silence", Kind: ProofRead,
				Requests:     []ProofRequest{{Method: in.method, Path: in.target, Credential: "missing", Body: in.body}},
				WantStatuses: []int{http.StatusUnauthorized},
			},
		)
	}
	RunProof(t, handler, counter, rec, cases)
	for _, span := range rec.Snapshot() {
		if span.System == StoreSystemPostgreSQL && span.Name != "findings read" {
			t.Errorf("span %+v, want only the findings read label on postgresql", span)
		}
		if span.System == StoreSystemNeo4j && span.Name != graphread.FindingsSpanName {
			t.Errorf("span %+v, want the findings graph span name on neo4j", span)
		}
	}
}

// TestIaCProofPositiveControl pins that the counter the proof believes
// is live: on the same server with the flag OFF, one shared-key call
// forwards and counts exactly one core call while the library is never
// asked.
func TestIaCProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := iacServer(t, library, true, true)
	srv.WithFindingsFlags(FindingsFlags{})
	rec := serveIaC(handler, iacValidRequests()[1], "", nil)
	if rec.Code != http.StatusOK || counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("OFF = %d with %d core calls (%d hits, %d library), want one forward and no library", rec.Code, counter.Calls(), core.hits, library.callCount())
	}
}

// TestIaCFlagOnKeepsTheAuthGate pins, per flipped route, that flag ON
// does not move RequireAuth: every credential other than the shared key
// (scoped bearer, wrong key, browser session, junk cookie, none)
// answers the standing 401 with zero core contact and no library call.
// There is no relay lane on these routes.
func TestIaCFlagOnKeepsTheAuthGate(t *testing.T) {
	t.Parallel()

	for _, in := range iacValidRequests() {
		t.Run(in.name, func(t *testing.T) {
			t.Parallel()
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, counter := iacServer(t, library, true, true)
			for name, headers := range map[string]map[string]string{
				"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
				"wrong key":       {"Authorization": "Bearer wrong-key"},
				"browser session": {"Cookie": "eshu_session=sess_123"},
				"junk cookie":     {"Cookie": "tracking=abc"},
				"credential-less": {"X-None": "1"},
			} {
				rec := serveIaC(handler, in, "", headers)
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s: %d %q, want the standing 401", name, rec.Code, rec.Body.String())
				}
			}
			if core.hits != 0 || library.callCount() != 0 {
				t.Errorf("core %d library %d, want 0 and 0", core.hits, library.callCount())
			}
			counter.AssertZero(t, "iac auth gate "+in.name)
		})
	}
}

// TestIaCNotReadyNeverRelays pins flag ON with the lane not ready: an
// unprobed reader answers the local 503 on every flipped route and its
// slash twin (a nil-DB library would panic on four of them); an
// unopened graph answers the local 503 on resources alone while the
// PG-only POSTs still serve; neither ever reaches core.
func TestIaCNotReadyNeverRelays(t *testing.T) {
	t.Parallel()

	for _, in := range iacValidRequests() {
		for _, slash := range []bool{false, true} {
			target := in
			if slash {
				target.target = strings.Replace(in.target, "?", "/?", 1)
				if !strings.Contains(in.target, "?") {
					target.target = in.target + "/"
				}
			}
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, counter := iacServer(t, library, false, true)
			rec := serveIaC(handler, target, "", nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
				t.Errorf("db not ready %s = %d %q, want the not-configured 503", target.target, rec.Code, rec.Body.String())
			}
			if core.hits != 0 || library.callCount() != 0 {
				t.Errorf("db not ready %s: core %d library %d, want 0 and 0", target.target, core.hits, library.callCount())
			}
			counter.AssertZero(t, "iac db not ready "+target.target)
		}
		library := &countingLibrary{body: `{"local":true}`}
		_, handler, core, _ := iacServer(t, library, true, false)
		rec := serveIaC(handler, in, "", nil)
		wantGraphGate := in.target == iacValidRequests()[0].target
		switch {
		case wantGraphGate && (rec.Code != http.StatusServiceUnavailable || library.callCount() != 0):
			t.Errorf("graph not ready %s = %d (library %d), want the local 503 before the library", in.name, rec.Code, library.callCount())
		case !wantGraphGate && (rec.Code != http.StatusOK || library.callCount() != 1):
			t.Errorf("graph not ready %s = %d (library %d), want the PG-only route served", in.name, rec.Code, library.callCount())
		}
		if core.hits != 0 {
			t.Errorf("graph not ready %s: core hits %d, want 0", in.name, core.hits)
		}
	}
	_, handler, core, _ := iacServer(t, nil, true, true)
	if rec := serveIaC(handler, iacValidRequests()[2], "", nil); rec.Code != http.StatusServiceUnavailable || core.hits != 0 {
		t.Errorf("no library = %d (core %d), want the local 503", rec.Code, core.hits)
	}
}

// TestIaCOnUsesNoDefaultClient pins the runtime zero-core claim on the
// real library serve with the DefaultTransport tripwire. Not parallel:
// it swaps http.DefaultTransport.
func TestIaCOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, in := range iacValidRequests() {
		library := iacSeededMux(t, iacSeed(), &iacGraphFake{})
		_, handler, core, counter := iacServer(t, library, true, true)
		rec := serveIaC(handler, in, "", nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d %q, want the local 200", in.name, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", in.name, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", in.name, core.hits)
		}
		counter.AssertZero(t, "iac "+in.name+" real-library serve")
	}
}
