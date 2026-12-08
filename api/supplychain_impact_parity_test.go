// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-IMPACT differential parity (eshu-hq/eshu-api#300,
// #301, #302, #303): dest flag-ON store-ready vs the pinned library
// mux standalone, and vs the flag-OFF forward from a core origin
// that IS that mux. Both muxes are DB nil here, so store legs answer
// the library's store-down shape identically on both sides; data
// parity over the least-privilege reader role — the found,
// no-evidence, and ambiguous explain shapes, the keyset second
// page, and the suppression-state filter outcomes over seeded
// findings — is the live proof in
// cmd/eshu-api/supplychain_impact_live_test.go. The matrix below is
// the pre-store and store-gate differential surface: every handler
// validation leg core judges before (or instead of) its store, so
// a dropped dest-side validation leg would answer a different
// status or body than the standalone library and the OFF forward.

import (
	"net/http"
	"testing"
)

// impactParityInputs is the outcome matrix (legs G-i through G-iv):
// findings filters, profiles, sorts, cursors, and bounds; the count
// mirror; every inventory dimension on both stores; and the explain
// bounded-scope legs. Limit, scope, profile, severity, priority,
// suppression, dimension, and bounded-scope validation all run
// ahead of the stores, so the 400 legs are real handler answers
// even with no database.
var impactParityInputs = []struct {
	name   string
	target string
	accept string
}{
	// #301 findings: scope filters.
	{"findings cve", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001", ""},
	{"findings envelope", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001", EnvelopeMIME},
	{"findings advisory", "/api/v0/supply-chain/impact/findings?limit=10&advisory_id=GHSA-aaaa-bbbb-cccc", ""},
	{"findings ghsa alias", "/api/v0/supply-chain/impact/findings?limit=10&ghsa_id=GHSA-aaaa-bbbb-cccc", ""},
	{"findings osv alias", "/api/v0/supply-chain/impact/findings?limit=10&osv_id=OSV-1", ""},
	{"findings package", "/api/v0/supply-chain/impact/findings?limit=10&package_id=npm:lodash", ""},
	{"findings repository", "/api/v0/supply-chain/impact/findings?limit=10&repository_id=repo:acme/widgets", ""},
	{"findings digest", "/api/v0/supply-chain/impact/findings?limit=10&subject_digest=sha256:a", ""},
	{"findings image ref", "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/app:1", ""},
	{"findings status", "/api/v0/supply-chain/impact/findings?limit=10&impact_status=affected_exact", ""},
	{"findings ecosystem", "/api/v0/supply-chain/impact/findings?limit=10&ecosystem=npm", ""},
	{"findings workload", "/api/v0/supply-chain/impact/findings?limit=10&workload_id=deploy/web", ""},
	{"findings service", "/api/v0/supply-chain/impact/findings?limit=10&service_id=svc:web", ""},
	{"findings environment", "/api/v0/supply-chain/impact/findings?limit=10&environment=prod", ""},
	{"findings only_eol", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&only_eol=true", ""},
	{"findings only_eol v1 envelope", "/api/v1/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&only_eol=true", EnvelopeMIME},
	{"findings combined scope", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&repository_id=repo:acme/widgets&ecosystem=npm", ""},
	// #301 findings: profiles.
	{"findings precise", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&profile=precise", ""},
	{"findings comprehensive", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&profile=comprehensive", ""},
	{"findings bad profile", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&profile=fuzzy", ""},
	// #301 findings: sorts and the keyset cursor.
	{"findings sort finding id", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&sort=finding_id", ""},
	{"findings sort priority alias", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&sort=priority", ""},
	{"findings sort score desc", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&sort=priority_score_desc", ""},
	{"findings sort score asc", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&sort=priority_score_asc", ""},
	{"findings bad sort", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&sort=cvss", ""},
	{"findings cursor", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&after_finding_id=reducer_supply_chain_impact_finding:abc", ""},
	// #301 findings: severity, priority, and score filters.
	{"findings severity", "/api/v0/supply-chain/impact/findings?limit=10&severity=high", ""},
	{"findings bad severity", "/api/v0/supply-chain/impact/findings?limit=10&severity=severe", ""},
	{"findings priority bucket", "/api/v0/supply-chain/impact/findings?limit=10&priority_bucket=critical", ""},
	{"findings bad priority bucket", "/api/v0/supply-chain/impact/findings?limit=10&priority_bucket=urgent", ""},
	{"findings min priority score", "/api/v0/supply-chain/impact/findings?limit=10&min_priority_score=50", ""},
	{"findings min priority zero no scope", "/api/v0/supply-chain/impact/findings?limit=10&min_priority_score=0", ""},
	{"findings min priority over bound", "/api/v0/supply-chain/impact/findings?limit=10&min_priority_score=101", ""},
	{"findings min priority negative", "/api/v0/supply-chain/impact/findings?limit=10&min_priority_score=-1", ""},
	{"findings min priority bad", "/api/v0/supply-chain/impact/findings?limit=10&min_priority_score=high", ""},
	// #12350 findings: KEV and reachability rank filters.
	{"findings kev true", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&kev=true", ""},
	{"findings kev false", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&kev=false", ""},
	{"findings kev bad", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&kev=maybe", ""},
	{"findings reachability reachable", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&reachability=reachable", ""},
	{"findings reachability unreachable", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&reachability=unreachable", ""},
	{"findings reachability unknown", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&reachability=unknown", ""},
	{"findings reachability bad", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&reachability=bogus", ""},
	// #301 findings: the suppression contract. Outcome filtering is
	// proven live; here the closed vocabulary and boolean legs are.
	{"findings suppression active", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&suppression_state=active", ""},
	{"findings suppression accepted risk", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&suppression_state=accepted_risk&include_suppressed=true", ""},
	{"findings suppression expired", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&suppression_state=expired&include_suppressed=false", ""},
	{"findings suppression bad", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&suppression_state=snoozed", ""},
	{"findings include suppressed bad", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&include_suppressed=maybe", ""},
	{"findings include suppressed yes", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&include_suppressed=yes", ""},
	// #301 findings: bounds, scope, and unsupported filters.
	{"findings missing limit", "/api/v0/supply-chain/impact/findings?cve_id=CVE-2024-0001", ""},
	{"findings limit zero", "/api/v0/supply-chain/impact/findings?limit=0&cve_id=CVE-2024-0001", ""},
	{"findings limit negative", "/api/v0/supply-chain/impact/findings?limit=-1&cve_id=CVE-2024-0001", ""},
	{"findings limit at bound", "/api/v0/supply-chain/impact/findings?limit=200&cve_id=CVE-2024-0001", ""},
	{"findings limit over bound", "/api/v0/supply-chain/impact/findings?limit=201&cve_id=CVE-2024-0001", ""},
	{"findings limit bad", "/api/v0/supply-chain/impact/findings?limit=abc&cve_id=CVE-2024-0001", ""},
	{"findings no scope", "/api/v0/supply-chain/impact/findings?limit=10", ""},
	{"findings unsupported language", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&language=go", ""},
	{"findings unsupported status", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&status=open", ""},
	{"findings trailing slash", "/api/v0/supply-chain/impact/findings/?limit=10&cve_id=CVE-2024-0001", ""},
	{"findings v1 alias", "/api/v1/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001", ""},
	{"findings v1 envelope", "/api/v1/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001", EnvelopeMIME},
	// #302 count: the aggregate mirror of the findings filters.
	{"count plain", "/api/v0/supply-chain/impact/findings/count", ""},
	{"count envelope", "/api/v0/supply-chain/impact/findings/count", EnvelopeMIME},
	{"count cve", "/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001", ""},
	{"count repository", "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets", ""},
	{"count image ref", "/api/v0/supply-chain/impact/findings/count?image_ref=ghcr.io/acme/app:1", ""},
	{"count comprehensive", "/api/v0/supply-chain/impact/findings/count?profile=comprehensive", ""},
	{"count bad profile", "/api/v0/supply-chain/impact/findings/count?profile=fuzzy", ""},
	{"count bad severity", "/api/v0/supply-chain/impact/findings/count?severity=severe", ""},
	{"count bad priority bucket", "/api/v0/supply-chain/impact/findings/count?priority_bucket=urgent", ""},
	{"count min priority over bound", "/api/v0/supply-chain/impact/findings/count?min_priority_score=101", ""},
	{"count kev true", "/api/v0/supply-chain/impact/findings/count?kev=true", ""},
	{"count kev bad", "/api/v0/supply-chain/impact/findings/count?kev=yes", ""},
	{"count reachability reachable", "/api/v0/supply-chain/impact/findings/count?reachability=reachable", ""},
	{"count reachability bad", "/api/v0/supply-chain/impact/findings/count?reachability=maybe", ""},
	{"count suppression", "/api/v0/supply-chain/impact/findings/count?suppression_state=accepted_risk&include_suppressed=true", ""},
	{"count suppression bad", "/api/v0/supply-chain/impact/findings/count?suppression_state=snoozed", ""},
	{"count include suppressed bad", "/api/v0/supply-chain/impact/findings/count?include_suppressed=1", ""},
	{"count unsupported", "/api/v0/supply-chain/impact/findings/count?language=go", ""},
	{"count trailing slash", "/api/v0/supply-chain/impact/findings/count/", ""},
	{"count v1 alias", "/api/v1/supply-chain/impact/findings/count?cve_id=CVE-2024-0001", ""},
	// #303 inventory: the five aggregate dimensions, the three
	// grouped dimensions on their own store port, and bounds.
	{"inventory default", "/api/v0/supply-chain/impact/inventory", ""},
	{"inventory envelope", "/api/v0/supply-chain/impact/inventory", EnvelopeMIME},
	{"inventory by status", "/api/v0/supply-chain/impact/inventory?group_by=impact_status", ""},
	{"inventory by priority", "/api/v0/supply-chain/impact/inventory?group_by=priority_bucket", ""},
	{"inventory by severity", "/api/v0/supply-chain/impact/inventory?group_by=severity", ""},
	{"inventory by repository", "/api/v0/supply-chain/impact/inventory?group_by=repository_id", ""},
	{"inventory by ecosystem", "/api/v0/supply-chain/impact/inventory?group_by=ecosystem", ""},
	{"inventory grouped service", "/api/v0/supply-chain/impact/inventory?group_by=service_id", ""},
	{"inventory grouped workload", "/api/v0/supply-chain/impact/inventory?group_by=workload_id", ""},
	{"inventory grouped environment", "/api/v0/supply-chain/impact/inventory?group_by=environment", ""},
	{"inventory grouped envelope", "/api/v0/supply-chain/impact/inventory?group_by=service_id", EnvelopeMIME},
	{"inventory bad group", "/api/v0/supply-chain/impact/inventory?group_by=cve_id", ""},
	{"inventory bad group case", "/api/v0/supply-chain/impact/inventory?group_by=Service_ID", ""},
	{"inventory scoped cve", "/api/v0/supply-chain/impact/inventory?group_by=severity&cve_id=CVE-2024-0001", ""},
	{"inventory grouped scoped", "/api/v0/supply-chain/impact/inventory?group_by=service_id&repository_id=repo:acme/widgets", ""},
	{"inventory suppression", "/api/v0/supply-chain/impact/inventory?group_by=severity&suppression_state=ignored&include_suppressed=true", ""},
	{"inventory grouped suppression bad", "/api/v0/supply-chain/impact/inventory?group_by=workload_id&suppression_state=snoozed", ""},
	{"inventory kev true", "/api/v0/supply-chain/impact/inventory?group_by=severity&kev=true", ""},
	{"inventory reachability unknown", "/api/v0/supply-chain/impact/inventory?group_by=severity&reachability=unknown", ""},
	{"inventory grouped kev rejected", "/api/v0/supply-chain/impact/inventory?group_by=service_id&kev=true", ""},
	{"inventory grouped reachability rejected", "/api/v0/supply-chain/impact/inventory?group_by=workload_id&reachability=reachable", ""},
	{"inventory bad profile aggregate", "/api/v0/supply-chain/impact/inventory?group_by=severity&profile=fuzzy", ""},
	{"inventory bad profile grouped", "/api/v0/supply-chain/impact/inventory?group_by=environment&profile=fuzzy", ""},
	{"inventory unsupported", "/api/v0/supply-chain/impact/inventory?language=go", ""},
	{"inventory grouped unsupported", "/api/v0/supply-chain/impact/inventory?group_by=service_id&language=go", ""},
	{"inventory limit at bound", "/api/v0/supply-chain/impact/inventory?limit=500", ""},
	{"inventory limit over bound", "/api/v0/supply-chain/impact/inventory?limit=501", ""},
	{"inventory grouped limit over bound", "/api/v0/supply-chain/impact/inventory?group_by=service_id&limit=501", ""},
	{"inventory limit zero", "/api/v0/supply-chain/impact/inventory?limit=0", ""},
	{"inventory limit bad", "/api/v0/supply-chain/impact/inventory?limit=abc", ""},
	{"inventory offset at bound", "/api/v0/supply-chain/impact/inventory?offset=10000", ""},
	{"inventory offset over bound", "/api/v0/supply-chain/impact/inventory?offset=10001", ""},
	{"inventory offset negative", "/api/v0/supply-chain/impact/inventory?offset=-1", ""},
	{"inventory offset bad", "/api/v0/supply-chain/impact/inventory?offset=x", ""},
	{"inventory paged", "/api/v0/supply-chain/impact/inventory?group_by=repository_id&limit=5&offset=5", ""},
	{"inventory grouped paged", "/api/v0/supply-chain/impact/inventory?group_by=workload_id&limit=5&offset=5", ""},
	{"inventory trailing slash", "/api/v0/supply-chain/impact/inventory/?group_by=severity", ""},
	{"inventory v1 alias", "/api/v1/supply-chain/impact/inventory?group_by=severity", ""},
	{"inventory v1 grouped", "/api/v1/supply-chain/impact/inventory?group_by=environment", ""},
	// #300 explain: bounded-scope acceptance and rejection. Found,
	// no-evidence, and ambiguous answers need a database and are
	// differentially proven live; here the scope 400s and the
	// store-down shape on accepted scopes are pinned.
	{"explain finding id", "/api/v0/supply-chain/impact/explain?finding_id=reducer_supply_chain_impact_finding:abc", ""},
	{"explain envelope", "/api/v0/supply-chain/impact/explain?finding_id=reducer_supply_chain_impact_finding:abc", EnvelopeMIME},
	{"explain cve package", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash", ""},
	{"explain cve repository", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&repository_id=repo:acme/widgets", ""},
	{"explain advisory package", "/api/v0/supply-chain/impact/explain?advisory_id=GHSA-aaaa-bbbb-cccc&package_id=npm:lodash", ""},
	{"explain cve digest", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&subject_digest=sha256:a", ""},
	{"explain cve image", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&image_ref=ghcr.io/acme/app:1", ""},
	{"explain cve workload", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&workload_id=deploy/web", ""},
	{"explain cve service", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&service_id=svc:web", ""},
	{"explain no scope", "/api/v0/supply-chain/impact/explain", ""},
	{"explain cve only", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001", ""},
	{"explain advisory only", "/api/v0/supply-chain/impact/explain?advisory_id=GHSA-aaaa-bbbb-cccc", ""},
	{"explain package only", "/api/v0/supply-chain/impact/explain?package_id=npm:lodash", ""},
	{"explain repository only", "/api/v0/supply-chain/impact/explain?repository_id=repo:acme/widgets", ""},
	{"explain digest only", "/api/v0/supply-chain/impact/explain?subject_digest=sha256:a", ""},
	{"explain workload only", "/api/v0/supply-chain/impact/explain?workload_id=deploy/web", ""},
	{"explain unsupported ecosystem", "/api/v0/supply-chain/impact/explain?finding_id=f1&ecosystem=npm", ""},
	{"explain unsupported severity", "/api/v0/supply-chain/impact/explain?finding_id=f1&severity=high", ""},
	{"explain trailing slash", "/api/v0/supply-chain/impact/explain/?finding_id=f1", ""},
	{"explain v1 alias", "/api/v1/supply-chain/impact/explain?finding_id=f1", ""},
}

// TestSupplyChainImpactParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux.
func TestSupplyChainImpactParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := advisoryServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range impactParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestSupplyChainImpactParityVsCoreForward proves the flag flip is
// byte-neutral against today's core-served behavior.
func TestSupplyChainImpactParityVsCoreForward(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithSupplyChainLibrary(library).WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range impactParityInputs {
		srv.WithSupplyChainCompute(false)
		off := serveScannerIdentical(handler, in.target, in.accept)
		if off.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
		}
		assertBackendUnavailable(t, off)
		want := serveScannerIdentical(standalone, in.target, in.accept)
		srv.WithSupplyChainCompute(true)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}

// TestSupplyChainImpactOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not parallel: it
// swaps http.DefaultTransport.
func TestSupplyChainImpactOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := advisoryServer(t, library, true, nil)
	for _, in := range impactParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
