// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #254 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #254 section):
// GET /api/v0/package-registry/versions answers, flag ON, the bytes
// the pinned coreserve library mux answers when mounted directly over
// the same scripted graph and Postgres world, and, flag OFF, the bytes
// of the core forward. The handler reads the package's versions from
// the graph and, on an EMPTY page only, the collector readiness probe
// from collector_instances, so the empty corpus runs over three
// Postgres worlds: collector configured, not configured, and a failing
// probe (the library's own readiness_unavailable body). Both Accept
// shapes, truncation, the invalid-parameter 400 shapes, graph
// failures, the trailing-slash twin, the subtree twin, and the v1
// alias are compared whole: status, handler-set headers, and body.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"
)

const packageRegistryVersionsTarget = "/api/v0/package-registry/versions"

// packageRegistryVersionsRowsFragment names the one Cypher shape the
// versions handler issues.
const packageRegistryVersionsRowsFragment = "RETURN v.uid AS version_id"

// packageRegistryVersionsCorpus is the (:PackageVersion) world keyed
// by package uid: left-pad has five versions (a mix of flags and of
// string and time.Time published_at), requests two, flask one, and
// ghost none.
func packageRegistryVersionsCorpus() map[string][]map[string]any {
	ver := func(pkg, version string, published any, flags ...string) map[string]any {
		row := map[string]any{
			"version_id": pkg + "@" + version, "package_id": pkg, "version": version,
			"purl": "pkg:npm/x@" + version, "bom_ref": "ref:" + pkg + "@" + version,
			"package_manager": "npm", "published_at": published,
			"is_yanked": false, "is_unlisted": false, "is_deprecated": false, "is_retracted": false,
		}
		for _, f := range flags {
			row[f] = true
		}
		return row
	}
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	return map[string][]map[string]any{
		"pkg:npm/left-pad": {
			ver("pkg:npm/left-pad", "1.0.0", at),
			ver("pkg:npm/left-pad", "1.1.0", "2026-03-05T00:00:00Z", "is_yanked"),
			ver("pkg:npm/left-pad", "1.2.0", nil, "is_unlisted"),
			ver("pkg:npm/left-pad", "2.0.0", time.Time{}, "is_deprecated"),
			ver("pkg:npm/left-pad", "0.9.0", at.Add(-24*time.Hour), "is_retracted"),
		},
		"pkg:pypi/requests": {
			ver("pkg:pypi/requests", "2.31.0", at),
			ver("pkg:pypi/requests", "2.32.0", at.Add(time.Hour)),
		},
		"pkg:pypi/flask": {ver("pkg:pypi/flask", "3.0.0", at)},
	}
}

// newPackageRegistryVersionsGraph builds a scripted graph serving the
// versions handler's one Cypher shape through the shared fake's extra
// hook: the package's versions ordered by version then uid, limited
// by the $limit parameter. Any other statement fails closed in the
// shared fake.
func newPackageRegistryVersionsGraph(corpus map[string][]map[string]any) *packageRegistryFakeGraph {
	fake := newPackageRegistryFakeGraph(nil)
	fake.extra = func(cypher string, params map[string]any) ([]map[string]any, bool) {
		if !strings.Contains(cypher, packageRegistryVersionsRowsFragment) {
			return nil, false
		}
		// A missing or non-int limit means the caller drifted from the
		// pinned shape: decline the statement so the shared fake fails
		// closed with its no-canned-response error instead of serving
		// an empty page.
		var limit int
		switch v := params["limit"].(type) {
		case int:
			limit = v
		case int64:
			limit = int(v)
		default:
			return nil, false
		}
		id, _ := params["package_id"].(string)
		rows := append([]map[string]any(nil), corpus[id]...)
		sort.SliceStable(rows, func(i, j int) bool {
			for _, key := range []string{"version", "version_id"} {
				a, b := rows[i][key].(string), rows[j][key].(string)
				if a != b {
					return a < b
				}
			}
			return false
		})
		if limit >= 0 && len(rows) > limit {
			rows = rows[:limit]
		}
		return rows, true
	}
	return fake
}

// packageRegistryVersionsLibrary builds the pinned library over the
// scripted graph and a Postgres world.
func packageRegistryVersionsLibrary(t *testing.T, world *packageRegistryPGWorld, graph *packageRegistryFakeGraph) (http.Handler, *sql.DB) {
	t.Helper()
	db := packageRegistryPGDB(t, world)
	return packageRegistryLibraryOver(t, db, graph), db
}

// packageRegistryVersionsNonEmpty are rows whose page is never empty,
// so the readiness probe never runs for them. The subtree twin
// (/versions/probe) answers the library's own 404 on both legs.
var packageRegistryVersionsNonEmpty = []packageRegistryParityInput{
	{"left-pad", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=10", ""},
	{"left-pad envelope", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=10", EnvelopeMIME},
	{"padded limit", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=%205%20", ""},
	{"truncated", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=2", ""},
	{"truncated envelope", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=2", EnvelopeMIME},
	{"limit one", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=1", ""},
	{"exact fit", packageRegistryVersionsTarget + "?package_id=pkg:pypi/flask&limit=1", ""},
	{"exact fit two", packageRegistryVersionsTarget + "?package_id=pkg:pypi/requests&limit=2", ""},
	{"max limit", packageRegistryVersionsTarget + "?package_id=pkg:pypi/requests&limit=200", ""},
	{"padded package id", packageRegistryVersionsTarget + "?package_id=%20pkg:pypi/flask%20&limit=5", ""},
	{"ignored extra params", packageRegistryVersionsTarget + "?package_id=pkg:pypi/flask&limit=5&ecosystem=pypi&cursor=x", ""},
	{"trailing slash", packageRegistryVersionsTarget + "/?package_id=pkg:npm/left-pad&limit=5", ""},
	{"trailing slash envelope", packageRegistryVersionsTarget + "/?package_id=pkg:npm/left-pad&limit=5", EnvelopeMIME},
	{"subtree twin", packageRegistryVersionsTarget + "/probe?package_id=pkg:npm/left-pad&limit=5", ""},
	{"subtree twin envelope", packageRegistryVersionsTarget + "/probe?package_id=pkg:npm/left-pad&limit=5", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/versions?package_id=pkg:npm/left-pad&limit=5", ""},
	{"v1 trailing slash", "/api/v1/package-registry/versions/?package_id=pkg:npm/left-pad&limit=5", ""},
	{"v1 subtree twin", "/api/v1/package-registry/versions/probe?package_id=pkg:npm/left-pad&limit=5", ""},
}

// packageRegistryVersionsInvalid are the parameter-validation 400s the
// handler answers before any store read: limit is checked first, then
// package_id.
var packageRegistryVersionsInvalid = []packageRegistryParityInput{
	{"missing limit", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad", ""},
	{"missing limit envelope", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad", EnvelopeMIME},
	{"zero limit", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=0", ""},
	{"negative limit", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=-1", ""},
	{"over max limit", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=201", ""},
	{"non-numeric limit", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=banana", ""},
	{"missing package id", packageRegistryVersionsTarget + "?limit=5", ""},
	{"missing package id envelope", packageRegistryVersionsTarget + "?limit=5", EnvelopeMIME},
	{"empty package id", packageRegistryVersionsTarget + "?package_id=&limit=5", ""},
	{"blank package id", packageRegistryVersionsTarget + "?package_id=%20%20&limit=5", ""},
	{"ecosystem only", packageRegistryVersionsTarget + "?ecosystem=npm&limit=5", ""},
	{"no params", packageRegistryVersionsTarget, ""},
	{"v1 missing package id", "/api/v1/package-registry/versions?limit=5", ""},
}

// packageRegistryVersionsEmpty are rows whose page is empty over the
// corpus, so the handler consults the collector readiness probe.
var packageRegistryVersionsEmpty = []packageRegistryParityInput{
	{"unknown package", packageRegistryVersionsTarget + "?package_id=pkg:npm/nope&limit=5", ""},
	{"unknown package envelope", packageRegistryVersionsTarget + "?package_id=pkg:npm/nope&limit=5", EnvelopeMIME},
	{"package without versions", packageRegistryVersionsTarget + "?package_id=pkg:npm/ghost&limit=5", ""},
	{"empty trailing slash", packageRegistryVersionsTarget + "/?package_id=pkg:npm/nope&limit=5", ""},
	{"empty v1 alias", "/api/v1/package-registry/versions?package_id=pkg:npm/nope&limit=5", ""},
}

// TestPackageRegistryVersionsParity pins the non-empty and invalid
// corpus over the seeded world and proves the happy-path rows are real
// answers, not empty worlds compared equal. The readiness probe never
// runs for these rows and no Postgres statement is issued at all.
func TestPackageRegistryVersionsParity(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryVersionsGraph(packageRegistryVersionsCorpus())
	world := newPackageRegistryPGWorld(packageRegistryCollectorKind)
	library, _ := packageRegistryVersionsLibrary(t, world, graph)
	inputs := append(append([]packageRegistryParityInput(nil), packageRegistryVersionsNonEmpty...), packageRegistryVersionsInvalid...)
	runPackageRegistryDualDifferentialOver(t, "package-registry-versions", inputs, library)
	if probes := world.collectorProbes(); len(probes) != 0 {
		t.Errorf("readiness probes = %q, want none: a non-empty page and a 400 never probe", probes)
	}
	if stmts := world.statements(); len(stmts) != 0 {
		t.Errorf("Postgres statements = %q, want none: these rows read only the graph", stmts)
	}

	rec := servePackageRegistryIdentical(library, packageRegistryVersionsTarget+"?package_id=pkg:npm/left-pad&limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("seeded versions = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "seeded versions", rec.Body.String(),
		`"count":2`, `"limit":2`, `"truncated":true`, `"version":"0.9.0"`, `"version":"1.0.0"`,
		`"is_retracted":true`, `"readiness_state":"ready_with_results"`)
	rec = servePackageRegistryIdentical(library, packageRegistryVersionsTarget+"?package_id=pkg:npm/left-pad&limit=10", "")
	packageRegistryAssertBody(t, "all versions", rec.Body.String(),
		`"count":5`, `"truncated":false`, `"is_yanked":true`, `"is_unlisted":true`, `"is_deprecated":true`,
		`"published_at":"2026-03-04T05:06:07Z"`, `"published_at":"2026-03-05T00:00:00Z"`)
	for target, want := range map[string]int{
		packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad":         http.StatusBadRequest,
		packageRegistryVersionsTarget + "?limit=5":                             http.StatusBadRequest,
		packageRegistryVersionsTarget + "?package_id=pkg:npm/x&limit=201":      http.StatusBadRequest,
		packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=5": http.StatusOK,
		packageRegistryVersionsTarget + "?package_id=pkg:npm/nope&limit=1":     http.StatusOK,
		packageRegistryVersionsTarget + "/probe?package_id=pkg:npm/x&limit=1":  http.StatusNotFound,
	} {
		if got := servePackageRegistryIdentical(library, target, "").Code; got != want {
			t.Errorf("%s = %d, want %d", target, got, want)
		}
	}
}

// TestPackageRegistryVersionsParityEmptyPageReadiness pins the empty
// page over each Postgres world: collector configured answers
// ready_zero_results, not configured answers not_configured, and a
// failing probe answers the library's own readiness_unavailable 200.
// Each leg compares the lane to the direct mount (and to the core
// forward) byte for byte.
func TestPackageRegistryVersionsParityEmptyPageReadiness(t *testing.T) {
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
			graph := newPackageRegistryVersionsGraph(packageRegistryVersionsCorpus())
			library, _ := packageRegistryVersionsLibrary(t, tc.world, graph)
			runPackageRegistryDualDifferentialOver(t, "package-registry-versions-empty-"+tc.name, packageRegistryVersionsEmpty, library)

			rec := servePackageRegistryIdentical(library, packageRegistryVersionsEmpty[0].target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("empty page = %d %q, want the handler 200", rec.Code, rec.Body.String())
			}
			packageRegistryAssertBody(t, "empty page", rec.Body.String(),
				`"count":0`, `"versions":[]`, `"readiness_state":"`+tc.state+`"`, `"collector_kind":"package_registry"`)
			if strings.Contains(rec.Body.String(), "package-registry-pg-forced-failure") {
				t.Errorf("empty page leaks backend text: %q", rec.Body.String())
			}
		})
	}
}

// TestPackageRegistryVersionsDispatchesEveryGraphStatement serves one
// page through a caller-held fake and pins that the one graph read the
// handler issues dispatches to the canned shape. An undispatched
// statement would 500 both parity legs; this pins that the corpus
// exercises real rows instead.
func TestPackageRegistryVersionsDispatchesEveryGraphStatement(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryVersionsGraph(packageRegistryVersionsCorpus())
	library, _ := packageRegistryVersionsLibrary(t, newPackageRegistryPGWorld(), graph)
	rec := servePackageRegistryIdentical(library, packageRegistryVersionsTarget+"?package_id=pkg:pypi/requests&limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("versions = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	stmts := graph.statements()
	if len(stmts) != 1 || !strings.Contains(stmts[0], packageRegistryVersionsRowsFragment) {
		t.Errorf("versions issued %d statements %q, want exactly the one version read", len(stmts), stmts)
	}
}

// TestPackageRegistryVersionsParityGraphErrors pins the failure
// shapes: the version read failing answers the handler's fixed 500
// with no backend text, and a graph deadline answers its shared
// verdict, byte-identical on both legs.
func TestPackageRegistryVersionsParityGraphErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-versions-forced-read-failure"
	for _, tc := range []struct {
		name   string
		err    error
		status int
		msg    string
	}{
		{"read", errors.New(marker), http.StatusInternalServerError, "package registry version query failed"},
		{"deadline", context.DeadlineExceeded, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			graph := newPackageRegistryVersionsGraph(packageRegistryVersionsCorpus())
			graph.fail = map[string]error{packageRegistryVersionsRowsFragment: tc.err}
			library, _ := packageRegistryVersionsLibrary(t, newPackageRegistryPGWorld(packageRegistryCollectorKind), graph)
			inputs := []packageRegistryParityInput{
				{"error", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=5", ""},
				{"error envelope", packageRegistryVersionsTarget + "?package_id=pkg:npm/left-pad&limit=5", EnvelopeMIME},
			}
			runPackageRegistryDualDifferentialOver(t, "package-registry-versions-"+tc.name, inputs, library)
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
