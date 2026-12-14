// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #251 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #251 section):
// GET /api/v0/package-registry/packages answers, flag ON, the bytes
// the pinned coreserve library mux answers when mounted directly over
// the same scripted graph and Postgres world, and, flag OFF, the bytes
// of the core forward. The handler reads package rows and version
// counts from the graph and, on an EMPTY page only, the collector
// readiness probe from collector_instances, so the corpus runs over
// four Postgres worlds: collector configured, not configured, another
// collector kind only, and a failing probe (the library's own readiness_unavailable body). Both
// Accept shapes, truncation, every parameter the handler accepts, the
// invalid-parameter 400 shapes, graph failures, the trailing-slash
// twin, and the v1 alias are compared whole: status, handler-set
// headers, and body.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"testing"
)

const packageRegistryPackagesTarget = "/api/v0/package-registry/packages"

// packageRegistryPackagesCorpus is the (:Package) world: six npm rows
// (two sharing a normalized_name across registries, one with no uid so
// the handler files an identity issue), two pypi rows, one gomod row.
func packageRegistryPackagesCorpus() []map[string]any {
	pkg := func(id, ecosystem, registry, namespace, name, visibility string) map[string]any {
		return map[string]any{
			"package_id": id, "ecosystem": ecosystem, "registry": registry,
			"namespace": namespace, "normalized_name": name,
			"purl": "pkg:" + ecosystem + "/" + name, "bom_ref": "ref:" + id,
			"package_manager": ecosystem, "source_path": "manifests/" + name + ".json",
			"source_specific_id": "src-" + name, "visibility": visibility,
			"source_confidence": "observed",
		}
	}
	return []map[string]any{
		pkg("pkg:npm/left-pad", "npm", "registry.npmjs.org", "", "left-pad", "public"),
		pkg("pkg:npm/@acme/ui", "npm", "registry.npmjs.org", "@acme", "ui", "public"),
		pkg("pkg:npm/@acme/core", "npm", "npm.acme.example", "@acme", "core", "private"),
		pkg("pkg:npm/shared-name@a", "npm", "registry.npmjs.org", "", "shared-name", "public"),
		pkg("pkg:npm/shared-name@b", "npm", "npm.acme.example", "", "shared-name", "private"),
		pkg("", "npm", "registry.npmjs.org", "", "orphan", "public"),
		pkg("pkg:pypi/requests", "pypi", "pypi.org", "", "requests", "public"),
		pkg("pkg:pypi/flask", "pypi", "pypi.org", "", "flask", "unknown"),
		pkg("pkg:gomod/github.com/acme/x", "gomod", "proxy.golang.org", "github.com/acme", "x", "public"),
	}
}

// packageRegistryPackagesVersions is the per-package (:PackageVersion)
// count; a package absent here has zero versions (the handler
// zero-fills).
var packageRegistryPackagesVersions = map[string]int64{
	"pkg:npm/left-pad":            12,
	"pkg:npm/@acme/ui":            3,
	"pkg:pypi/requests":           40,
	"pkg:gomod/github.com/acme/x": 1,
}

const (
	packageRegistryPackagesRowsFragment   = "RETURN p.uid AS package_id"
	packageRegistryPackagesCountsFragment = "MATCH (v:PackageVersion)"
)

// newPackageRegistryPackagesGraph builds a scripted graph serving the
// packages list's two Cypher shapes through the shared fake's extra
// hook: the anchored page (by package_id, by ecosystem+name, or by
// ecosystem; ordered ecosystem, normalized_name, uid; limited) and the
// per-page version counts. Any other statement fails closed in the
// shared fake.
func newPackageRegistryPackagesGraph(corpus []map[string]any, versions map[string]int64) *packageRegistryFakeGraph {
	fake := newPackageRegistryFakeGraph(nil)
	fake.extra = func(cypher string, params map[string]any) ([]map[string]any, bool) {
		switch {
		case strings.Contains(cypher, packageRegistryPackagesRowsFragment):
			return packageRegistryPackagesPage(corpus, params), true
		case strings.Contains(cypher, packageRegistryPackagesCountsFragment):
			ids, _ := params["package_ids"].([]string)
			var rows []map[string]any
			for _, id := range ids {
				if n := versions[id]; n > 0 {
					rows = append(rows, map[string]any{"package_id": id, "version_count": n})
				}
			}
			return rows, true
		}
		return nil, false
	}
	return fake
}

// packageRegistryPackagesPage emulates the anchored read.
func packageRegistryPackagesPage(corpus []map[string]any, params map[string]any) []map[string]any {
	id, _ := params["package_id"].(string)
	ecosystem, _ := params["ecosystem"].(string)
	name, _ := params["name"].(string)
	var rows []map[string]any
	for _, row := range corpus {
		switch {
		case id != "":
			if row["package_id"] != id {
				continue
			}
		case name != "":
			if row["ecosystem"] != ecosystem || row["normalized_name"] != name {
				continue
			}
		default:
			if row["ecosystem"] != ecosystem {
				continue
			}
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		for _, key := range []string{"ecosystem", "normalized_name", "package_id"} {
			a, b := rows[i][key].(string), rows[j][key].(string)
			if a != b {
				return a < b
			}
		}
		return false
	})
	if limit := intParam(params, "limit"); limit >= 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

// packageRegistryPackagesLibrary builds the pinned library over the
// scripted graph and a Postgres world. The world is returned so a
// test can assert when the readiness probe ran.
func packageRegistryPackagesLibrary(t *testing.T, world *packageRegistryPGWorld, graph *packageRegistryFakeGraph) (http.Handler, *sql.DB) {
	t.Helper()
	db := packageRegistryPGDB(t, world)
	return packageRegistryLibraryOver(t, db, graph), db
}

// packageRegistryPackagesNonEmpty are rows whose page is never empty,
// so the readiness probe never runs for them.
var packageRegistryPackagesNonEmpty = []packageRegistryParityInput{
	{"npm", packageRegistryPackagesTarget + "?ecosystem=npm&limit=10", ""},
	{"npm envelope", packageRegistryPackagesTarget + "?ecosystem=npm&limit=10", EnvelopeMIME},
	{"npm padded limit", packageRegistryPackagesTarget + "?ecosystem=npm&limit=%205%20", ""},
	{"truncated", packageRegistryPackagesTarget + "?ecosystem=npm&limit=2", ""},
	{"truncated envelope", packageRegistryPackagesTarget + "?ecosystem=npm&limit=2", EnvelopeMIME},
	{"limit one", packageRegistryPackagesTarget + "?ecosystem=npm&limit=1", ""},
	{"exact fit", packageRegistryPackagesTarget + "?ecosystem=gomod&limit=1", ""},
	{"max limit", packageRegistryPackagesTarget + "?ecosystem=pypi&limit=200", ""},
	{"identity issue page", packageRegistryPackagesTarget + "?ecosystem=npm&limit=6", ""},
	{"by package id", packageRegistryPackagesTarget + "?package_id=pkg:npm/left-pad&limit=5", ""},
	{"by package id envelope", packageRegistryPackagesTarget + "?package_id=pkg:npm/left-pad&limit=5", EnvelopeMIME},
	{"package id with ecosystem", packageRegistryPackagesTarget + "?package_id=pkg:pypi/flask&ecosystem=pypi&limit=5", ""},
	{"name", packageRegistryPackagesTarget + "?ecosystem=npm&name=left-pad&limit=5", ""},
	{"shared name", packageRegistryPackagesTarget + "?ecosystem=npm&name=shared-name&limit=5", ""},
	{"shared name truncated", packageRegistryPackagesTarget + "?ecosystem=npm&name=shared-name&limit=1", ""},
	{"ignored cursor", packageRegistryPackagesTarget + "?ecosystem=pypi&limit=5&cursor=opaque", ""},
	{"ignored unknown param", packageRegistryPackagesTarget + "?ecosystem=pypi&limit=5&visibility=public", ""},
	{"trailing slash", packageRegistryPackagesTarget + "/?ecosystem=npm&limit=5", ""},
	{"trailing slash envelope", packageRegistryPackagesTarget + "/?ecosystem=npm&limit=5", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/packages?ecosystem=npm&limit=5", ""},
	{"v1 trailing slash", "/api/v1/package-registry/packages/?ecosystem=npm&limit=5", ""},
	{"subtree probe", packageRegistryPackagesTarget + "/probe", ""},
}

// packageRegistryPackagesInvalid are the parameter-validation 400s the
// handler answers before any store read.
var packageRegistryPackagesInvalid = []packageRegistryParityInput{
	{"missing limit", packageRegistryPackagesTarget + "?ecosystem=npm", ""},
	{"missing limit envelope", packageRegistryPackagesTarget + "?ecosystem=npm", EnvelopeMIME},
	{"zero limit", packageRegistryPackagesTarget + "?ecosystem=npm&limit=0", ""},
	{"negative limit", packageRegistryPackagesTarget + "?ecosystem=npm&limit=-1", ""},
	{"over max limit", packageRegistryPackagesTarget + "?ecosystem=npm&limit=201", ""},
	{"non-numeric limit", packageRegistryPackagesTarget + "?ecosystem=npm&limit=banana", ""},
	{"name without ecosystem", packageRegistryPackagesTarget + "?name=left-pad&limit=5", ""},
	{"no anchor", packageRegistryPackagesTarget + "?limit=5", ""},
	{"no anchor envelope", packageRegistryPackagesTarget + "?limit=5", EnvelopeMIME},
	{"no params", packageRegistryPackagesTarget, ""},
}

// packageRegistryPackagesEmpty are rows whose page is empty over the
// corpus, so the handler consults the collector readiness probe.
var packageRegistryPackagesEmpty = []packageRegistryParityInput{
	{"unknown ecosystem", packageRegistryPackagesTarget + "?ecosystem=cargo&limit=5", ""},
	{"unknown ecosystem envelope", packageRegistryPackagesTarget + "?ecosystem=cargo&limit=5", EnvelopeMIME},
	{"unknown package id", packageRegistryPackagesTarget + "?package_id=pkg:npm/nope&limit=5", ""},
	{"unknown name", packageRegistryPackagesTarget + "?ecosystem=npm&name=nope&limit=5", ""},
	{"empty trailing slash", packageRegistryPackagesTarget + "/?ecosystem=cargo&limit=5", ""},
	{"empty v1 alias", "/api/v1/package-registry/packages?ecosystem=cargo&limit=5", ""},
}

// TestPackageRegistryPackagesParity pins the non-empty and invalid
// corpus over the seeded world and proves the happy-path rows are real
// answers, not empty worlds compared equal. The readiness probe never
// runs for these rows.
func TestPackageRegistryPackagesParity(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
	world := newPackageRegistryPackagesHintWorld()
	library, _ := packageRegistryPackagesLibrary(t, world, graph)
	inputs := append(append([]packageRegistryParityInput(nil), packageRegistryPackagesNonEmpty...), packageRegistryPackagesInvalid...)
	runPackageRegistryDualDifferentialOver(t, "package-registry-packages", inputs, library)
	if probes := world.collectorProbes(); len(probes) != 0 {
		t.Errorf("readiness probes = %q, want none: a non-empty page and a 400 never probe", probes)
	}
	// Since core #12729 a non-empty page reads its packages'
	// vulnerability hints from Postgres; that read is the only
	// statement these rows may issue, and the non-empty rows must
	// issue it.
	stmts := world.statements()
	if len(stmts) == 0 {
		t.Error("Postgres statements = none, want the per-page vulnerability-hint reads")
	}
	for _, stmt := range stmts {
		if !strings.Contains(stmt, packageRegistryHintQueryFragment) {
			t.Errorf("Postgres statement %.120q, want only vulnerability-hint reads: these rows read rows from the graph", stmt)
		}
	}

	rec := servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?ecosystem=npm&limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("seeded packages = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	// The pinned library reads limit+1 rows and reports truncation only
	// when the lookahead row is a real package. Here the lookahead is
	// the uid-less orphan (an identity issue), so the page answers
	// truncated=false with the issue filed; the next leg pins the
	// truncated=true shape where the lookahead is a package.
	packageRegistryAssertBody(t, "seeded packages", rec.Body.String(),
		`"count":2`, `"limit":2`, `"truncated":false`, `"package_id":"pkg:npm/@acme/core"`, `"package_id":"pkg:npm/left-pad"`,
		`"reason":"package_id_missing"`,
		`"version_count":0`, `"readiness_state":"ready_with_results"`, `"advisory_id":"GHSA-lp-0001"`)
	rec = servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?ecosystem=pypi&limit=1", "")
	packageRegistryAssertBody(t, "truncated packages", rec.Body.String(),
		`"count":1`, `"limit":1`, `"truncated":true`, `"package_id":"pkg:pypi/flask"`, `"next_cursor":"`)
	rec = servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?ecosystem=npm&limit=6", "")
	packageRegistryAssertBody(t, "identity issue", rec.Body.String(),
		`"reason":"package_id_missing"`, `"truncated":false`, `"version_count":12`)
	for target, want := range map[string]int{
		packageRegistryPackagesTarget + "?ecosystem=npm":                   http.StatusBadRequest,
		packageRegistryPackagesTarget + "?name=x&limit=5":                  http.StatusBadRequest,
		packageRegistryPackagesTarget + "?ecosystem=npm&limit=201":         http.StatusBadRequest,
		packageRegistryPackagesTarget + "?ecosystem=npm&limit=5":           http.StatusOK,
		packageRegistryPackagesTarget + "?package_id=pkg:npm/nope&limit=1": http.StatusOK,
	} {
		if got := servePackageRegistryIdentical(library, target, "").Code; got != want {
			t.Errorf("%s = %d, want %d", target, got, want)
		}
	}
}

// TestPackageRegistryPackagesParityEmptyPageReadiness pins the empty
// page over each Postgres world: collector configured answers
// ready_zero_results, not configured answers not_configured, and a
// failing probe answers the library's own readiness_unavailable 200.
// Each leg compares the lane to the direct mount (and to the core
// forward) byte for byte. The exactly-one-probe-per-empty-request
// count is not asserted here (the differential serves each row more
// than once); it is pinned in TestPackageRegistryPackagesOnUsesNoCore.
func TestPackageRegistryPackagesParityEmptyPageReadiness(t *testing.T) {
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
			graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
			library, _ := packageRegistryPackagesLibrary(t, tc.world, graph)
			runPackageRegistryDualDifferentialOver(t, "package-registry-packages-empty-"+tc.name, packageRegistryPackagesEmpty, library)

			rec := servePackageRegistryIdentical(library, packageRegistryPackagesEmpty[0].target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("empty page = %d %q, want the handler 200", rec.Code, rec.Body.String())
			}
			packageRegistryAssertBody(t, "empty page", rec.Body.String(),
				`"count":0`, `"packages":[]`, `"readiness_state":"`+tc.state+`"`, `"collector_kind":"package_registry"`)
			if strings.Contains(rec.Body.String(), "package-registry-pg-forced-failure") {
				t.Errorf("empty page leaks backend text: %q", rec.Body.String())
			}
			// The empty page issues one graph read (rows) and skips the
			// version-count round trip entirely.
			for _, stmt := range graph.statements() {
				if strings.Contains(stmt, packageRegistryPackagesCountsFragment) {
					t.Errorf("empty page ran a version-count statement: %q", stmt)
				}
			}
		})
	}
}

// TestPackageRegistryPackagesDispatchesEveryGraphStatement serves one
// page through a caller-held fake and pins that both graph reads the
// handler issues dispatch to a canned shape: the anchored page, then
// the version counts. An undispatched statement would 500 both parity
// legs; this pins that the corpus exercises real rows instead.
func TestPackageRegistryPackagesDispatchesEveryGraphStatement(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
	world := newPackageRegistryPGWorld()
	library, _ := packageRegistryPackagesLibrary(t, world, graph)
	rec := servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?ecosystem=pypi&limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("packages = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if reads := world.hintReadIDs(); len(reads) != 1 {
		t.Errorf("hint reads = %q, want one per non-empty page", reads)
	}
	stmts := graph.statements()
	if len(stmts) != 2 || !strings.Contains(stmts[0], packageRegistryPackagesRowsFragment) || !strings.Contains(stmts[1], packageRegistryPackagesCountsFragment) {
		t.Errorf("packages issued %d statements %q, want the page then the version counts", len(stmts), stmts)
	}
}

// TestPackageRegistryPackagesParityGraphErrors pins the failure
// shapes: the page read failing and the version-count read failing
// each answer the handler's fixed 500 with no backend text, and a
// graph deadline answers its shared verdict, byte-identical on both
// legs.
func TestPackageRegistryPackagesParityGraphErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-packages-forced-read-failure"
	for _, tc := range []struct {
		name     string
		fragment string
		err      error
		status   int
		msg      string
	}{
		{"page read", packageRegistryPackagesRowsFragment, errors.New(marker), http.StatusInternalServerError, "package registry package query failed"},
		{"version counts", packageRegistryPackagesCountsFragment, errors.New(marker), http.StatusInternalServerError, "package registry package version count query failed"},
		{"deadline", packageRegistryPackagesRowsFragment, context.DeadlineExceeded, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
			graph.fail = map[string]error{tc.fragment: tc.err}
			library, _ := packageRegistryPackagesLibrary(t, newPackageRegistryPGWorld(packageRegistryCollectorKind), graph)
			inputs := []packageRegistryParityInput{
				{"error", packageRegistryPackagesTarget + "?ecosystem=npm&limit=5", ""},
				{"error envelope", packageRegistryPackagesTarget + "?ecosystem=npm&limit=5", EnvelopeMIME},
				{"error by id", packageRegistryPackagesTarget + "?package_id=pkg:npm/left-pad&limit=5", ""},
			}
			runPackageRegistryDualDifferentialOver(t, "package-registry-packages-"+tc.name, inputs, library)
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
