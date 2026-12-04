// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #252 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #252 section):
// GET /api/v0/package-registry/packages/count answers, flag ON, the
// bytes the pinned coreserve library mux answers when mounted directly
// over the same scripted graph, and, flag OFF, the bytes of the core
// forward. Both Accept shapes, every scope filter, the closed
// visibility enum 400, the empty-result and empty-corpus 200s, the
// graph-failure 500 and its deadline verdict, the trailing-slash twin
// and the v1 alias are compared whole: status, handler-set headers,
// and body.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const packageRegistryCountTarget = "/api/v0/package-registry/packages/count"

// packageRegistryCountInputs is the #252 corpus. The count handler
// reads only the five scope filters; limit, offset, and group_by are
// the inventory route's and must be ignored identically on both legs.
var packageRegistryCountInputs = []packageRegistryParityInput{
	{"default", packageRegistryCountTarget, ""},
	{"default envelope", packageRegistryCountTarget, EnvelopeMIME},
	{"ecosystem", packageRegistryCountTarget + "?ecosystem=npm", ""},
	{"ecosystem envelope", packageRegistryCountTarget + "?ecosystem=npm", EnvelopeMIME},
	{"ecosystem padded", packageRegistryCountTarget + "?ecosystem=%20npm%20", ""},
	{"registry", packageRegistryCountTarget + "?registry=pypi.org", ""},
	{"namespace", packageRegistryCountTarget + "?namespace=%40acme", ""},
	{"package manager", packageRegistryCountTarget + "?package_manager=pip", ""},
	{"visibility public", packageRegistryCountTarget + "?visibility=public", ""},
	{"visibility private", packageRegistryCountTarget + "?visibility=private", ""},
	{"visibility unknown", packageRegistryCountTarget + "?visibility=unknown", ""},
	{"combined scope", packageRegistryCountTarget + "?ecosystem=npm&registry=registry.npmjs.org&visibility=public", ""},
	{"no match", packageRegistryCountTarget + "?ecosystem=cargo", ""},
	{"no match envelope", packageRegistryCountTarget + "?ecosystem=cargo", EnvelopeMIME},
	{"contradicting scope", packageRegistryCountTarget + "?ecosystem=npm&registry=pypi.org", ""},
	{"bad visibility", packageRegistryCountTarget + "?visibility=banana", ""},
	{"bad visibility envelope", packageRegistryCountTarget + "?visibility=banana", EnvelopeMIME},
	{"bad visibility case", packageRegistryCountTarget + "?visibility=Public", ""},
	{"ignored inventory params", packageRegistryCountTarget + "?limit=5&offset=2&group_by=registry", ""},
	{"ignored bad limit", packageRegistryCountTarget + "?limit=banana", ""},
	{"trailing slash", packageRegistryCountTarget + "/", ""},
	{"trailing slash envelope", packageRegistryCountTarget + "/", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/packages/count", ""},
	{"v1 alias scoped", "/api/v1/package-registry/packages/count?ecosystem=pypi", ""},
	{"v1 trailing slash", "/api/v1/package-registry/packages/count/", ""},
	{"subtree probe", packageRegistryCountTarget + "/probe", ""},
}

// TestPackageRegistryCountParity pins the corpus over the seeded
// (:Package) world and proves the happy-path rows are real answers,
// not empty worlds compared equal.
func TestPackageRegistryCountParity(t *testing.T) {
	t.Parallel()
	fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
	runPackageRegistryDualDifferential(t, "package-registry-count", packageRegistryCountInputs, fake)

	library := packageRegistryLibraryOver(t, nil, fake)
	rec := servePackageRegistryIdentical(library, packageRegistryCountTarget, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("seeded count = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "seeded count", rec.Body.String(),
		`"total_packages":8`, `"by_ecosystem"`, `"npm":3`, `"unknown":1`, `"scope":{}`)
	rec = servePackageRegistryIdentical(library, packageRegistryCountTarget+"?ecosystem=npm&visibility=public", "")
	packageRegistryAssertBody(t, "scoped count", rec.Body.String(),
		`"total_packages":2`, `"scope":{"ecosystem":"npm","visibility":"public"}`)
	rec = servePackageRegistryIdentical(library, packageRegistryCountTarget+"?visibility=banana", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad visibility = %d %q, want 400", rec.Code, rec.Body.String())
	}
}

// TestPackageRegistryCountDispatchesEveryGraphStatement serves one
// count through a caller-held fake and pins that both graph reads the
// handler issues dispatch to a canned shape: the filtered total, then
// the per-ecosystem rollup. An undispatched statement would 500 both
// parity legs; this pins that the corpus exercises real rows instead.
func TestPackageRegistryCountDispatchesEveryGraphStatement(t *testing.T) {
	t.Parallel()
	fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
	rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake), packageRegistryCountTarget, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("count = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	stmts := fake.statements()
	if len(stmts) != 2 || !strings.Contains(stmts[0], "count(p) AS total") || !strings.Contains(stmts[1], "CASE WHEN p.ecosystem") {
		t.Errorf("count issued %d statements %q, want the total then the ecosystem rollup", len(stmts), stmts)
	}
}

// TestPackageRegistryCountParityEmptyCorpus pins the empty-result
// shape: a graph with no (:Package) answers the zero 200 identically.
func TestPackageRegistryCountParityEmptyCorpus(t *testing.T) {
	t.Parallel()
	fake := newPackageRegistryFakeGraph(nil)
	runPackageRegistryDualDifferential(t, "package-registry-count-empty", packageRegistryCountInputs[:6], fake)
	rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake), packageRegistryCountTarget, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty count = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "empty count", rec.Body.String(), `"total_packages":0`, `"by_ecosystem":{}`)
}

// TestPackageRegistryCountParityGraphErrors pins the failure shapes:
// either of the two reads failing answers the handler's fixed 500
// with no backend text, and a graph deadline answers its shared
// verdict, byte-identical on both legs.
func TestPackageRegistryCountParityGraphErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-count-forced-read-failure"
	for _, tc := range []struct {
		name     string
		fragment string
		err      error
		status   int
		msg      string
	}{
		{"total read", "count(p) AS total", errors.New(marker), http.StatusInternalServerError, "package registry package count query failed"},
		{"ecosystem rollup", "CASE WHEN p.ecosystem", errors.New(marker), http.StatusInternalServerError, "package registry package count query failed"},
		{"deadline", "count(p) AS total", context.DeadlineExceeded, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
			fake.fail = map[string]error{tc.fragment: tc.err}
			inputs := []packageRegistryParityInput{
				{"error", packageRegistryCountTarget, ""},
				{"error envelope", packageRegistryCountTarget, EnvelopeMIME},
				{"error scoped", packageRegistryCountTarget + "?ecosystem=npm", ""},
			}
			runPackageRegistryDualDifferential(t, "package-registry-count-"+tc.name, inputs, fake)
			rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake), packageRegistryCountTarget, "")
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
