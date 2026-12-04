// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #250 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #250 section):
// GET /api/v0/package-registry/dependency-chains answers, flag ON, the
// bytes the pinned coreserve library mux answers when mounted directly
// over the same scripted graph and Postgres world
// (api/package_registry_dependency_chains_world_test.go), and, flag
// OFF, the bytes of the core forward. Every selector form the handler
// accepts is covered (a canonical id; a catalog name, path, and padded
// name; a graph-only name), with the consumption keyset cursor, the
// last page, a window the typed decode empties, the publisher self-
// reference and ambiguity, the publisher cap, the 400 shapes, the
// selector 404 and 409 answers, the empty page, PG, catalog, and graph
// failures, the trailing-slash twin, the v1 alias, and both Accepts.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const packageRegistryChainsTarget = "/api/v0/package-registry/dependency-chains"

func chainsTarget(query string) string { return packageRegistryChainsTarget + "?" + query }

// packageRegistryChainsLibrary builds the pinned library over the
// scripted graph and chains world.
func packageRegistryChainsLibrary(t *testing.T, world *packageRegistryChainsWorld, graph *packageRegistryFakeGraph) http.Handler {
	t.Helper()
	return packageRegistryLibraryOver(t, packageRegistryPGDB(t, world.corr.pg), graph)
}

// packageRegistryChainsAnswered are the 200 rows with at least one
// consumption fact in the window.
var packageRegistryChainsAnswered = []packageRegistryParityInput{
	{"canonical id", chainsTarget("repository_id=repository:r_billing&limit=10"), ""},
	{"canonical id envelope", chainsTarget("repository_id=repository:r_billing&limit=10"), EnvelopeMIME},
	{"catalog name", chainsTarget("repository_id=billing&limit=10"), ""},
	{"catalog name envelope", chainsTarget("repository_id=billing&limit=10"), EnvelopeMIME},
	{"catalog path", chainsTarget("repository_id=/src/billing&limit=10"), ""},
	{"padded catalog name", chainsTarget("repository_id=%20billing%20&limit=%2010%20"), ""},
	{"graph name", chainsTarget("repository_id=legacy&limit=10"), ""},
	{"graph name envelope", chainsTarget("repository_id=legacy&limit=10"), EnvelopeMIME},
	{"self reference", chainsTarget("repository_id=payments&limit=10"), ""},
	{"truncated first page", chainsTarget("repository_id=billing&limit=1"), ""},
	{"truncated first page envelope", chainsTarget("repository_id=billing&limit=1"), EnvelopeMIME},
	{"cursor page", chainsTarget("repository_id=billing&limit=1&after_correlation_id=c-001"), ""},
	{"decode-emptied window", chainsTarget("repository_id=billing&limit=1&after_correlation_id=c-002"), ""},
	{"last page", chainsTarget("repository_id=billing&limit=1&after_correlation_id=c-003"), ""},
	{"max limit", chainsTarget("repository_id=billing&limit=200"), ""},
	{"ignored package_id", chainsTarget("repository_id=billing&limit=10&package_id=pkg:npm/left-pad"), ""},
	{"trailing slash", packageRegistryChainsTarget + "/?repository_id=billing&limit=10", ""},
	{"trailing slash envelope", packageRegistryChainsTarget + "/?repository_id=billing&limit=10", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/dependency-chains?repository_id=billing&limit=10", ""},
	{"v1 trailing slash", "/api/v1/package-registry/dependency-chains/?repository_id=billing&limit=10", ""},
	{"subtree probe", packageRegistryChainsTarget + "/probe?repository_id=billing&limit=10", ""},
}

// packageRegistryChainsEmpty are 200 rows whose consumption page is
// empty, one per selector form.
var packageRegistryChainsEmpty = []packageRegistryParityInput{
	{"canonical id without facts", chainsTarget("repository_id=repository:r_quiet&limit=5"), ""},
	{"canonical id without facts envelope", chainsTarget("repository_id=repository:r_quiet&limit=5"), EnvelopeMIME},
	{"repo- prefixed id", chainsTarget("repository_id=repo-unindexed&limit=5"), ""},
	{"catalog name without facts", chainsTarget("repository_id=quiet&limit=5"), ""},
	{"graph name without facts", chainsTarget("repository_id=orphan&limit=5"), ""},
	{"cursor past the end", chainsTarget("repository_id=billing&after_correlation_id=c-999&limit=5"), ""},
	{"empty v1 alias", "/api/v1/package-registry/dependency-chains?repository_id=quiet&limit=5", ""},
}

// packageRegistryChainsInvalid are the 400s answered before any store
// read and the selector 404/409s answered before the correlation read.
var packageRegistryChainsInvalid = []packageRegistryParityInput{
	{"missing limit", chainsTarget("repository_id=billing"), ""},
	{"missing limit envelope", chainsTarget("repository_id=billing"), EnvelopeMIME},
	{"zero limit", chainsTarget("repository_id=billing&limit=0"), ""},
	{"negative limit", chainsTarget("repository_id=billing&limit=-1"), ""},
	{"over max limit", chainsTarget("repository_id=billing&limit=201"), ""},
	{"non-numeric limit", chainsTarget("repository_id=billing&limit=banana"), ""},
	{"no selector", chainsTarget("limit=5"), ""},
	{"no selector envelope", chainsTarget("limit=5"), EnvelopeMIME},
	{"blank selector", chainsTarget("repository_id=%20&limit=5"), ""},
	{"package_id is no selector", chainsTarget("package_id=pkg:npm/left-pad&limit=5"), ""},
	{"no params", packageRegistryChainsTarget, ""},
	{"unknown repository", chainsTarget("repository_id=nowhere&limit=5"), ""},
	{"unknown repository envelope", chainsTarget("repository_id=nowhere&limit=5"), EnvelopeMIME},
	{"scope id is no match basis", chainsTarget("repository_id=scope-billing&limit=5"), ""},
	{"catalog ambiguity", chainsTarget("repository_id=shared&limit=5"), ""},
	{"catalog ambiguity envelope", chainsTarget("repository_id=shared&limit=5"), EnvelopeMIME},
	{"graph ambiguity", chainsTarget("repository_id=dup&limit=5"), ""},
}

// TestPackageRegistryDependencyChainsParity pins the corpus and proves
// the rows are real answers. No row probes collector readiness: the
// handler has no readiness caller, empty page included.
func TestPackageRegistryDependencyChainsParity(t *testing.T) {
	t.Parallel()
	world := newPackageRegistryChainsWorld()
	library := packageRegistryChainsLibrary(t, world, newPackageRegistryCorrelationsGraph())
	inputs := append(append(append([]packageRegistryParityInput(nil),
		packageRegistryChainsAnswered...), packageRegistryChainsEmpty...), packageRegistryChainsInvalid...)
	runPackageRegistryDualDifferentialOver(t, "package-registry-dependency-chains", inputs, library)
	if probes := world.corr.pg.collectorProbes(); len(probes) != 0 {
		t.Errorf("readiness probes = %q, want none: dependency-chains has no readiness caller", probes)
	}

	for _, tc := range []struct {
		target string
		status int
		wants  []string
	}{
		{chainsTarget("repository_id=billing&limit=10"), http.StatusOK, []string{
			`"count":3`, `"truncated":false`, `"publishers_truncated":false`, `"repository_id":"repository:r_billing"`,
			`"consumption_correlation_id":"c-001"`, `"dependency_range":"^1.3.0"`, `"correlation_id":"p-001"`,
			`"source_url":"https://git.example/payments"`, `"correlation_id":"p-002"`, `"ambiguous":true`,
			`"correlation_id":"p-004"`, `"consumption_correlation_id":"c-004"`, `"publishers":[]`,
		}},
		{chainsTarget("repository_id=billing&limit=1"), http.StatusOK, []string{
			`"count":1`, `"truncated":true`, `"next_cursor":{"after_correlation_id":"c-001"}`,
		}},
		{chainsTarget("repository_id=billing&limit=1&after_correlation_id=c-002"), http.StatusOK, []string{
			`"count":0`, `"chains":[]`, `"truncated":true`, `"next_cursor":{"after_correlation_id":"c-003"}`,
		}},
		{chainsTarget("repository_id=billing&limit=1&after_correlation_id=c-003"), http.StatusOK, []string{
			`"count":1`, `"truncated":false`, `"consumption_correlation_id":"c-004"`,
		}},
		{chainsTarget("repository_id=legacy&limit=10"), http.StatusOK, []string{
			`"count":1`, `"consumption_provenance_only":true`, `"repository_id":"repository:r_payments"`,
		}},
		{chainsTarget("repository_id=payments&limit=10"), http.StatusOK, []string{`"count":1`, `"publishers":[]`, `"ambiguous":false`}},
		{chainsTarget("repository_id=quiet&limit=5"), http.StatusOK, []string{`"count":0`, `"chains":[]`, `"truncated":false`}},
		{chainsTarget("repository_id=nowhere&limit=5"), http.StatusNotFound, []string{`did not match any indexed repository`}},
		{chainsTarget("repository_id=shared&limit=5"), http.StatusConflict, []string{`"repository:r_shared_a"`, `"match_basis":"name"`}},
		{chainsTarget("repository_id=dup&limit=5"), http.StatusConflict, []string{`"repository:r_dup_b"`}},
		{chainsTarget("limit=5"), http.StatusBadRequest, []string{`repository_id is required`}},
		{chainsTarget("repository_id=billing"), http.StatusBadRequest, []string{`limit is required`}},
		{chainsTarget("repository_id=billing&limit=201"), http.StatusBadRequest, []string{`limit must be between 1 and 200`}},
	} {
		rec := servePackageRegistryIdentical(library, tc.target, "")
		if rec.Code != tc.status {
			t.Errorf("%s = %d %q, want %d", tc.target, rec.Code, rec.Body.String(), tc.status)
			continue
		}
		packageRegistryAssertBody(t, tc.target, rec.Body.String(), tc.wants...)
		if strings.Contains(rec.Body.String(), "readiness_state") {
			t.Errorf("%s carries a readiness block: %q", tc.target, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "c-007") {
			t.Errorf("%s leaks another repository's consumption: %q", tc.target, rec.Body.String())
		}
	}
}

// TestPackageRegistryDependencyChainsPublishersTruncated pins the
// publisher cap: 201 publication facts for one consumed package overflow
// the batched read's 200-row limit, so the page reports
// publishers_truncated while the consumption page stays complete.
func TestPackageRegistryDependencyChainsPublishersTruncated(t *testing.T) {
	t.Parallel()
	world := newPackageRegistryChainsWorld().withPopularPublishers(201)
	library := packageRegistryChainsLibrary(t, world, newPackageRegistryCorrelationsGraph())
	inputs := []packageRegistryParityInput{
		{"popular", chainsTarget("repository_id=billing&limit=10"), ""},
		{"popular envelope", chainsTarget("repository_id=billing&limit=10"), EnvelopeMIME},
	}
	runPackageRegistryDualDifferentialOver(t, "package-registry-dependency-chains-popular", inputs, library)
	rec := servePackageRegistryIdentical(library, inputs[0].target, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("popular = %d %q, want 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "popular", rec.Body.String(), `"truncated":false`, `"publishers_truncated":true`)
}

// TestPackageRegistryDependencyChainsSelectorLegs pins, on the real
// library, which legs each selector form reaches and the arguments the
// two correlation reads receive: the consumption read anchors on the
// resolved id with the 'consumption' kind and limit+1; the publisher
// read batches the sorted distinct consumed package ids over the
// publication and ownership kinds with limit 201, and is skipped when
// the consumption page is empty. A selector failure reads neither.
func TestPackageRegistryDependencyChainsSelectorLegs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, query     string
		status          int
		catalog, graph  bool
		resolved        string
		publisherAnchor []string
	}{
		{
			"canonical repository id", "repository_id=repository:r_billing&limit=10", 200, false, false, "repository:r_billing",
			[]string{"pkg:npm/@acme/ui", "pkg:npm/left-pad", "pkg:pypi/requests"},
		},
		{"repo- prefixed id", "repository_id=repo-unindexed&limit=10", 200, false, false, "repo-unindexed", nil},
		{
			"catalog name", "repository_id=billing&limit=10", 200, true, false, "repository:r_billing",
			[]string{"pkg:npm/@acme/ui", "pkg:npm/left-pad", "pkg:pypi/requests"},
		},
		{"graph name", "repository_id=legacy&limit=10", 200, true, true, "repository:r_legacy", []string{"pkg:npm/left-pad"}},
		{"scope id falls through to graph", "repository_id=scope-billing&limit=10", 404, true, true, "-", nil},
		{"catalog ambiguity", "repository_id=shared&limit=10", 409, true, false, "-", nil},
		{"unknown repository", "repository_id=nowhere&limit=10", 404, true, true, "-", nil},
		{"invalid limit", "repository_id=billing&limit=0", 400, false, false, "-", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			world := newPackageRegistryChainsWorld()
			graph := newPackageRegistryCorrelationsGraph()
			library := packageRegistryChainsLibrary(t, world, graph)
			if rec := servePackageRegistryIdentical(library, chainsTarget(tc.query), ""); rec.Code != tc.status {
				t.Fatalf("%s = %d %q, want %d", tc.query, rec.Code, rec.Body.String(), tc.status)
			}
			if got := len(world.corr.catalogReads()) > 0; got != tc.catalog {
				t.Errorf("catalog read = %v (%q), want %v", got, world.corr.catalogReads(), tc.catalog)
			}
			if got := len(graph.statements()) > 0; got != tc.graph {
				t.Errorf("graph read = %v (%q), want %v", got, graph.statements(), tc.graph)
			}
			assertPackageRegistryChainsReads(t, world.correlationReads(), tc.resolved, tc.publisherAnchor)
		})
	}
}

// assertPackageRegistryChainsReads checks the correlation reads one
// request made against the documented two-leg shape.
func assertPackageRegistryChainsReads(t *testing.T, reads []packageRegistryChainsRead, resolved string, packages []string) {
	t.Helper()
	if resolved == "-" {
		if len(reads) != 0 {
			t.Errorf("correlation reads = %+v, want none", reads)
		}
		return
	}
	want := 1
	if len(packages) > 0 {
		want = 2
	}
	if len(reads) != want {
		t.Fatalf("correlation reads = %+v, want %d", reads, want)
	}
	consumption := reads[0]
	if consumption.publishers() || consumption.repositoryID != resolved || consumption.relationshipKind != chainsConsumption ||
		consumption.packageID != "" || consumption.limit != 11 || len(consumption.allowedRepos)+len(consumption.allowedScopes) != 0 {
		t.Errorf("consumption read = %+v, want repository %q, kind consumption, limit 11, unscoped", consumption, resolved)
	}
	if want == 1 {
		return
	}
	pub := reads[1]
	if !slices.Equal(pub.packageIDs, packages) || !slices.Equal(pub.relationshipKinds, []string{chainsPublication, chainsOwnership}) ||
		pub.repositoryID != "" || pub.relationshipKind != "" || pub.limit != 201 || len(pub.allowedRepos)+len(pub.allowedScopes) != 0 {
		t.Errorf("publisher read = %+v, want package_ids %q, kinds publication/ownership, limit 201, unscoped", pub, packages)
	}
}

// TestPackageRegistryDependencyChainsParityStoreErrors pins the failure
// shapes: either correlation leg failing answers the fixed 500 for
// every selector form; the catalog failing answers the selector's fixed
// 500 only for a selector that reaches it; the graph selector read
// failing answers the fixed 500, and a graph deadline its 5xx verdict.
func TestPackageRegistryDependencyChainsParityStoreErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-dependency-chains-forced-failure"
	const chainsMsg = "package dependency chain query failed"
	const selectorMsg = "repository selector lookup failed"
	for _, tc := range []struct {
		name   string
		inject func(*packageRegistryChainsWorld, *packageRegistryFakeGraph)
		cases  map[string]int
		msg    string
	}{
		{
			"consumption read", func(w *packageRegistryChainsWorld, _ *packageRegistryFakeGraph) {
				w.consumptionErr = errors.New(marker)
			},
			map[string]int{"repository_id=billing&limit=5": 500, "repository_id=repository:r_billing&limit=5": 500, "repository_id=legacy&limit=5": 500},
			chainsMsg,
		},
		{
			"publisher read", func(w *packageRegistryChainsWorld, _ *packageRegistryFakeGraph) { w.publishersErr = errors.New(marker) },
			map[string]int{"repository_id=billing&limit=5": 500, "repository_id=quiet&limit=5": 200},
			chainsMsg,
		},
		{
			"catalog read", func(w *packageRegistryChainsWorld, _ *packageRegistryFakeGraph) {
				w.corr.catalogErr = errors.New(marker)
			},
			map[string]int{"repository_id=billing&limit=5": 500, "repository_id=legacy&limit=5": 500, "repository_id=repository:r_billing&limit=5": 200},
			selectorMsg,
		},
		{"graph selector read", func(_ *packageRegistryChainsWorld, g *packageRegistryFakeGraph) {
			g.fail = map[string]error{packageRegistryCorrelationsGraphFragment: errors.New(marker)}
		}, map[string]int{"repository_id=legacy&limit=5": 500, "repository_id=billing&limit=5": 200}, selectorMsg},
		{"graph deadline", func(_ *packageRegistryChainsWorld, g *packageRegistryFakeGraph) {
			g.fail = map[string]error{packageRegistryCorrelationsGraphFragment: context.DeadlineExceeded}
		}, map[string]int{"repository_id=legacy&limit=5": 0}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			world := newPackageRegistryChainsWorld()
			graph := newPackageRegistryCorrelationsGraph()
			tc.inject(world, graph)
			library := packageRegistryChainsLibrary(t, world, graph)
			var inputs []packageRegistryParityInput
			for query := range tc.cases {
				inputs = append(inputs,
					packageRegistryParityInput{query, chainsTarget(query), ""},
					packageRegistryParityInput{query + " envelope", chainsTarget(query), EnvelopeMIME})
			}
			runPackageRegistryDualDifferentialOver(t, "package-registry-dependency-chains-"+tc.name, inputs, library)
			for query, status := range tc.cases {
				rec := servePackageRegistryIdentical(library, chainsTarget(query), "")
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
