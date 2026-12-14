// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #251 vulnerability-hint pass-through (core #12729).
// The pinned library's packages list attaches, to every non-empty
// page, the active package_registry.vulnerability_hint facts of the
// page's packages: one Postgres read per page, deduplicated and capped
// at 50 per package with vulnerability_hints_truncated past it. These
// tests seed hints in the scripted Postgres world and pin that the
// local lane answers them byte-identical to the direct library mount
// and the core forward, that the hint read runs once per non-empty
// page and never on an empty one, and that a failing hint read answers
// the library's fixed 500 with no backend text.

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// packageRegistryPackagesHintCap is the library's per-package hint cap
// (packageRegistryVulnerabilityHintMaxPerPackage).
const packageRegistryPackagesHintCap = 50

// packageRegistryPackagesHints is the seeded hint world: left-pad has
// one OSV-backed and one registry-native hint; requests has one past
// the per-package cap, so its page reports truncation.
func packageRegistryPackagesHints() map[string][]packageRegistryPGHint {
	hint := func(factID, pkgID, advisoryID, source string) packageRegistryPGHint {
		return packageRegistryPGHint{
			FactID: factID, SchemaVersion: "1.0.0",
			Payload: fmt.Sprintf(`{"package_id":%q,"advisory_id":%q,"advisory_source":%q,"source_severity":"high","fixed_version":"1.3.0"}`, pkgID, advisoryID, source),
		}
	}
	requests := make([]packageRegistryPGHint, 0, packageRegistryPackagesHintCap+2)
	for i := range packageRegistryPackagesHintCap + 2 {
		requests = append(requests, hint(fmt.Sprintf("fact:req:%02d", i), "pkg:pypi/requests", fmt.Sprintf("PYSEC-%04d", i), "pypi"))
	}
	return map[string][]packageRegistryPGHint{
		"pkg:npm/left-pad": {
			hint("fact:lp:1", "pkg:npm/left-pad", "GHSA-lp-0001", "osv"),
			hint("fact:lp:2", "pkg:npm/left-pad", "NPM-0002", "npm"),
		},
		"pkg:pypi/requests": requests,
	}
}

// newPackageRegistryPackagesHintWorld is a configured-collector world
// seeded with packageRegistryPackagesHints.
func newPackageRegistryPackagesHintWorld() *packageRegistryPGWorld {
	return newPackageRegistryPGWorld(packageRegistryCollectorKind).withHints(packageRegistryPackagesHints())
}

// TestPackageRegistryPackagesHintsPassThrough pins that seeded hints
// reach the wire on the local lane exactly as the library and core
// answer them: classification, provenance authority, the cap, and the
// truncation flag.
func TestPackageRegistryPackagesHintsPassThrough(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
	world := newPackageRegistryPackagesHintWorld()
	library, _ := packageRegistryPackagesLibrary(t, world, graph)
	runPackageRegistryDualDifferentialOver(t, "package-registry-packages-hints", []packageRegistryParityInput{
		{"left-pad hints", packageRegistryPackagesTarget + "?package_id=pkg:npm/left-pad&limit=5", ""},
		{"left-pad hints envelope", packageRegistryPackagesTarget + "?package_id=pkg:npm/left-pad&limit=5", EnvelopeMIME},
		{"npm page hints", packageRegistryPackagesTarget + "?ecosystem=npm&limit=10", ""},
		{"truncated hints", packageRegistryPackagesTarget + "?ecosystem=pypi&limit=5", ""},
	}, library)

	rec := servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?package_id=pkg:npm/left-pad&limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("left-pad = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	packageRegistryAssertBody(t, "left-pad hints", rec.Body.String(),
		`"vulnerability_hints":[`,
		`"advisory_id":"GHSA-lp-0001"`, `"advisory_source":"osv"`, `"source_classification":"osv_backed_registry_hint"`, `"independent_of_osv":false`,
		`"advisory_id":"NPM-0002"`, `"source_classification":"registry_native_hint"`, `"independent_of_osv":true`,
		`"canonical_impact_authority":"vulnerability_intelligence"`, `"source_severity":"high"`, `"fixed_version":"1.3.0"`)
	if strings.Contains(rec.Body.String(), `"vulnerability_hints_truncated"`) {
		t.Errorf("left-pad body reports truncation under the cap: %q", rec.Body.String())
	}

	rec = servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?package_id=pkg:pypi/requests&limit=5", "")
	body := rec.Body.String()
	packageRegistryAssertBody(t, "requests hints", body, `"vulnerability_hints_truncated":true`, `"advisory_id":"PYSEC-0049"`)
	if got := strings.Count(body, `"advisory_id":`); got != packageRegistryPackagesHintCap {
		t.Errorf("requests hints = %d, want the %d cap", got, packageRegistryPackagesHintCap)
	}
	if strings.Contains(body, `"advisory_id":"PYSEC-0050"`) {
		t.Errorf("requests body carries a hint past the cap: %q", body)
	}

	rec = servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?package_id=pkg:pypi/flask&limit=5", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"vulnerability_hints"`) {
		t.Errorf("flask = %d %q, want a 200 with no vulnerability_hints key", rec.Code, rec.Body.String())
	}
}

// TestPackageRegistryPackagesHintReadsOncePerNonEmptyPage pins the
// statement shape of one serve: a non-empty page issues exactly one
// hint read carrying the page's package ids, and an empty page issues
// none (only the readiness probe).
func TestPackageRegistryPackagesHintReadsOncePerNonEmptyPage(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
	world := newPackageRegistryPackagesHintWorld()
	library, _ := packageRegistryPackagesLibrary(t, world, graph)
	if rec := servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?ecosystem=pypi&limit=5", ""); rec.Code != http.StatusOK {
		t.Fatalf("pypi = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	reads := world.hintReadIDs()
	if len(reads) != 1 || strings.Join(reads[0], ",") != "pkg:pypi/flask,pkg:pypi/requests" {
		t.Errorf("hint reads = %q, want one read of the page ids [pkg:pypi/flask pkg:pypi/requests]", reads)
	}
	if rec := servePackageRegistryIdentical(library, packageRegistryPackagesTarget+"?ecosystem=cargo&limit=5", ""); rec.Code != http.StatusOK {
		t.Fatalf("cargo = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if got := len(world.hintReadIDs()); got != 1 {
		t.Errorf("hint reads after an empty page = %d, want still 1: an empty page never reads hints", got)
	}
}

// TestPackageRegistryPackagesHintReadFailure pins that a failing hint
// read answers the library's fixed 500 on every leg, with no backend
// text, while the readiness probe stays untouched.
func TestPackageRegistryPackagesHintReadFailure(t *testing.T) {
	t.Parallel()
	const marker = "package-registry-hint-forced-read-failure"
	graph := newPackageRegistryPackagesGraph(packageRegistryPackagesCorpus(), packageRegistryPackagesVersions)
	world := newPackageRegistryPackagesHintWorld()
	world.extra = func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
		if strings.Contains(query, packageRegistryHintQueryFragment) {
			return nil, nil, true, errors.New(marker)
		}
		return nil, nil, false, nil
	}
	library, _ := packageRegistryPackagesLibrary(t, world, graph)
	inputs := []packageRegistryParityInput{
		{"hint failure", packageRegistryPackagesTarget + "?ecosystem=npm&limit=5", ""},
		{"hint failure envelope", packageRegistryPackagesTarget + "?ecosystem=npm&limit=5", EnvelopeMIME},
	}
	runPackageRegistryDualDifferentialOver(t, "package-registry-packages-hint-failure", inputs, library)
	rec := servePackageRegistryIdentical(library, inputs[0].target, "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "package registry package vulnerability hint query failed") {
		t.Errorf("hint failure = %d %q, want the fixed 500", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), marker) {
		t.Errorf("hint failure body leaks backend text: %q", rec.Body.String())
	}
	if probes := world.collectorProbes(); len(probes) != 0 {
		t.Errorf("readiness probes = %q, want none on a non-empty page", probes)
	}
}
