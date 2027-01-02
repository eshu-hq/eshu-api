// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"sort"
	"strings"
	"testing"
)

// Own-scope spec proof (closes eshu-hq/eshu-api#65, part of
// eshu-hq/eshu#9669). The edge serves its own mounted scope at
// GET /api/v0/openapi.json from the same fragments that mount the
// routes, so the document cannot drift from the router: every
// natively mounted API operation has its spec entry, and every spec
// operation maps to a natively mounted route — modulo the six
// non-API mounts below, which have no spec entry by design.
//
// The mounted set is rebuilt here from the exact tables and route
// constants the router registers (leafbWave, d3Wave, d3TrioWave, the
// adminTuningReportRoute singleton,
// d4Wave, d6Wave, compareWave, codeFlowWave, codeGraphWave,
// deadCodeWave, codeDivergenceWave, relationshipWave, codeScanWave,
// codeInvestigationWave, codeSecretsWave, codeCypherWave,
// codeLanguageWave, codeSearchWave, w8aWave, driftWave, w8bNarrowWave,
// entityWave, impactWave, storyWave, packetWave, g2Wave, compextWave,
// iacNativeRoutes, iacResourcesRoutes, the per-family route lists, the
// mux-level probes), never from a second frozen copy: a lane change
// moves the router tables and this proof together. The spec side is
// read through the real route as a keyed caller, for both a configured
// and an unconfigured core origin, since the document serves with no
// core fetch.
//
// Six mounted spellings stay out of the document by design (the
// four mux-level non-API mounts (/health, /healthz, /readyz, /metrics)
// and the two compiled doc-UI shells (/api/v0/docs, /api/v0/redoc)): probes
// and doc browsers are not API operations and never gain path keys.
// The D13 row-7 full-surface lane closed every disclosed API absence,
// so the document covers the full CUTOVER route surface: every mounted
// API operation has its served spec entry.
//
// Only explicitly
// mounted routes are in scope: catch-all riders (the unmounted core
// remainder — e.g. unmounted methods such as PATCH
// /api/v0/code/bundles — still cross the generic proxy) stay out
// with the unbounded proxy itself. A newly
// mounted route fails here until its lane ports the fragment or
// discloses the absence; a newly served operation fails here until
// its lane mounts the route.

// specScopeAbsent pins the mounted spellings with no served spec
// entry. Only the by-design non-API mounts remain: a newly absent API
// spelling fails the count pin until it lands here with its
// disclosure; a newly present one fails here until the owning lane
// removes it.
var specScopeAbsent = map[string]string{
	"GET /health":       "mux-health probe with a dest-owned shape, never an OpenAPI path (contracts/leafb-native-now.md)",
	"GET /healthz":      "standard spelling of the mux-health probe, an exact alias of GET /health, never an OpenAPI path (issue #943)",
	"GET /readyz":       "liveness probe, public and unchanged (docs/skeleton.md)",
	"GET /metrics":      "Prometheus exposition, public like the probes (docs/reference/telemetry.md)",
	"GET /api/v0/docs":  "compiled doc-UI shell, never an OpenAPI path (contracts/leafb-native-now.md)",
	"GET /api/v0/redoc": "compiled doc-UI shell, never an OpenAPI path (contracts/leafb-native-now.md)",
}

// specScopeMounted rebuilds every explicitly mounted Method+Path the
// router registers, trailing-slash twins normalized away (each twin
// rides its exact spelling's handler for the same never-split
// reason). The generic /api/ fallback catch-all is unbounded and
// stays out: every bounded registration is listed.
func specScopeMounted() []string {
	mounted := map[string]bool{}
	add := func(pattern string) {
		mounted[strings.TrimSuffix(pattern, "/")] = true
	}
	add("GET /health")
	add("GET /healthz")
	add("GET /readyz")
	add("GET /metrics")
	add(suppressionRoute)
	add(signInPolicyRoute)
	add(retirementRoute)
	add(scopeRetirementRoute)
	add(scopeRetirementStatusRoute)
	add(nvdBaselineTripCloseRoute)
	add(terminalFailureRoute)
	add(retireUnclaimedRoute)
	for _, route := range adminIdentityRoutes {
		add(route)
	}
	add(setupStateRoute)
	for _, route := range setupMutationRoutes {
		add(route)
	}
	for _, route := range setupAuthenticatedRoutes {
		add(route)
	}
	for _, route := range providerConfigRoutes {
		add(route)
	}
	for _, route := range recoveryRoutes {
		add(route)
	}
	for _, route := range d7Routes {
		add(route)
	}
	for _, route := range d8GatedRoutes {
		add(route)
	}
	for _, route := range d8PublicRoutes {
		add(route)
	}
	for _, route := range d9Routes {
		add(route)
	}
	for _, route := range d9GitHubRoutes {
		add(route)
	}
	for _, route := range d9SAMLRoutes {
		add(route)
	}
	for _, entry := range leafbWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range d3Wave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range d3TrioWave {
		add(entry.Method + " " + entry.Path)
	}
	// The promoted tuning-report singleton registers on its own anchor
	// ahead of the D3 loops (never-split twin normalized away by add).
	add(adminTuningReportRoute)
	// The promoted work-items query singleton registers on its own
	// anchor ahead of the D3 loops (likewise normalized).
	add(adminWorkItemsRoute)
	// The promoted dead-letters query singleton registers on its own
	// anchor ahead of the D3 loops (likewise normalized).
	add(adminDeadLettersRoute)
	// The promoted decisions query singleton registers on its own
	// anchor ahead of the D3 loops (likewise normalized).
	add(adminDecisionsRoute)
	// The promoted input-invalid-facts query singleton registers on
	// its own anchor ahead of the D3 loops (likewise normalized).
	add(adminInputInvalidFactsRoute)
	// The promoted poisoned-links query singleton registers on its
	// own anchor ahead of the D3 loops (likewise normalized).
	add(adminPoisonedLinksRoute)
	// The promoted replay-events query singleton registers on its
	// own anchor ahead of the D3 loops (likewise normalized).
	add(adminReplayEventsRoute)
	// The promoted reindex-progress singleton registers on its own
	// anchor ahead of the D3 loops (likewise normalized).
	add(adminReindexProgressRoute)
	for _, entry := range d4Wave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range d6Wave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range freshnessWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range contentWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range contentSearchWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range compareWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeFlowWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeGraphWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeGraphHostedWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range deadCodeWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeDivergenceWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range relationshipWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeScanWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeInvestigationWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeSecretsWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeCypherWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeLanguageWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range codeSearchWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range w8aWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range driftWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range w8bNarrowWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range entityWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range impactWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range storyWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range packetWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range g2Wave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range rulePacksWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range compextWave {
		add(entry.Method + " " + entry.Path)
	}
	for _, route := range iacNativeRoutes {
		add(route)
	}
	for _, route := range iacResourcesRoutes {
		add(route)
	}
	for _, entry := range v0911ReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0912ReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0913ReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0914ReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0914KubernetesReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0918ObservabilityReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0918IncidentReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0919ReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0920Wave3CloudRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0920Wave3SecurityRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0920WorkingContextRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0920EcosystemDependencyGraphRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0920SupplyChainReadModelRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0920CICDReadModelRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0922Goal5VaultRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0922Goal5DocumentationRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0922Goal5WorkItemRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0922ReplatformingPostureRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0922SecurityPostureRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0922SecurityTriageRoutes {
		add(entry.Method + " " + entry.Path)
	}
	for _, entry := range v0924ReadRoutes {
		add(entry.Method + " " + entry.Path)
	}
	out := make([]string, 0, len(mounted))
	for key := range mounted {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// specScopeServed reads the served openapi.json exactly as a keyed
// caller would and returns its Method+Path operation set. Only real
// HTTP method entries count; path-item metadata never does.
func specScopeServed(t *testing.T, origin string) map[string]bool {
	t.Helper()

	paths := d5ServedPaths(t, origin)
	served := map[string]bool{}
	for path, raw := range paths {
		item, _ := raw.(map[string]any)
		for method := range item {
			switch method {
			case "get", "post", "patch", "delete", "put", "head", "options":
				served[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	return served
}

// TestSpecScope_Frozen pins the scope surface both sides enumerate:
// the mounted native count, the disclosed-absence count, and —
// implicitly, via the bijection below — the served operation count.
// A lane change (route mounted, renamed, or removed; absence
// disclosed or lifted) moves these pins with the owning lane.
//
// Arithmetic: the 269 previously mounted operations plus the lanes
// this proof now enumerates (7 G2 reads + 2 Wave-1b
// component-extension reads + 6 W3 IaC reads + 6 v0.9.11 parity
// routes + 2 v0.9.12 parity routes + 1 v0.9.13 parity route + 7
// v0.9.14 parity routes: 4 security + 3 live Kubernetes + 7 v0.9.18
// observability/incident fleet routes + 1 v0.9.19 ownership resolve
// route + 7 v0.9.20 Wave 3 security/SSM routes + 1 v0.9.20 Wave 2-B
// working-context route + 1 v0.9.20 Wave 2-D ecosystem dependency-graph
// route + 5 v0.9.20 migration 497 read-model routes: 3 supply-chain and
// 2 CI/CD + 2 v0.9.22 routes: the setup/complete seal and the
// repositories by-language count + 4 v0.9.22 Goal 5 routes: Vault
// inventory, documentation search, work-items list and detail + 4
// v0.9.22 posture routes at eshu/go 527a1f832f68: replatforming posture
// and rogue resources, security groups and remediation resources + 2
// v0.9.22 security triage routes at eshu/go 41a6b4128aeb: findings
// coverage and CloudTrail activity + 3 v0.9.24 cloud read routes at
// eshu/go 2d6bff996b37 (resource-types, resource relationships,
// security-group rules) + 2 v0.9.24 scope-retirements routes (POST and
// status GET) + 1 v0.9.26 NVD baseline trip close route (POST) + 1
// Cloudflare edge posture route (eshu-hq/eshu-api#929)) = 341
// mounted (341 native + 0 explicit relay holds), plus the 2 hosted
// codegraph routes and the GET /healthz health-probe alias
// (eshu-hq/eshu-api#943) = 344 mounted;
// the by-design exclusion count is 6 (the four mux-level non-API
// mounts plus the two doc-UI shells), so the served operation count
// reconciles at 338 (344 - 6): the full CUTOVER + v0.9.11 + v0.9.12 +
// v0.9.13 + v0.9.14 + v0.9.18 + v0.9.19 + v0.9.20 Wave 3 + Wave 2-B +
// Wave 2-D +
// read-model + v0.9.22 + Goal 5 + posture + security triage +
// v0.9.24 + v0.9.26 + #929 surface.
func TestSpecScope_Frozen(t *testing.T) {
	t.Parallel()

	if got := len(specScopeMounted()); got != 347 {
		t.Fatalf("mounted operations = %d, want 347 (+ 3 rule-pack routes list, detail, diff): move the scope with the owning lane", got)
	}
	if got := len(specScopeAbsent); got != 6 {
		t.Fatalf("non-API exclusions = %d, want 6 (health, healthz, readyz, metrics, docs, redoc): each exclusion needs its by-design rationale", got)
	}
}

// TestSpecScope_MountedHasSpec pins the forward wiring: every mounted
// API operation (285 native + 0 explicit relay holds) has its served
// spec entry, for both a configured and an unconfigured core origin.
// Only the by-design non-API exclusions stay out.
func TestSpecScope_MountedHasSpec(t *testing.T) {
	t.Parallel()

	for _, origin := range []string{"http://core.invalid", ""} {
		served := specScopeServed(t, origin)
		for _, key := range specScopeMounted() {
			if _, absent := specScopeAbsent[key]; absent {
				continue
			}
			if !served[key] {
				t.Errorf("origin %q: mounted %s has no served spec entry: port the fragment or disclose the absence", origin, key)
			}
		}
	}
}

// TestSpecScope_SpecHasMount pins the reverse wiring: every served
// spec operation maps to a mounted route (native or explicit relay
// leg), for both a configured and an unconfigured core origin. The
// document can never promise what the edge does not mount.
func TestSpecScope_SpecHasMount(t *testing.T) {
	t.Parallel()

	mounted := map[string]bool{}
	for _, key := range specScopeMounted() {
		mounted[key] = true
	}
	for _, origin := range []string{"http://core.invalid", ""} {
		served := specScopeServed(t, origin)
		if got, want := len(served), len(mounted)-len(specScopeAbsent); got != want {
			t.Errorf("origin %q: served operations = %d, want %d (mounted minus by-design exclusions)", origin, got, want)
		}
		for key := range served {
			if !mounted[key] {
				t.Errorf("origin %q: served %s maps to no mounted route: mount it or revert the fragment", origin, key)
			}
		}
		for key := range specScopeAbsent {
			if served[key] {
				t.Errorf("origin %q: served operations gained excluded non-API %s: it has no spec entry by design", origin, key)
			}
		}
	}
}

// TestSpecScope_AbsentMatchesMounted pins that every by-design
// exclusion matches a mounted spelling: no stale exclusions survive
// their lane.
func TestSpecScope_AbsentMatchesMounted(t *testing.T) {
	t.Parallel()

	mounted := map[string]bool{}
	for _, key := range specScopeMounted() {
		mounted[key] = true
	}
	for key := range specScopeAbsent {
		if !mounted[key] {
			t.Errorf("excluded %s matches no mounted route: drop it with the owning lane", key)
		}
	}
}
