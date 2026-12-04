// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #249 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #249 section):
// GET /api/v0/package-registry/dependencies answers, flag ON, the
// bytes the pinned coreserve library mux answers when mounted directly
// over the same scripted graph and Postgres world, and, flag OFF, the
// bytes of the core forward. The handler reads dependency rows from
// the graph and, on an EMPTY page only, the collector readiness probe
// from collector_instances, so the corpus runs over four Postgres
// worlds: collector configured, not configured, another collector only,
// and a failing probe (the library's own readiness_unavailable body). Both Accept shapes,
// truncation with its next_cursor, the cursor pair, the selector and
// limit 400 shapes, graph failures, the trailing-slash twin, and the
// v1 alias are compared whole: status, handler-set headers, and body.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"testing"
)

const packageRegistryDependenciesTarget = "/api/v0/package-registry/dependencies"

// packageRegistryDependenciesFragment is the one Cypher shape the
// dependencies handler issues (DependenciesCypher).
const packageRegistryDependenciesFragment = "MATCH (d:PackageDependency)"

// packageRegistryDependenciesCorpus is the (:PackageDependency) world:
// two versions of one npm package (six dependencies, one optional, one
// excluded, two with correlation anchors) and one pypi version. The
// 2.0.0 version includes dep:app0:z, whose id sorts below every 1.0.0
// id, so the cursor tests can tell a version-first keyset from an
// id-first one.
func packageRegistryDependenciesCorpus() []map[string]any {
	dep := func(id, pkg, ver, version, target, ecosystem, name string, optional, excluded bool, anchors []string) map[string]any {
		return map[string]any{
			"dependency_id": id, "source_package_id": pkg, "source_version_id": ver,
			"version": version, "dependency_package_id": target,
			"dependency_ecosystem": ecosystem, "dependency_registry": "registry." + ecosystem + ".example",
			"dependency_namespace": "", "dependency_normalized": name,
			"dependency_purl": "pkg:" + ecosystem + "/" + name, "dependency_bom_ref": "ref:" + id,
			"dependency_manager": ecosystem, "dependency_range": "^1.0.0",
			"dependency_type": "runtime", "target_framework": "", "marker": "",
			"optional": optional, "excluded": excluded, "source_confidence": "observed",
			"collector_kind": "package_registry", "collector_instance_id": "pkgreg-1",
			"correlation_anchors": anchors,
		}
	}
	return []map[string]any{
		dep("dep:app1:a", "pkg:npm/app", "ver:app@1.0.0", "1.0.0", "pkg:npm/left-pad", "npm", "left-pad", false, false, nil),
		dep("dep:app1:b", "pkg:npm/app", "ver:app@1.0.0", "1.0.0", "pkg:npm/is-odd", "npm", "is-odd", true, false, []string{"repo:acme/app"}),
		dep("dep:app1:c", "pkg:npm/app", "ver:app@1.0.0", "1.0.0", "pkg:npm/lodash", "npm", "lodash", false, true, nil),
		dep("dep:app0:z", "pkg:npm/app", "ver:app@2.0.0", "2.0.0", "pkg:npm/semver", "npm", "semver", false, false, nil),
		dep("dep:app2:a", "pkg:npm/app", "ver:app@2.0.0", "2.0.0", "pkg:npm/left-pad", "npm", "left-pad", false, false, nil),
		dep("dep:app2:b", "pkg:npm/app", "ver:app@2.0.0", "2.0.0", "pkg:npm/chalk", "npm", "chalk", false, false, []string{"repo:acme/app", "repo:acme/lib"}),
		dep("dep:web1:a", "pkg:pypi/web", "ver:web@0.1", "0.1", "pkg:pypi/requests", "pypi", "requests", false, false, nil),
	}
}

// newPackageRegistryDependenciesGraph builds a scripted graph serving
// the dependencies Cypher through the shared fake's extra hook: the
// selector filter, the cursor window, the (version_id, uid) order, and
// the LIMIT. Any other statement fails closed in the shared fake.
func newPackageRegistryDependenciesGraph(corpus []map[string]any) *packageRegistryFakeGraph {
	fake := newPackageRegistryFakeGraph(nil)
	fake.extra = func(cypher string, params map[string]any) ([]map[string]any, bool) {
		if !strings.Contains(cypher, packageRegistryDependenciesFragment) {
			return nil, false
		}
		return packageRegistryDependenciesPage(corpus, params), true
	}
	return fake
}

// packageRegistryDependenciesPage emulates DependenciesCypher.
func packageRegistryDependenciesPage(corpus []map[string]any, params map[string]any) []map[string]any {
	str := func(key string) string { s, _ := params[key].(string); return s }
	pkgID, verID := str("package_id"), str("version_id")
	afterVer, afterDep := str("after_version_id"), str("after_dependency_id")
	var rows []map[string]any
	for _, row := range corpus {
		ver, dep := row["source_version_id"].(string), row["dependency_id"].(string)
		switch {
		case pkgID != "" && row["source_package_id"] != pkgID:
			continue
		case verID != "" && ver != verID:
			continue
		case afterVer != "" && ver <= afterVer && (ver < afterVer || dep <= afterDep):
			continue
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		vi, vj := rows[i]["source_version_id"].(string), rows[j]["source_version_id"].(string)
		if vi != vj {
			return vi < vj
		}
		return rows[i]["dependency_id"].(string) < rows[j]["dependency_id"].(string)
	})
	if limit := intParam(params, "limit"); limit >= 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

// packageRegistryDependenciesLibrary builds the pinned library over
// the scripted graph and a Postgres world.
func packageRegistryDependenciesLibrary(t *testing.T, world *packageRegistryPGWorld, graph *packageRegistryFakeGraph) (http.Handler, *sql.DB) {
	t.Helper()
	db := packageRegistryPGDB(t, world)
	return packageRegistryLibraryOver(t, db, graph), db
}

// packageRegistryDependenciesNonEmpty are rows whose page is never
// empty, so the readiness probe never runs for them.
var packageRegistryDependenciesNonEmpty = []packageRegistryParityInput{
	{"by package id", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=10", ""},
	{"by package id envelope", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=10", EnvelopeMIME},
	{"by version id", packageRegistryDependenciesTarget + "?version_id=ver:app@1.0.0&limit=10", ""},
	{"by version id envelope", packageRegistryDependenciesTarget + "?version_id=ver:app@2.0.0&limit=10", EnvelopeMIME},
	{"package and version", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&version_id=ver:app@2.0.0&limit=10", ""},
	{"other package", packageRegistryDependenciesTarget + "?package_id=pkg:pypi/web&limit=10", ""},
	{"padded limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=%205%20", ""},
	{"truncated", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=2", ""},
	{"truncated envelope", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=2", EnvelopeMIME},
	{"limit one", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=1", ""},
	{"exact fit", packageRegistryDependenciesTarget + "?version_id=ver:app@1.0.0&limit=3", ""},
	{"max limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=200", ""},
	{"cursor next page", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=2&after_version_id=ver:app@1.0.0&after_dependency_id=dep:app1:b", ""},
	{"cursor across versions", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5&after_version_id=ver:app@1.0.0&after_dependency_id=dep:app1:c", ""},
	{"cursor envelope", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=1&after_version_id=ver:app@1.0.0&after_dependency_id=dep:app1:a", EnvelopeMIME},
	{"ignored unknown param", packageRegistryDependenciesTarget + "?package_id=pkg:pypi/web&limit=5&ecosystem=npm", ""},
	{"trailing slash", packageRegistryDependenciesTarget + "/?package_id=pkg:npm/app&limit=5", ""},
	{"trailing slash envelope", packageRegistryDependenciesTarget + "/?package_id=pkg:npm/app&limit=5", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/dependencies?package_id=pkg:npm/app&limit=5", ""},
	{"v1 trailing slash", "/api/v1/package-registry/dependencies/?package_id=pkg:npm/app&limit=5", ""},
	{"subtree probe", packageRegistryDependenciesTarget + "/probe?package_id=pkg:npm/app&limit=5", ""},
}

// packageRegistryDependenciesInvalid are the parameter-validation 400s
// the handler answers before any store read.
var packageRegistryDependenciesInvalid = []packageRegistryParityInput{
	{"missing limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app", ""},
	{"missing limit envelope", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app", EnvelopeMIME},
	{"zero limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=0", ""},
	{"negative limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=-1", ""},
	{"over max limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=201", ""},
	{"non-numeric limit", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=banana", ""},
	{"no selector", packageRegistryDependenciesTarget + "?limit=5", ""},
	{"no selector envelope", packageRegistryDependenciesTarget + "?limit=5", EnvelopeMIME},
	{"no params", packageRegistryDependenciesTarget, ""},
	{"cursor version only", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5&after_version_id=ver:app@1.0.0", ""},
	{"cursor dependency only", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5&after_dependency_id=dep:app1:a", ""},
	{"cursor only no selector", packageRegistryDependenciesTarget + "?limit=5&after_version_id=v&after_dependency_id=d", ""},
}

// packageRegistryDependenciesEmpty are rows whose page is empty over
// the corpus, so the handler consults the collector readiness probe.
var packageRegistryDependenciesEmpty = []packageRegistryParityInput{
	{"unknown package id", packageRegistryDependenciesTarget + "?package_id=pkg:npm/nope&limit=5", ""},
	{"unknown package id envelope", packageRegistryDependenciesTarget + "?package_id=pkg:npm/nope&limit=5", EnvelopeMIME},
	{"unknown version id", packageRegistryDependenciesTarget + "?version_id=ver:nope@1&limit=5", ""},
	{"cursor past the end", packageRegistryDependenciesTarget + "?package_id=pkg:pypi/web&limit=5&after_version_id=ver:web@0.1&after_dependency_id=dep:web1:a", ""},
	{"empty trailing slash", packageRegistryDependenciesTarget + "/?package_id=pkg:npm/nope&limit=5", ""},
	{"empty v1 alias", "/api/v1/package-registry/dependencies?package_id=pkg:npm/nope&limit=5", ""},
}

// TestPackageRegistryDependenciesParity pins the non-empty and invalid
// corpus over the seeded world and proves the happy-path rows are real
// answers, not empty worlds compared equal. The handler skips the
// readiness probe on a non-empty page (collectorListReadiness) and
// answers every 400 before any store read, so these rows read no
// Postgres at all.
func TestPackageRegistryDependenciesParity(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryDependenciesGraph(packageRegistryDependenciesCorpus())
	world := newPackageRegistryPGWorld(packageRegistryCollectorKind)
	library, _ := packageRegistryDependenciesLibrary(t, world, graph)
	inputs := append(append([]packageRegistryParityInput(nil), packageRegistryDependenciesNonEmpty...), packageRegistryDependenciesInvalid...)
	runPackageRegistryDualDifferentialOver(t, "package-registry-dependencies", inputs, library)
	if probes := world.collectorProbes(); len(probes) != 0 {
		t.Errorf("readiness probes = %q, want none: a non-empty page and a 400 never probe", probes)
	}
	if stmts := world.statements(); len(stmts) != 0 {
		t.Errorf("Postgres statements = %q, want none: these rows read only the graph", stmts)
	}

	rec := servePackageRegistryIdentical(library, packageRegistryDependenciesTarget+"?package_id=pkg:npm/app&limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("seeded dependencies = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "seeded dependencies", rec.Body.String(),
		`"count":2`, `"limit":2`, `"truncated":true`, `"dependency_id":"dep:app1:a"`, `"dependency_id":"dep:app1:b"`,
		`"next_cursor":{"after_dependency_id":"dep:app1:b","after_version_id":"ver:app@1.0.0"}`,
		`"correlation_anchors":["repo:acme/app"]`, `"readiness_state":"ready_with_results"`)
	rec = servePackageRegistryIdentical(library, packageRegistryDependenciesTarget+"?version_id=ver:app@1.0.0&limit=3", "")
	packageRegistryAssertBody(t, "exact fit", rec.Body.String(), `"count":3`, `"truncated":false`, `"excluded":true`, `"optional":true`)
	if strings.Contains(rec.Body.String(), "next_cursor") {
		t.Errorf("exact fit carries a next_cursor: %q", rec.Body.String())
	}
	for target, want := range map[string]int{
		packageRegistryDependenciesTarget + "?package_id=pkg:npm/app":                                        http.StatusBadRequest,
		packageRegistryDependenciesTarget + "?limit=5":                                                       http.StatusBadRequest,
		packageRegistryDependenciesTarget + "?package_id=x&limit=5&after_version_id=v":                       http.StatusBadRequest,
		packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5":                                http.StatusOK,
		packageRegistryDependenciesTarget + "?version_id=ver:nope@1&limit=1":                                 http.StatusOK,
		packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=201":                              http.StatusBadRequest,
		packageRegistryDependenciesTarget + "?version_id=ver:app@1.0.0&limit=5&after_dependency_id=dep:a":    http.StatusBadRequest,
		packageRegistryDependenciesTarget + "?version_id=ver:app@1.0.0&limit=5&after_dependency_id=&bogus=1": http.StatusOK,
	} {
		if got := servePackageRegistryIdentical(library, target, "").Code; got != want {
			t.Errorf("%s = %d, want %d", target, got, want)
		}
	}
}

// TestPackageRegistryDependenciesParityEmptyPageReadiness pins the
// empty page over each Postgres world: collector configured answers
// ready_zero_results, not configured answers not_configured, and a
// failing probe answers the library's own readiness_unavailable 200.
// Each leg compares the lane to the direct mount (and to the core
// forward) byte for byte.
func TestPackageRegistryDependenciesParityEmptyPageReadiness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		world *packageRegistryPGWorld
		state string
	}{
		{"configured", newPackageRegistryPGWorld(packageRegistryCollectorKind), "ready_zero_results"},
		{"not configured", newPackageRegistryPGWorld(), "not_configured"},
		{"other collector only", newPackageRegistryPGWorld("aws"), "not_configured"},
		{"probe failure", func() *packageRegistryPGWorld {
			w := newPackageRegistryPGWorld(packageRegistryCollectorKind)
			w.queryErr = errors.New("package-registry-pg-forced-failure")
			return w
		}(), "readiness_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			graph := newPackageRegistryDependenciesGraph(packageRegistryDependenciesCorpus())
			library, _ := packageRegistryDependenciesLibrary(t, tc.world, graph)
			runPackageRegistryDualDifferentialOver(t, "package-registry-dependencies-empty-"+tc.name, packageRegistryDependenciesEmpty, library)

			rec := servePackageRegistryIdentical(library, packageRegistryDependenciesEmpty[0].target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("empty page = %d %q, want the handler 200", rec.Code, rec.Body.String())
			}
			packageRegistryAssertBody(t, "empty page", rec.Body.String(),
				`"count":0`, `"dependencies":[]`, `"readiness_state":"`+tc.state+`"`, `"collector_kind":"package_registry"`)
			if strings.Contains(rec.Body.String(), "package-registry-pg-forced-failure") {
				t.Errorf("empty page leaks backend text: %q", rec.Body.String())
			}
		})
	}
}

// TestPackageRegistryDependenciesDispatchesTheGraphStatement serves one
// page through a caller-held fake and pins that the single graph read
// the handler issues dispatches to the canned shape. An undispatched
// statement would 500 both parity legs; this pins that the corpus
// exercises real rows instead.
func TestPackageRegistryDependenciesDispatchesTheGraphStatement(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryDependenciesGraph(packageRegistryDependenciesCorpus())
	library, _ := packageRegistryDependenciesLibrary(t, newPackageRegistryPGWorld(), graph)
	rec := servePackageRegistryIdentical(library, packageRegistryDependenciesTarget+"?package_id=pkg:pypi/web&limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("dependencies = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	stmts := graph.statements()
	if len(stmts) != 1 || !strings.Contains(stmts[0], packageRegistryDependenciesFragment) {
		t.Errorf("dependencies issued %d statements %q, want the one dependency page read", len(stmts), stmts)
	}
}

// TestPackageRegistryDependenciesParityGraphErrors pins the failure
// shapes: the page read failing answers the handler's fixed 500 with no
// backend text, and a graph deadline answers its shared verdict,
// byte-identical on both legs.
func TestPackageRegistryDependenciesParityGraphErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-dependencies-forced-read-failure"
	for _, tc := range []struct {
		name   string
		err    error
		status int
		msg    string
	}{
		{"page read", errors.New(marker), http.StatusInternalServerError, "package registry dependency query failed"},
		{"deadline", context.DeadlineExceeded, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			graph := newPackageRegistryDependenciesGraph(packageRegistryDependenciesCorpus())
			graph.fail = map[string]error{packageRegistryDependenciesFragment: tc.err}
			library, _ := packageRegistryDependenciesLibrary(t, newPackageRegistryPGWorld(packageRegistryCollectorKind), graph)
			inputs := []packageRegistryParityInput{
				{"error", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5", ""},
				{"error envelope", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5", EnvelopeMIME},
				{"error by version", packageRegistryDependenciesTarget + "?version_id=ver:app@1.0.0&limit=5", ""},
				{"error with cursor", packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=5&after_version_id=a&after_dependency_id=b", ""},
			}
			runPackageRegistryDualDifferentialOver(t, "package-registry-dependencies-"+tc.name, inputs, library)
			rec := servePackageRegistryIdentical(library, inputs[0].target, "")
			if tc.status != 0 && (rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.msg)) {
				t.Errorf("%s = %d %q, want the %d %q", tc.name, rec.Code, rec.Body.String(), tc.status, tc.msg)
			}
			if tc.status == 0 && rec.Code < http.StatusInternalServerError {
				t.Errorf("%s = %d %q, want a 5xx graph verdict", tc.name, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), marker) {
				t.Errorf("%s body leaks backend text: %q", tc.name, rec.Body.String())
			}
		})
	}
}
