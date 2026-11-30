// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Auth-G6/G7 L1-prep (eshu-hq/eshu-api#593, G6/G7 ruling sections 1 and
// 9): two behavior-neutral seams, authG6Seam and authG7Seam, at every
// registration site the twenty-two G6 and G7 routes ride. The six class
// route sets are empty here; the six L1 leaves fill them in their own wave
// files.

// authG6G7Class is one privilege class: its route table, its seam's
// library field on s, and its setter.
type authG6G7Class struct {
	name   string
	seam   string // "G6" or "G7"
	routes func() []string
	set    *map[string]bool
	attach func(*Server, http.Handler) *Server
}

// authG6G7Classes lists the six classes in ruling order.
func authG6G7Classes() []authG6G7Class {
	return []authG6G7Class{
		{"G6a", "G6", AuthG6aRoutes, &authG6aRouteSet, (*Server).WithAuthG6aLibrary},
		{"G6b", "G6", AuthG6bRoutes, &authG6bRouteSet, (*Server).WithAuthG6bLibrary},
		{"G6c", "G6", AuthG6cRoutes, &authG6cRouteSet, (*Server).WithAuthG6cLibrary},
		{"G6d", "G6", AuthG6dRoutes, &authG6dRouteSet, (*Server).WithAuthG6dLibrary},
		{"G7a", "G7", AuthG7aRoutes, &authG7aRouteSet, (*Server).WithAuthG7aLibrary},
		{"G7b", "G7", AuthG7bRoutes, &authG7bRouteSet, (*Server).WithAuthG7bLibrary},
	}
}

// authG6G7TwentyTwo is the ruling's route list (section 1), each pattern
// checked against its issue title.
var authG6G7TwentyTwo = []struct {
	issue int
	class string
	route string
}{
	{357, "G6a", adminIdentityRevokeInvitationRoute},
	{346, "G6a", adminIdentityGrantRoleRoute},
	{347, "G6a", adminIdentityRevokeRoleRoute},
	{339, "G6a", adminIdentityCreateMappingRoute},
	{167, "G6a", adminIdentityDeleteMappingRoute},
	{316, "G6a", signInPolicyRoute},
	{340, "G6b", providerConfigCreateRoute},
	{341, "G6b", providerConfigUpdateRoute},
	{344, "G6b", providerConfigRevertRoute},
	{342, "G6b", providerConfigDisableRoute},
	{177, "G6c", "GET /api/v0/auth/admin/provider-configs"},
	{178, "G6c", "GET /api/v0/auth/admin/provider-configs/{provider_config_id}"},
	{179, "G6c", "GET /api/v0/auth/admin/provider-configs/{provider_config_id}/revisions"},
	{343, "G6d", providerConfigEnableRoute},
	{345, "G6d", providerConfigTestConnectionRoute},
	{193, "G7a", d9SAMLMetadata},
	{192, "G7a", d9SAMLLogin},
	{365, "G7a", d9SAMLACS},
	{189, "G7b", d9OIDCLogin},
	{188, "G7b", d9OIDCCallback},
	{185, "G7b", d9GitHubLogin},
	{184, "G7b", d9GitHubCallback},
}

// leafbGatedPatterns are the patterns the Leaf B wave-gated loop
// (api/router.go) registers.
func leafbGatedPatterns() []string {
	var out []string
	for _, entry := range leafbWave {
		if entry.Serve == leafbServeGated {
			out = append(out, entry.Method+" "+entry.Path)
		}
	}
	return out
}

// authG6G7SeamSite is one registration site that calls a G6 or G7 seam.
type authG6G7SeamSite struct {
	seam  string // "G6" or "G7"
	table []string
	slash bool // the site registers the slash twin on the seamed handler
}

// authG6G7SeamSites are the route tables whose registration calls
// authG6Seam or authG7Seam.
func authG6G7SeamSites() map[string]authG6G7SeamSite {
	return map[string]authG6G7SeamSite{
		"adminIdentityRoutes":  {"G6", adminIdentityRoutes, true},
		"providerConfigRoutes": {"G6", providerConfigRoutes, true},
		"signInPolicyRoute":    {"G6", []string{signInPolicyRoute}, true},
		"leafbGatedPatterns":   {"G6", leafbGatedPatterns(), true},
		"d9Routes":             {"G7", d9Routes, false},
		"d9GitHubRoutes":       {"G7", d9GitHubRoutes, false},
		"d9SAMLRoutes":         {"G7", d9SAMLRoutes, false},
	}
}

// inAuthG6G7Wave reports whether route is in any G6 or G7 route set.
func inAuthG6G7Wave(route string) bool {
	for _, c := range authG6G7Classes() {
		if (*c.set)[route] {
			return true
		}
	}
	return false
}

// TestAuthG6G7NoRouteInTwoWaves pins that no pattern is served by two auth
// waves: the G2, G3, G4, G5a, G5b, and the six G6 and G7 class sets are
// disjoint, and each set holds exactly its table.
func TestAuthG6G7NoRouteInTwoWaves(t *testing.T) {
	waves := []struct {
		name   string
		routes []string
	}{
		{"G2", authG2Routes},
		{"G3", authG3Routes},
		{"G4", authG4Routes},
		{"G5a", AuthG5aRoutes()},
		{"G5b", AuthG5bRoutes()},
	}
	for _, c := range authG6G7Classes() {
		waves = append(waves, struct {
			name   string
			routes []string
		}{c.name, c.routes()})
		if len(*c.set) != len(c.routes()) {
			t.Errorf("%s route set holds %d routes, want the %d of its table", c.name, len(*c.set), len(c.routes()))
		}
	}
	owner := map[string]string{}
	total := 0
	for _, wave := range waves {
		total += len(wave.routes)
		for _, r := range wave.routes {
			if prev, dup := owner[r]; dup {
				t.Errorf("route %q is in both %s and %s", r, prev, wave.name)
			}
			owner[r] = wave.name
		}
	}
	if len(owner) != total {
		t.Fatalf("waves own %d distinct routes, want %d", len(owner), total)
	}
}

// TestAuthG6G7RoutesCoverTheTwentyTwo pins the seam's reach for the
// ruling's twenty-two routes. Each route is an entry of exactly one seamed
// registration table, and that table calls its class's seam (G6 or G7).
// Seeding each route alone into its class set then proves its registration
// really reaches that class library (removing the seam call from any site
// turns this red). Every route an L1 leaf has put in a class set must be
// one of the twenty-two and of that class; while the sets are empty that
// check is vacuous.
//
// It is sequential on purpose: it swaps the package route sets.
func TestAuthG6G7RoutesCoverTheTwentyTwo(t *testing.T) {
	if len(authG6G7TwentyTwo) != 22 {
		t.Fatalf("route list holds %d routes, want 22", len(authG6G7TwentyTwo))
	}
	classes := map[string]authG6G7Class{}
	for _, c := range authG6G7Classes() {
		classes[c.name] = c
	}
	classOf := map[string]string{}
	for _, want := range authG6G7TwentyTwo {
		if prev, dup := classOf[want.route]; dup {
			t.Fatalf("#%d %q listed twice (%s, %s)", want.issue, want.route, prev, want.class)
		}
		classOf[want.route] = want.class
		var sites []string
		for name, site := range authG6G7SeamSites() {
			for _, route := range site.table {
				if route == want.route {
					sites = append(sites, name)
					if site.seam != classes[want.class].seam {
						t.Errorf("#%d %q (%s) registers at %s, which calls the %s seam", want.issue, want.route, want.class, name, site.seam)
					}
				}
			}
		}
		if len(sites) != 1 {
			t.Errorf("#%d %q registers at seamed sites %v, want exactly one", want.issue, want.route, sites)
		}
	}
	for _, c := range authG6G7Classes() {
		for _, route := range c.routes() {
			if classOf[route] != c.name {
				t.Errorf("%s route set holds %q, which the ruling puts in %q", c.name, route, classOf[route])
			}
		}
	}

	for _, want := range authG6G7TwentyTwo {
		seedAuthG6G7Sets(t, map[string]string{want.route: want.class})
		core := newCountingCore(t)
		libs := map[string]*laneLibrary{}
		srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true)
		for _, c := range authG6G7Classes() {
			libs[c.name] = &laneLibrary{}
			c.attach(srv, libs[c.name])
		}
		method, path, _ := strings.Cut(want.route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		rec := g5Serve(srv.Handler(""), method, path, func(*http.Request) {})
		if served := libs[want.class].served(); rec.Code != http.StatusAccepted || len(served) != 1 {
			t.Errorf("#%d %s %s = %d (%s library served %v), want the %s library through its seam",
				want.issue, method, path, rec.Code, want.class, served, want.class)
		}
		if n := core.calls.Load(); n != 0 {
			t.Errorf("#%d %s %s: core calls = %d, want 0", want.issue, method, path, n)
		}
	}
}

// seedAuthG6G7Sets replaces the six class sets with the given route ->
// class seed for the rest of the test and restores them on cleanup.
func seedAuthG6G7Sets(t *testing.T, seed map[string]string) {
	t.Helper()
	for _, c := range authG6G7Classes() {
		prev, set := *c.set, c.set
		t.Cleanup(func() { *set = prev })
		next := map[string]bool{}
		for route, class := range seed {
			if class == c.name {
				next[route] = true
			}
		}
		*c.set = next
	}
}

// TestAuthG6G7RoutesReturnCopies pins that the exported lists cannot be
// used to edit the seams' sets.
func TestAuthG6G7RoutesReturnCopies(t *testing.T) {
	for _, c := range authG6G7Classes() {
		got := c.routes()
		if len(got) == 0 {
			continue
		}
		got[0] = "POST /mutated"
		if c.routes()[0] == "POST /mutated" {
			t.Errorf("Auth%sRoutes() shares its backing array with the seam's table", c.name)
		}
	}
}

// TestAuthG6cReadsTakeTheReadLane pins the one lane exception in the G6
// seam: the G6c provider-config reads are served through the read lane
// (serveAuthLibraryLocal), every other G6 class through the write lane.
func TestAuthG6cReadsTakeTheReadLane(t *testing.T) {
	for _, want := range authG6G7TwentyTwo {
		if !strings.HasPrefix(want.class, "G6") {
			continue
		}
		seedAuthG6G7Sets(t, map[string]string{want.route: want.class})
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true)
		libs := map[string]*laneLibrary{}
		for _, c := range authG6G7Classes() {
			libs[c.name] = &laneLibrary{}
			c.attach(srv, libs[c.name])
		}
		method, path, _ := strings.Cut(want.route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g5Serve(srv.Handler(""), method, path, func(*http.Request) {})
		lanes := libs[want.class].lanes()
		if len(lanes) != 1 {
			t.Fatalf("#%d %s %s: library served %d requests, want 1", want.issue, method, path, len(lanes))
		}
		if wantWrite := want.class != "G6c"; lanes[0] != wantWrite {
			t.Errorf("#%d %s %s (%s): write lane = %v, want %v", want.issue, method, path, want.class, lanes[0], wantWrite)
		}
	}
}
