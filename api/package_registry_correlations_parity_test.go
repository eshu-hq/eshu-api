// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #248 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #248 section):
// GET /api/v0/package-registry/correlations answers, flag ON, the bytes
// the pinned coreserve library mux answers when mounted directly over
// the same scripted graph and Postgres world
// (api/package_registry_correlations_world_test.go), and, flag OFF, the
// bytes of the core forward. Every selector form the handler accepts
// is covered (package_id only; repository_id as a canonical id, as a
// catalog name, scope id, or path, and as a graph-only name; both
// together), with filters, limit, keyset cursor, the 400 shapes, the
// selector 404 and 409 answers, the empty page over each collector
// world, PG, catalog, and graph failures, the trailing-slash twin, the
// v1 alias, and both Accepts. Status, handler-set headers, and body
// compare whole.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const packageRegistryCorrelationsTarget = "/api/v0/package-registry/correlations"

func corrTarget(query string) string { return packageRegistryCorrelationsTarget + "?" + query }

// packageRegistryCorrelationsLibrary builds the pinned library over the
// scripted graph and correlations world.
func packageRegistryCorrelationsLibrary(t *testing.T, world *packageRegistryCorrelationsWorld, graph *packageRegistryFakeGraph) http.Handler {
	t.Helper()
	return packageRegistryLibraryOver(t, packageRegistryPGDB(t, world.pg), graph)
}

// packageRegistryCorrelationsNonEmpty are rows whose page is never
// empty, so the readiness probe never runs for them.
var packageRegistryCorrelationsNonEmpty = []packageRegistryParityInput{
	{"by package", corrTarget("package_id=pkg:npm/left-pad&limit=10"), ""},
	{"by package envelope", corrTarget("package_id=pkg:npm/left-pad&limit=10"), EnvelopeMIME},
	{"by package padded limit", corrTarget("package_id=pkg:npm/left-pad&limit=%2010%20"), ""},
	{"by package truncated", corrTarget("package_id=pkg:npm/left-pad&limit=2"), ""},
	{"by package truncated envelope", corrTarget("package_id=pkg:npm/left-pad&limit=2"), EnvelopeMIME},
	{"by package cursor", corrTarget("package_id=pkg:npm/left-pad&limit=2&after_correlation_id=fact-002"), ""},
	{"by package last page", corrTarget("package_id=pkg:npm/left-pad&limit=2&after_correlation_id=fact-004"), ""},
	{"by package kind", corrTarget("package_id=pkg:npm/left-pad&relationship_kind=consumes&limit=10"), ""},
	{"by package max limit", corrTarget("package_id=pkg:pypi/requests&limit=200"), ""},
	{"canonical repository id", corrTarget("repository_id=repository:r_payments&limit=10"), ""},
	{"canonical repository id envelope", corrTarget("repository_id=repository:r_payments&limit=10"), EnvelopeMIME},
	{"canonical repository id dropped fact window", corrTarget("repository_id=repository:r_payments&limit=4"), ""},
	{"repository name via catalog", corrTarget("repository_id=billing&limit=10"), ""},
	{"repository name via catalog envelope", corrTarget("repository_id=billing&limit=10"), EnvelopeMIME},
	{"repository path via catalog", corrTarget("repository_id=/src/payments&limit=10"), ""},
	{"repository name via graph", corrTarget("repository_id=legacy&limit=10"), ""},
	{"repository name via graph envelope", corrTarget("repository_id=legacy&limit=10"), EnvelopeMIME},
	{"padded repository name", corrTarget("repository_id=%20billing%20&limit=10"), ""},
	{"package and repository", corrTarget("package_id=pkg:npm/left-pad&repository_id=billing&limit=10"), ""},
	{"repository kind and cursor", corrTarget("repository_id=payments&relationship_kind=consumes&after_correlation_id=fact-001&limit=1"), ""},
	{"ignored unknown param", corrTarget("package_id=pkg:npm/left-pad&limit=10&ecosystem=npm"), ""},
	{"trailing slash", packageRegistryCorrelationsTarget + "/?package_id=pkg:npm/left-pad&limit=10", ""},
	{"trailing slash envelope", packageRegistryCorrelationsTarget + "/?package_id=pkg:npm/left-pad&limit=10", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/correlations?repository_id=billing&limit=10", ""},
	{"v1 trailing slash", "/api/v1/package-registry/correlations/?repository_id=billing&limit=10", ""},
	{"subtree probe", packageRegistryCorrelationsTarget + "/probe?package_id=pkg:npm/left-pad&limit=10", ""},
}

// packageRegistryCorrelationsInvalid are the 400s answered before any
// store read and the selector 404/409s answered before the correlation
// read.
var packageRegistryCorrelationsInvalid = []packageRegistryParityInput{
	{"missing limit", corrTarget("package_id=pkg:npm/left-pad"), ""},
	{"missing limit envelope", corrTarget("package_id=pkg:npm/left-pad"), EnvelopeMIME},
	{"zero limit", corrTarget("package_id=pkg:npm/left-pad&limit=0"), ""},
	{"negative limit", corrTarget("package_id=pkg:npm/left-pad&limit=-1"), ""},
	{"over max limit", corrTarget("package_id=pkg:npm/left-pad&limit=201"), ""},
	{"non-numeric limit", corrTarget("package_id=pkg:npm/left-pad&limit=banana"), ""},
	{"no selector", corrTarget("limit=5"), ""},
	{"no selector envelope", corrTarget("limit=5"), EnvelopeMIME},
	{"blank selectors", corrTarget("package_id=%20&repository_id=%20&limit=5"), ""},
	{"no params", packageRegistryCorrelationsTarget, ""},
	{"unknown repository", corrTarget("repository_id=nowhere&limit=5"), ""},
	{"unknown repository envelope", corrTarget("repository_id=nowhere&limit=5"), EnvelopeMIME},
	{"scope id is no match basis", corrTarget("repository_id=scope-payments&limit=5"), ""},
	{"catalog ambiguity", corrTarget("repository_id=shared&limit=5"), ""},
	{"catalog ambiguity envelope", corrTarget("repository_id=shared&limit=5"), EnvelopeMIME},
	{"graph ambiguity", corrTarget("repository_id=dup&limit=5"), ""},
	{"graph ambiguity envelope", corrTarget("repository_id=dup&limit=5"), EnvelopeMIME},
}

// packageRegistryCorrelationsEmpty are rows whose page is empty, one
// per selector form, so the handler consults the readiness probe.
var packageRegistryCorrelationsEmpty = []packageRegistryParityInput{
	{"unknown package", corrTarget("package_id=pkg:npm/nope&limit=5"), ""},
	{"unknown package envelope", corrTarget("package_id=pkg:npm/nope&limit=5"), EnvelopeMIME},
	{"canonical id without facts", corrTarget("repository_id=repository:r_quiet&limit=5"), ""},
	{"repo- prefixed id", corrTarget("repository_id=repo-unindexed&limit=5"), ""},
	{"catalog name without facts", corrTarget("repository_id=quiet&limit=5"), ""},
	{"graph name without facts", corrTarget("repository_id=orphan&limit=5"), ""},
	{"kind filters everything", corrTarget("package_id=pkg:npm/left-pad&relationship_kind=forks&limit=5"), ""},
	{"cursor past the end", corrTarget("package_id=pkg:npm/left-pad&after_correlation_id=fact-999&limit=5"), ""},
	{"empty trailing slash", packageRegistryCorrelationsTarget + "/?package_id=pkg:npm/nope&limit=5", ""},
	{"empty v1 alias", "/api/v1/package-registry/correlations?repository_id=quiet&limit=5", ""},
}

// TestPackageRegistryCorrelationsParity pins the non-empty and invalid
// corpus and proves the happy-path rows are real answers. No row
// probes readiness.
func TestPackageRegistryCorrelationsParity(t *testing.T) {
	t.Parallel()
	world := newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind)
	library := packageRegistryCorrelationsLibrary(t, world, newPackageRegistryCorrelationsGraph())
	inputs := append(append([]packageRegistryParityInput(nil), packageRegistryCorrelationsNonEmpty...), packageRegistryCorrelationsInvalid...)
	runPackageRegistryDualDifferentialOver(t, "package-registry-correlations", inputs, library)
	if probes := world.pg.collectorProbes(); len(probes) != 0 {
		t.Errorf("readiness probes = %q, want none: a non-empty page, a 400, and a selector failure never probe", probes)
	}

	for _, tc := range []struct {
		target string
		status int
		wants  []string
	}{
		{corrTarget("package_id=pkg:npm/left-pad&limit=2"), http.StatusOK, []string{
			`"count":2`, `"truncated":true`, `"next_cursor":{"after_correlation_id":"fact-002"}`,
			`"correlation_id":"fact-001"`, `"relationship_kind":"owns"`, `"evidence_fact_ids":["ev-1","ev-2"]`,
			`"version":"1.3.0"`, `"canonical_writes":1`, `"readiness_state":"ready_with_results"`,
		}},
		{corrTarget("repository_id=repository:r_payments&limit=4"), http.StatusOK, []string{
			`"count":3`, `"truncated":true`, `"next_cursor":{"after_correlation_id":"fact-006"}`, `"correlation_id":"fact-005"`,
		}},
		{corrTarget("repository_id=billing&limit=10"), http.StatusOK, []string{
			`"count":2`, `"correlation_id":"fact-003"`, `"candidate_repository_ids":["repository:r_billing","repository:r_payments"]`,
		}},
		{corrTarget("repository_id=legacy&limit=10"), http.StatusOK, []string{`"count":1`, `"provenance_only":true`, `"reason":"lockfile_only"`}},
		{corrTarget("repository_id=nowhere&limit=5"), http.StatusNotFound, []string{`did not match any indexed repository`}},
		{corrTarget("repository_id=shared&limit=5"), http.StatusConflict, []string{`"repository:r_shared_a"`, `"match_basis":"name"`}},
		{corrTarget("repository_id=dup&limit=5"), http.StatusConflict, []string{`"repository:r_dup_b"`}},
		{corrTarget("limit=5"), http.StatusBadRequest, []string{`package_id or repository_id is required`}},
		{corrTarget("package_id=pkg:npm/left-pad"), http.StatusBadRequest, []string{`limit is required`}},
	} {
		rec := servePackageRegistryIdentical(library, tc.target, "")
		if rec.Code != tc.status {
			t.Errorf("%s = %d %q, want %d", tc.target, rec.Code, rec.Body.String(), tc.status)
			continue
		}
		packageRegistryAssertBody(t, tc.target, rec.Body.String(), tc.wants...)
	}
}

// TestPackageRegistryCorrelationsSelectorLegs settles the #248 census
// DEFER item on the real library: for each selector form, which store
// legs the shared-key request reaches. A canonical id and package_id
// alone read no catalog and no graph; any other repository selector
// reads the Content catalog (ingestion_scopes) first, and the graph
// only when the catalog matched nothing. The catalog SQL matches
// scope_id, but CatalogMatches has no scope_id basis, so a scope-id
// selector also falls through to the graph. The correlation read gets
// the resolved canonical id; a selector failure never reaches it.
func TestPackageRegistryCorrelationsSelectorLegs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, query string
		status      int
		catalog     bool
		graph       bool
		resolved    string
	}{
		{"package id only", "package_id=pkg:npm/left-pad&limit=5", 200, false, false, ""},
		{"canonical repository id", "repository_id=repository:r_payments&limit=5", 200, false, false, "repository:r_payments"},
		{"repo- prefixed id", "repository_id=repo-unindexed&limit=5", 200, false, false, "repo-unindexed"},
		{"repository name via catalog", "repository_id=billing&limit=5", 200, true, false, "repository:r_billing"},
		{"repository path via catalog", "repository_id=/src/payments&limit=5", 200, true, false, "repository:r_payments"},
		{"repository name via graph", "repository_id=legacy&limit=5", 200, true, true, "repository:r_legacy"},
		{"scope id falls through to graph", "repository_id=scope-payments&limit=5", 404, true, true, "-"},
		{"catalog ambiguity", "repository_id=shared&limit=5", 409, true, false, "-"},
		{"unknown repository", "repository_id=nowhere&limit=5", 404, true, true, "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			world := newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind)
			graph := newPackageRegistryCorrelationsGraph()
			library := packageRegistryCorrelationsLibrary(t, world, graph)
			if rec := servePackageRegistryIdentical(library, corrTarget(tc.query), ""); rec.Code != tc.status {
				t.Fatalf("%s = %d %q, want %d", tc.query, rec.Code, rec.Body.String(), tc.status)
			}
			if got := len(world.catalogReads()) > 0; got != tc.catalog {
				t.Errorf("catalog read = %v (%q), want %v", got, world.catalogReads(), tc.catalog)
			}
			if got := len(graph.statements()) > 0; got != tc.graph {
				t.Errorf("graph read = %v (%q), want %v", got, graph.statements(), tc.graph)
			}
			reads := world.factReads()
			if tc.resolved == "-" {
				if len(reads) != 0 {
					t.Errorf("correlation reads = %q, want none after a selector failure", reads)
				}
				return
			}
			if len(reads) != 1 || reads[0][1] != tc.resolved {
				t.Errorf("correlation reads = %q, want one read with repository_id %q", reads, tc.resolved)
			}
		})
	}
}

// TestPackageRegistryCorrelationsParityEmptyPageReadiness pins the
// empty page over each Postgres world for every selector form:
// configured answers ready_zero_results, not configured (or only
// another kind) answers not_configured, and a failing probe answers the
// library's own readiness_unavailable 200.
func TestPackageRegistryCorrelationsParityEmptyPageReadiness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		world func() *packageRegistryCorrelationsWorld
		state string
	}{
		{"configured", func() *packageRegistryCorrelationsWorld {
			return newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind)
		}, "ready_zero_results"},
		{"not configured", func() *packageRegistryCorrelationsWorld { return newPackageRegistryCorrelationsWorld() }, "not_configured"},
		{"other collector only", func() *packageRegistryCorrelationsWorld { return newPackageRegistryCorrelationsWorld("aws") }, "not_configured"},
		{"probe failure", func() *packageRegistryCorrelationsWorld {
			w := newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind)
			w.probeErr = errors.New("package-registry-pg-forced-failure")
			return w
		}, "readiness_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			world := tc.world()
			library := packageRegistryCorrelationsLibrary(t, world, newPackageRegistryCorrelationsGraph())
			runPackageRegistryDualDifferentialOver(t, "package-registry-correlations-empty-"+tc.name, packageRegistryCorrelationsEmpty, library)
			for _, in := range packageRegistryCorrelationsEmpty {
				path := strings.SplitN(in.target, "?", 2)[0]
				if in.accept != "" || path != packageRegistryCorrelationsTarget {
					continue
				}
				rec := servePackageRegistryIdentical(library, in.target, "")
				if rec.Code != http.StatusOK {
					t.Fatalf("%s = %d %q, want the handler 200", in.name, rec.Code, rec.Body.String())
				}
				packageRegistryAssertBody(t, in.name, rec.Body.String(),
					`"count":0`, `"correlations":[]`, `"truncated":false`, `"readiness_state":"`+tc.state+`"`, `"collector_kind":"package_registry"`)
				if strings.Contains(rec.Body.String(), "package-registry-pg-forced-failure") {
					t.Errorf("%s leaks backend text: %q", in.name, rec.Body.String())
				}
			}
		})
	}
}

// TestPackageRegistryCorrelationsParityStoreErrors pins the failure
// shapes on both legs: the correlation read failing answers the fixed
// 500 for every selector; the catalog failing answers the selector's
// fixed 500 only for a selector that reaches it (package_id and a
// canonical id still answer 200); the graph selector read failing
// answers the fixed 500, and a graph deadline its shared 5xx verdict.
func TestPackageRegistryCorrelationsParityStoreErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-correlations-forced-failure"
	for _, tc := range []struct {
		name   string
		inject func(*packageRegistryCorrelationsWorld, *packageRegistryFakeGraph)
		cases  map[string]int
		msg    string
	}{
		{
			name: "correlation read",
			inject: func(w *packageRegistryCorrelationsWorld, _ *packageRegistryFakeGraph) {
				w.factsErr = errors.New(marker)
			},
			cases: map[string]int{
				"package_id=pkg:npm/left-pad&limit=5":        500,
				"repository_id=billing&limit=5":              500,
				"repository_id=repository:r_billing&limit=5": 500,
			},
			msg: "package registry correlation query failed",
		},
		{
			name: "catalog read",
			inject: func(w *packageRegistryCorrelationsWorld, _ *packageRegistryFakeGraph) {
				w.catalogErr = errors.New(marker)
			},
			cases: map[string]int{
				"repository_id=billing&limit=5":              500,
				"repository_id=legacy&limit=5":               500,
				"package_id=pkg:npm/left-pad&limit=5":        200,
				"repository_id=repository:r_billing&limit=5": 200,
			},
			msg: "repository selector lookup failed",
		},
		{
			name: "graph selector read",
			inject: func(_ *packageRegistryCorrelationsWorld, g *packageRegistryFakeGraph) {
				g.fail = map[string]error{packageRegistryCorrelationsGraphFragment: errors.New(marker)}
			},
			cases: map[string]int{"repository_id=legacy&limit=5": 500, "repository_id=billing&limit=5": 200},
			msg:   "repository selector lookup failed",
		},
		{
			name: "graph deadline",
			inject: func(_ *packageRegistryCorrelationsWorld, g *packageRegistryFakeGraph) {
				g.fail = map[string]error{packageRegistryCorrelationsGraphFragment: context.DeadlineExceeded}
			},
			cases: map[string]int{"repository_id=legacy&limit=5": 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			world := newPackageRegistryCorrelationsWorld(packageRegistryCollectorKind)
			graph := newPackageRegistryCorrelationsGraph()
			tc.inject(world, graph)
			library := packageRegistryCorrelationsLibrary(t, world, graph)
			var inputs []packageRegistryParityInput
			for query := range tc.cases {
				inputs = append(inputs,
					packageRegistryParityInput{query, corrTarget(query), ""},
					packageRegistryParityInput{query + " envelope", corrTarget(query), EnvelopeMIME})
			}
			runPackageRegistryDualDifferentialOver(t, "package-registry-correlations-"+tc.name, inputs, library)
			for query, status := range tc.cases {
				rec := servePackageRegistryIdentical(library, corrTarget(query), "")
				switch {
				case status == 0 && rec.Code < http.StatusInternalServerError:
					t.Errorf("%s = %d %q, want a 5xx graph verdict", query, rec.Code, rec.Body.String())
				case status != 0 && rec.Code != status:
					t.Errorf("%s = %d %q, want %d", query, rec.Code, rec.Body.String(), status)
				case status == http.StatusInternalServerError && !strings.Contains(rec.Body.String(), tc.msg):
					t.Errorf("%s = %q, want the fixed %q", query, rec.Body.String(), tc.msg)
				}
				if strings.Contains(rec.Body.String(), marker) {
					t.Errorf("%s leaks backend text: %q", query, rec.Body.String())
				}
			}
		})
	}
}
