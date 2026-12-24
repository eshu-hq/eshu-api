// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #253 differential parity (epic #69, census
// docs/decisions/package-registry-census.md, #253 section):
// GET /api/v0/package-registry/packages/inventory answers, flag ON,
// the bytes the pinned coreserve library mux answers when mounted
// directly over the same scripted graph, and, flag OFF, the bytes of
// the core forward. Both Accept shapes, every group_by dimension, the
// limit/offset page window (truncation, next_offset, bounds), the five
// scope filters, every 400 shape, the empty-result and empty-corpus
// 200s, graph failures and a graph deadline, the trailing-slash twin
// and the v1 alias are compared whole: status, handler-set headers,
// and body. The scripted graph is the shared helper's bucket arm
// (package_registry_leaf_helpers_test.go), which already emulates
// the grouped read, its ORDER BY, SKIP and LIMIT; no extra hook is
// needed.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

const packageRegistryInventoryTarget = "/api/v0/package-registry/packages/inventory"

// packageRegistryInventoryInputs is the #253 corpus. The inventory
// handler has no cursor: offset is the continuation token and
// next_offset its issuer, so the page window rows below are the cursor
// coverage. Unknown parameters (count's none, a stray cursor) must be
// ignored identically on both legs.
var packageRegistryInventoryInputs = []packageRegistryParityInput{
	{"default", packageRegistryInventoryTarget, ""},
	{"default envelope", packageRegistryInventoryTarget, EnvelopeMIME},
	{"group ecosystem", packageRegistryInventoryTarget + "?group_by=ecosystem", ""},
	{"group registry", packageRegistryInventoryTarget + "?group_by=registry", ""},
	{"group registry envelope", packageRegistryInventoryTarget + "?group_by=registry", EnvelopeMIME},
	{"group namespace", packageRegistryInventoryTarget + "?group_by=namespace", ""},
	{"group package manager", packageRegistryInventoryTarget + "?group_by=package_manager", ""},
	{"group visibility", packageRegistryInventoryTarget + "?group_by=visibility", ""},
	{"group empty defaults", packageRegistryInventoryTarget + "?group_by=", ""},
	{"group padded", packageRegistryInventoryTarget + "?group_by=%20registry%20", ""},
	{"limit truncates", packageRegistryInventoryTarget + "?limit=2", ""},
	{"limit truncates envelope", packageRegistryInventoryTarget + "?limit=2", EnvelopeMIME},
	{"second page", packageRegistryInventoryTarget + "?limit=2&offset=2", ""},
	{"last page", packageRegistryInventoryTarget + "?limit=2&offset=4", ""},
	{"limit one offset one", packageRegistryInventoryTarget + "?limit=1&offset=1&group_by=registry", ""},
	{"limit exact fit", packageRegistryInventoryTarget + "?limit=5", ""},
	{"offset past end", packageRegistryInventoryTarget + "?offset=50", ""},
	{"offset at max", packageRegistryInventoryTarget + "?offset=10000", ""},
	{"limit at max", packageRegistryInventoryTarget + "?limit=500", ""},
	{"limit one at max offset", packageRegistryInventoryTarget + "?limit=1&offset=10000", ""},
	{"ecosystem filter", packageRegistryInventoryTarget + "?ecosystem=npm&group_by=registry", ""},
	{"registry filter", packageRegistryInventoryTarget + "?registry=pypi.org&group_by=visibility", ""},
	{"namespace filter", packageRegistryInventoryTarget + "?namespace=%40acme&group_by=ecosystem", ""},
	{"package manager filter", packageRegistryInventoryTarget + "?package_manager=pip", ""},
	{"visibility public", packageRegistryInventoryTarget + "?visibility=public&group_by=ecosystem", ""},
	{"visibility private", packageRegistryInventoryTarget + "?visibility=private", ""},
	{"visibility unknown", packageRegistryInventoryTarget + "?visibility=unknown&group_by=namespace", ""},
	{"combined scope", packageRegistryInventoryTarget + "?ecosystem=npm&registry=registry.npmjs.org&visibility=public&limit=1", ""},
	{"no match", packageRegistryInventoryTarget + "?ecosystem=cargo", ""},
	{"no match envelope", packageRegistryInventoryTarget + "?ecosystem=cargo", EnvelopeMIME},
	{"contradicting scope", packageRegistryInventoryTarget + "?ecosystem=npm&registry=pypi.org", ""},
	{"unknown params ignored", packageRegistryInventoryTarget + "?cursor=abc&page=3&sort=name", ""},
	{"bad group", packageRegistryInventoryTarget + "?group_by=banana", ""},
	{"bad group envelope", packageRegistryInventoryTarget + "?group_by=banana", EnvelopeMIME},
	{"bad group case", packageRegistryInventoryTarget + "?group_by=Registry", ""},
	{"bad visibility", packageRegistryInventoryTarget + "?visibility=banana", ""},
	{"bad visibility envelope", packageRegistryInventoryTarget + "?visibility=banana", EnvelopeMIME},
	{"bad visibility case", packageRegistryInventoryTarget + "?visibility=Public", ""},
	{"bad limit text", packageRegistryInventoryTarget + "?limit=banana", ""},
	{"bad limit zero", packageRegistryInventoryTarget + "?limit=0", ""},
	{"bad limit negative", packageRegistryInventoryTarget + "?limit=-1", ""},
	{"limit over max", packageRegistryInventoryTarget + "?limit=501", ""},
	{"bad offset text", packageRegistryInventoryTarget + "?offset=banana", ""},
	{"bad offset negative", packageRegistryInventoryTarget + "?offset=-1", ""},
	{"offset over max", packageRegistryInventoryTarget + "?offset=10001", ""},
	{"trailing slash", packageRegistryInventoryTarget + "/", ""},
	{"trailing slash envelope", packageRegistryInventoryTarget + "/", EnvelopeMIME},
	{"v1 alias", "/api/v1/package-registry/packages/inventory", ""},
	{"v1 alias grouped", "/api/v1/package-registry/packages/inventory?group_by=registry&limit=2", ""},
	{"v1 trailing slash", "/api/v1/package-registry/packages/inventory/", ""},
}

// TestPackageRegistryInventoryParity pins the corpus over the seeded
// (:Package) world and proves the happy-path rows are real answers,
// not empty worlds compared equal.
func TestPackageRegistryInventoryParity(t *testing.T) {
	t.Parallel()
	fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
	runPackageRegistryDualDifferential(t, "package-registry-inventory", packageRegistryInventoryInputs, fake)

	library := packageRegistryLibraryOver(t, nil, fake)
	rec := servePackageRegistryIdentical(library, packageRegistryInventoryTarget, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("seeded inventory = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "seeded inventory", rec.Body.String(),
		`"group_by":"ecosystem"`, `"dimension":"ecosystem","value":"npm","count":3`,
		`"value":"unknown","count":1`, `"count":5`, `"truncated":false`, `"next_offset":null`, `"scope":{}`)
	rec = servePackageRegistryIdentical(library, packageRegistryInventoryTarget+"?group_by=registry&limit=2", "")
	packageRegistryAssertBody(t, "truncated page", rec.Body.String(),
		`"group_by":"registry"`, `"truncated":true`, `"next_offset":2`, `"limit":2`, `"count":2`)
	rec = servePackageRegistryIdentical(library, packageRegistryInventoryTarget+"?ecosystem=npm&visibility=public", "")
	packageRegistryAssertBody(t, "scoped inventory", rec.Body.String(),
		`"scope":{"ecosystem":"npm","visibility":"public"}`, `"value":"npm","count":2`)
	for target, msg := range map[string]string{
		"?group_by=banana": "group_by must be one of",
		"?visibility=nope": "visibility must be one of",
		"?limit=0":         "limit must be a positive integer",
		"?limit=501":       "limit exceeds maximum",
		"?offset=-1":       "offset must be a non-negative integer",
		"?offset=10001":    "offset exceeds maximum",
	} {
		rec = servePackageRegistryIdentical(library, packageRegistryInventoryTarget+target, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), msg) {
			t.Errorf("%s = %d %q, want the 400 %q", target, rec.Code, rec.Body.String(), msg)
		}
	}
}

// TestPackageRegistryInventoryDispatchesEveryGraphStatement serves
// one page through a caller-held fake and pins the single grouped read
// the handler issues, with the page window it asks for (limit+1, so
// the truncation probe) and the group expression for the dimension. An
// undispatched statement would 500 both parity legs; this pins that
// the corpus exercises real rows instead.
func TestPackageRegistryInventoryDispatchesEveryGraphStatement(t *testing.T) {
	t.Parallel()
	fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
	rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake),
		packageRegistryInventoryTarget+"?group_by=registry&limit=2&offset=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("inventory = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	stmts := fake.statements()
	if len(stmts) != 1 || !strings.Contains(stmts[0], "CASE WHEN p.registry") || !strings.Contains(stmts[0], "SKIP $offset") {
		t.Errorf("inventory issued %d statements %q, want one grouped registry read", len(stmts), stmts)
	}
}

// TestPackageRegistryInventoryValidationNeverReadsGraph pins the
// handler's early exits: every 400 answers before a graph read, so a
// rejected request costs no store round trip on either leg.
func TestPackageRegistryInventoryValidationNeverReadsGraph(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"?group_by=banana", "?limit=0", "?limit=501", "?offset=-1", "?offset=10001", "?visibility=banana"} {
		fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
		rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake), packageRegistryInventoryTarget+query, "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %q, want 400", query, rec.Code, rec.Body.String())
		}
		if got := fake.statements(); len(got) != 0 {
			t.Errorf("%s: %d graph statements %q, want none before the 400", query, len(got), got)
		}
	}
}

// TestPackageRegistryInventoryParityEmptyCorpus pins the empty-result
// shape: a graph with no (:Package) answers the zero-bucket 200
// identically for the default, group_by, and limit-2 rows (the
// inputs[:12] slice), and the default page over it is not truncated.
func TestPackageRegistryInventoryParityEmptyCorpus(t *testing.T) {
	t.Parallel()
	fake := newPackageRegistryFakeGraph(nil)
	runPackageRegistryDualDifferential(t, "package-registry-inventory-empty", packageRegistryInventoryInputs[:12], fake)
	rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake), packageRegistryInventoryTarget, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty inventory = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "empty inventory", rec.Body.String(),
		`"buckets":[]`, `"count":0`, `"truncated":false`, `"next_offset":null`)
}

// TestPackageRegistryInventoryParityGraphErrors pins the failure
// shapes: the grouped read failing answers the handler's fixed 500
// with no backend text, and the graph deadline (504) and graph
// unavailable (retryable 503) verdicts answer their shared shapes,
// byte-identical on both legs.
func TestPackageRegistryInventoryParityGraphErrors(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-inventory-forced-read-failure"
	for _, tc := range []struct {
		name   string
		err    error
		status int
		msg    string
	}{
		{"grouped read", errors.New(marker), http.StatusInternalServerError, "package registry package inventory query failed"},
		{"deadline", context.DeadlineExceeded, http.StatusGatewayTimeout, "graph query exceeded its deadline"},
		{"unavailable", apilibadmin.ErrGraphUnavailable, http.StatusServiceUnavailable, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := newPackageRegistryFakeGraph(packageRegistrySeedPackages())
			fake.fail = map[string]error{"bucket_count": tc.err}
			inputs := []packageRegistryParityInput{
				{"error", packageRegistryInventoryTarget, ""},
				{"error envelope", packageRegistryInventoryTarget, EnvelopeMIME},
				{"error grouped", packageRegistryInventoryTarget + "?group_by=registry&limit=2&offset=1", ""},
				{"error scoped", packageRegistryInventoryTarget + "?ecosystem=npm", ""},
			}
			runPackageRegistryDualDifferential(t, "package-registry-inventory-"+tc.name, inputs, fake)
			rec := servePackageRegistryIdentical(packageRegistryLibraryOver(t, nil, fake), packageRegistryInventoryTarget, "")
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.msg) {
				t.Errorf("%s = %d %q, want the %d containing %q", tc.name, rec.Code, rec.Body.String(), tc.status, tc.msg)
			}
			if tc.status == http.StatusServiceUnavailable && rec.Header().Get("Retry-After") == "" {
				t.Errorf("%s: retryable 503 lacks Retry-After", tc.name)
			}
			if strings.Contains(rec.Body.String(), marker) {
				t.Errorf("%s body leaks backend text: %q", tc.name, rec.Body.String())
			}
		})
	}
}
