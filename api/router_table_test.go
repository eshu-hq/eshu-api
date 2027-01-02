// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// routeTableGolden pins the registered route table: for every pattern
// the router is meant to carry, the pattern that ServeMux resolves for
// the exact path, its trailing-slash twin, and a subtree probe. Moving a
// registration between files must leave this file byte-identical; a
// dropped, duplicated-away or re-scoped mount changes a resolved
// pattern (or reaches the "/api/" relay) and fails the test.
// The golden pins resolved patterns only, not which handler serves a
// pattern or which gate chain wraps it; handler and gate behavior stay
// with each family's own tests.
// Regenerate deliberately with UPDATE_ROUTE_TABLE=1.
//
// Each auth wave (G2..G7) owns its own probe table, returned by
// authG<N>RouteTable in api/auth_g<N>_wave.go, and its own golden
// fragment testdata/route_table_auth_g<N>.golden, so parallel wave PRs
// never edit this test or the shared golden. A nil table (wave not
// landed) is exempt from the empty-table check and needs no fragment.
const routeTableGolden = "testdata/route_table.golden"

// authWaveRouteTables lists every auth wave's probe hook in wave order.
// A wave PR changes only its own authG<N>RouteTable body and fragment.
func authWaveRouteTables() []authWaveTable {
	return []authWaveTable{
		{"g2", authG2RouteTable()},
		{"g3", authG3RouteTable()},
		{"g4", authG4RouteTable()},
		{"g5a", authG5aRouteTable()},
		{"g5b", authG5bRouteTable()},
		{"g6", authG6RouteTable()},
		{"g6a", authG6aRouteTable()},
		{"g6b", authG6bRouteTable()},
		{"g6c", authG6cRouteTable()},
		{"g6d", authG6dRouteTable()},
		{"g7", authG7RouteTable()},
		{"g7a", authG7aRouteTable()},
		{"g7b", authG7bRouteTable()},
	}
}

// authWaveTable pairs a wave name with its probe table (nil until the
// wave lands).
type authWaveTable struct {
	name  string
	table any
}

// authWaveGolden is the golden fragment path a wave owns.
func authWaveGolden(name string) string {
	return "testdata/route_table_auth_" + name + ".golden"
}

var routeTableWildcard = regexp.MustCompile(`\{[^}]*\}`)

// routeTableInlineLiterals are the patterns routes() and the register
// helpers spell inline or hold in single constants rather than in a
// table.
var routeTableInlineLiterals = []string{
	"GET /health",
	"GET /healthz",
	"GET /readyz",
	"GET /metrics",
	"/api/",
	"GET /api/v0/auth/sign-in-policy",
	"GET /api/v0/auth/providers",
	"GET /api/v0/auth/admin/sign-in-policy",
	"GET /api/v0/zz-unregistered",
	suppressionRoute,
	signInPolicyRoute,
	retirementRoute,
	scopeRetirementRoute,
	scopeRetirementStatusRoute,
	nvdBaselineTripCloseRoute,
	terminalFailureRoute,
	retireUnclaimedRoute,
	setupStateRoute,
	adminTuningReportRoute,
	adminWorkItemsRoute,
	adminDeadLettersRoute,
	adminDecisionsRoute,
	adminInputInvalidFactsRoute,
	adminPoisonedLinksRoute,
	adminReplayEventsRoute,
	adminReindexProgressRoute,
}

// routeTableTables are every route table that feeds routes(): string
// tables hold "METHOD /path" patterns, struct tables carry Method and
// Path fields.
func routeTableTables() []any {
	return []any{
		iacNativeRoutes, iacResourcesRoutes, adminIdentityRoutes,
		setupMutationRoutes, setupAuthenticatedRoutes, providerConfigRoutes, d7Routes,
		d8GatedRoutes, d8PublicRoutes, d9Routes, d9GitHubRoutes,
		d9SAMLRoutes, recoveryRoutes, adminSignInPolicyReadWave,
		leafbWave, d3Wave, d3TrioWave, d4Wave, storyWave, packetWave,
		compareWave, codeGraphWave, codeGraphHostedWave, deadCodeWave, codeDivergenceWave,
		relationshipWave, codeScanWave, codeInvestigationWave,
		codeSecretsWave, codeCypherWave, codeLanguageWave, codeFlowWave,
		codeSearchWave, entityWave, impactWave, driftWave, w8bNarrowWave,
		compextWave, g2Wave, rulePacksWave, d6Wave, w8aWave, freshnessWave, contentWave,
		contentSearchWave, v0911ReadRoutes, v0912ReadRoutes, v0913ReadRoutes, v0914ReadRoutes,
		v0914KubernetesReadRoutes, v0918ObservabilityReadRoutes, v0918IncidentReadRoutes,
		v0919ReadRoutes, v0920Wave3CloudRoutes, v0920Wave3SecurityRoutes,
		v0920WorkingContextRoutes, v0920EcosystemDependencyGraphRoutes,
		v0920SupplyChainReadModelRoutes, v0920CICDReadModelRoutes,
		v0922Goal5VaultRoutes, v0922Goal5DocumentationRoutes, v0922Goal5WorkItemRoutes,
		v0922ReplatformingPostureRoutes, v0922SecurityPostureRoutes,
		v0922SecurityTriageRoutes,
		v0924ReadRoutes,
	}
}

// routeTablePatterns flattens the shared tables and inline literals into
// a sorted, de-duplicated pattern list.
func routeTablePatterns(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	for _, lit := range routeTableInlineLiterals {
		seen[lit] = true
	}
	collectTablePatterns(t, seen, routeTableTables())
	return sortedKeys(seen)
}

// collectTablePatterns adds every pattern in the tables to seen. A nil
// table is exempt (a wave that has not landed); any other table must be
// a non-empty slice.
func collectTablePatterns(t *testing.T, seen map[string]bool, tables []any) {
	t.Helper()
	for i, table := range tables {
		if table == nil {
			continue
		}
		v := reflect.ValueOf(table)
		if v.Kind() != reflect.Slice || v.Len() == 0 {
			t.Fatalf("route table #%d (%T) is not a non-empty slice", i, table)
		}
		for j := 0; j < v.Len(); j++ {
			e := v.Index(j)
			if e.Kind() == reflect.String {
				seen[e.String()] = true
				continue
			}
			method, path := e.FieldByName("Method"), e.FieldByName("Path")
			if !method.IsValid() || !path.IsValid() {
				t.Fatalf("route table #%d (%T) entry has no Method/Path", i, table)
			}
			seen[method.String()+" "+path.String()] = true
		}
	}
}

// routeTableSnapshot renders the shared-table golden content.
func routeTableSnapshot(t *testing.T) string {
	t.Helper()
	return snapshotPatterns(t, routeTablePatterns(t))
}

// snapshotPatterns renders one line per probe: the request method and
// path, then the pattern the production mux resolves for it.
func snapshotPatterns(t *testing.T, patterns []string) string {
	t.Helper()
	mux := NewServer("k").routes()
	lines := map[string]bool{}
	for _, pattern := range patterns {
		method, path := http.MethodGet, pattern
		if before, after, ok := strings.Cut(pattern, " "); ok {
			method, path = before, after
		}
		path = routeTableWildcard.ReplaceAllString(path, "p")
		for _, probe := range []string{path, path + "/", path + "/probe"} {
			req := httptest.NewRequest(method, probe, nil)
			_, resolved := mux.Handler(req)
			if resolved == "" {
				resolved = "(none)"
			}
			lines[fmt.Sprintf("%s %s => %s", method, probe, resolved)] = true
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(sortedKeys(lines), "\n") + "\n"
}

// TestRouteTableGolden fails when any registered pattern resolves
// differently from the committed golden.
func TestRouteTableGolden(t *testing.T) {
	got := routeTableSnapshot(t)
	if os.Getenv("UPDATE_ROUTE_TABLE") == "1" {
		if err := os.WriteFile(routeTableGolden, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(routeTableGolden)
	if err != nil {
		t.Fatalf("read golden (regenerate with UPDATE_ROUTE_TABLE=1): %v", err)
	}
	if got != string(want) {
		t.Errorf("route table drifted from %s; first differing line: %s",
			routeTableGolden, firstRouteTableDiff(got, string(want)))
	}
}

// TestAuthWaveRouteTableGoldens pins each landed auth wave's resolved
// patterns in its own fragment. A nil table must have an absent or
// empty fragment, so a wave that unlands cannot leave stale pins.
func TestAuthWaveRouteTableGoldens(t *testing.T) {
	for _, w := range authWaveRouteTables() {
		w := w
		t.Run(w.name, func(t *testing.T) {
			path := authWaveGolden(w.name)
			if w.table == nil {
				if data, err := os.ReadFile(path); err == nil && len(data) != 0 {
					t.Fatalf("%s is non-empty but wave %s has a nil route table", path, w.name)
				}
				return
			}
			seen := map[string]bool{}
			collectTablePatterns(t, seen, []any{w.table})
			got := snapshotPatterns(t, sortedKeys(seen))
			if os.Getenv("UPDATE_ROUTE_TABLE") == "1" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (regenerate with UPDATE_ROUTE_TABLE=1): %v", err)
			}
			if got != string(want) {
				t.Errorf("wave %s route table drifted from %s; first differing line: %s",
					w.name, path, firstRouteTableDiff(got, string(want)))
			}
		})
	}
}

// TestCollectTablePatternsNilExempt pins the nil exemption and that a
// non-nil empty table still fails the empty-table check.
func TestCollectTablePatternsNilExempt(t *testing.T) {
	seen := map[string]bool{}
	collectTablePatterns(t, seen, []any{nil, []string{"GET /x"}})
	if len(seen) != 1 || !seen["GET /x"] {
		t.Fatalf("seen = %v, want only GET /x", seen)
	}
}

// firstRouteTableDiff names the first line where the two snapshots
// differ so a failure points at the moved mount.
func firstRouteTableDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return fmt.Sprintf("line %d: got %q, want %q", i+1, gl, wl)
		}
	}
	return "none"
}
