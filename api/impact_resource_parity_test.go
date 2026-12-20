// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// #424 resource-investigation flip parity (L4-followup, arbiter
// ruling (c) Required proof 4): the dual differential runs over
// shaped single-candidate rows (the corpus fake's shape, driven
// through the production QueryRunner and scanner), so the
// 3-wide sections actually run — the nil-row probe only ever
// exercised the no_match selector phase. The fuzzy phase
// (query-only body, exact predicates empty) gets its own proof:
// the phase-discriminating fake below withholds the candidate
// from exact-predicate statements so only the fuzzy predicates
// can resolve, mirroring probeLabel's routing-discriminator-only
// use of statement text (api/impact_corpus_fake_test.go); no
// assertion keys on statement text, only on bound-parameter
// signatures and counts.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// shapedGraphSessions is a graphread SessionFactory answering
// the corpus fake's shaped rows (shape, keyed on parameter
// signatures) and recording each statement's sorted parameter
// keys. fuzzyOnly withholds the selector candidate from
// exact-predicate statements (those without the CONTAINS
// predicate) so a query-only body can only resolve in the
// fuzzy phase.
type shapedGraphSessions struct {
	mu        sync.Mutex
	keys      [][]string
	fuzzyOnly bool
}

func (f *shapedGraphSessions) NewReadSession(context.Context) graphread.Session {
	return &shapedGraphSession{f: f}
}

func (f *shapedGraphSessions) Close(context.Context) error { return nil }

// countWith returns how many recorded statements bind every key.
func (f *shapedGraphSessions) countWith(want ...string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, keys := range f.keys {
		ok := true
		for _, key := range want {
			if !slices.Contains(keys, key) {
				ok = false
				break
			}
		}
		if ok {
			n++
		}
	}
	return n
}

type shapedGraphSession struct{ f *shapedGraphSessions }

func (s *shapedGraphSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	s.f.mu.Lock()
	s.f.keys = append(s.f.keys, keys)
	s.f.mu.Unlock()
	if s.f.fuzzyOnly {
		if _, isSelector := params["selector"]; isSelector && !strings.Contains(cypher, "CONTAINS $selector") {
			return nil, nil
		}
	}
	return shape(cypher, false, params), nil
}

func (s *shapedGraphSession) Close(context.Context) error { return nil }

// shapedQueryRunner builds a QueryRunner over shaped sessions.
func shapedQueryRunner(t *testing.T, fake *shapedGraphSessions) *graphread.QueryRunner {
	t.Helper()
	runner, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return runner
}

var l4ResourceCase = l4RouteCase{
	route:  "resource-investigation",
	path:   impactResourceInvestigationPath,
	v1Path: "/api/v1/impact/resource-investigation",
	valid:  resourceInvestigationBody,
	inputs: l4Inputs(impactResourceInvestigationPath, "/api/v1/impact/resource-investigation",
		resourceInvestigationBody, []l4ParityInput{
			{"query only (fuzzy-phase entry)", impactResourceInvestigationPath, `{"query":"res_1"}`, ""},
			{"with environment", impactResourceInvestigationPath, `{"resource_id":"res_1","environment":"prod"}`, ""},
			{"type only, missing selector", impactResourceInvestigationPath, `{"resource_type":"queue"}`, ""},
			{"whitespace selector", impactResourceInvestigationPath, `{"resource_id":"  "}`, ""},
		}),
}

// runResourceDualDifferential is runL4DualDifferential over the
// shaped runner, with section-leg gates: without them a fake
// regression to no_match would keep byte parity while the
// sections silently stopped running.
func runResourceDualDifferential(t *testing.T, tc l4RouteCase) *shapedGraphSessions {
	t.Helper()

	fake := &shapedGraphSessions{}
	library := impactBlastMux(t, deadImpactDB(t), shapedQueryRunner(t, fake))
	srv, handler, core := impactBlastServer(t, library)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range tc.inputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		got := serveBlastIdentical(handler, in.target, in.body, in.accept)
		assertScannerParity(t, tc.route+"/"+in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
	}

	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, in := range tc.inputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		fwd.WithImpactCompute(false)
		off := serveBlastIdentical(fwdHandler, in.target, in.body, in.accept)
		if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s/off/%s: status = %d %q, want local 503 unconfigured", tc.route, in.name, off.Code, off.Body.String())
		}
		fwd.WithImpactCompute(true)
		got := serveBlastIdentical(fwdHandler, in.target, in.body, in.accept)
		assertScannerParity(t, tc.route+"/re-enabled/"+in.name, got, want)
	}
	return fake
}

// assertSectionsRan gates the section legs by parameter
// signature: selector fan-out present, the workloads section
// (resource_id+environment) and its INSTANCE_OF follow-up
// (instance_ids) rendered — only reachable past a single
// resolved candidate.
func assertSectionsRan(t *testing.T, fake *shapedGraphSessions, minSelector int) {
	t.Helper()
	if got := fake.countWith("selector"); got < minSelector {
		t.Errorf("selector statements = %d, want at least %d (one per label)", got, minSelector)
	}
	if got := fake.countWith("resource_id", "environment"); got < 1 {
		t.Error("workloads section never rendered: no resource_id+environment statement")
	}
	if got := fake.countWith("instance_ids"); got < 1 {
		t.Error("instance resolution never rendered: no instance_ids statement (sections did not run)")
	}
}

func TestImpactResourceInvestigationParity(t *testing.T) {
	t.Parallel()
	fake := runResourceDualDifferential(t, l4ResourceCase)
	assertSectionsRan(t, fake, 11)

	_, handler, _ := impactBlastServer(t,
		impactBlastMux(t, deadImpactDB(t), shapedQueryRunner(t, &shapedGraphSessions{})))
	rec := serveBlastIdentical(handler, impactResourceInvestigationPath, resourceInvestigationBody, "")
	if rec.Code != http.StatusOK {
		t.Errorf("valid resource-investigation = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"resolved"`) {
		t.Errorf("valid resource-investigation body = %q, want the single-candidate resolved shape", rec.Body.String())
	}
}

// TestImpactResourceInvestigationFuzzyPhase proves the fuzzy
// phase through the production runner: exact predicates answer
// empty, so the query-only body resolves only when the fuzzy
// predicates run — 42 selector statements (21 exact + 21
// fuzzy, including DNSRecord since #12368, ContainerImage,
// Package, SBOMDocument, and AdvisoryGroup since #12259, and
// WorkItem, DocumentationDocument, SecretsIAMVaultAuthRole,
// SecretsIAMVaultPolicy, and SecretsIAMSecretMetadataPath since
// #12264), sections after, every statement past the production
// scanner inside QueryRunner.
func TestImpactResourceInvestigationFuzzyPhase(t *testing.T) {
	t.Parallel()

	fake := &shapedGraphSessions{fuzzyOnly: true}
	library := impactBlastMux(t, deadImpactDB(t), shapedQueryRunner(t, fake))
	rec := serveResourceIdentical(library, impactResourceInvestigationPath, `{"query":"res_1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("fuzzy-phase resource-investigation = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"resolved"`) {
		t.Errorf("fuzzy-phase body = %q, want resolved via the fuzzy predicates", rec.Body.String())
	}
	assertSectionsRan(t, fake, 42)

	// The resource_id form never enters the fuzzy phase: with
	// the candidate withheld from exact predicates it stays
	// no_match after exactly one 21-statement selector pass.
	exact := &shapedGraphSessions{fuzzyOnly: true}
	exactMux := impactBlastMux(t, deadImpactDB(t), shapedQueryRunner(t, exact))
	rec = serveResourceIdentical(exactMux, impactResourceInvestigationPath, resourceInvestigationBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("exact-only resource-investigation = %d %q, want the no_match 200", rec.Code, rec.Body.String())
	}
	if got := exact.countWith("selector"); got != 21 {
		t.Errorf("resource_id selector statements = %d, want exactly 21 (fuzzy phase not entered)", got)
	}
	if got := exact.countWith("instance_ids"); got != 0 {
		t.Errorf("instance_ids statements = %d, want 0 (no sections on no_match)", got)
	}
}

func TestImpactResourceInvestigationForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l4ResourceCase)
}

// TestZeroCore_ImpactResourceInvestigationClaim is the static
// zero-core half for the #424 flip.
func TestZeroCore_ImpactResourceInvestigationClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/resource-investigation", Handler: "Server.serveImpactResourceInvestigationLocal", Credential: "shared-key"},
	})
}
