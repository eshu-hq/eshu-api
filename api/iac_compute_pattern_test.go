// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// IaC pattern pin: the findings selector hooks in at iacWriteThrough on
// the pattern the router matched (r.Pattern), not at the router. This
// pins every IaC pattern the router registers (iacNativeRoutes and
// iacResourcesRoutes, each with its slash twin) to its terminal through
// the full production handler, so a renamed route or path constant
// cannot silently fall back to the forward with the flag on, and the
// flag off forwards every one of them.

import (
	"net/http"
	"strings"
	"testing"
)

// TestIaCEveryRegisteredPatternReachesItsTerminal serves one request per
// registered pattern and slash twin, across flag combinations, and pins
// who answered: with both flags ON, all six registered patterns reach
// the library (the slash twins included: the library 404s them, census
// "trailing slash"); with both OFF, every pattern reaches core and
// never the library; and each flag (IaC vs IaCDead) switches only its
// own routes.
func TestIaCEveryRegisteredPatternReachesItsTerminal(t *testing.T) {
	t.Parallel()

	routes := append(append([]string(nil), iacNativeRoutes...), iacResourcesRoutes...)
	if len(routes) != 6 {
		t.Fatalf("router registers %d IaC routes, want the census six: re-pin this test", len(routes))
	}
	for _, tc := range []struct {
		name  string
		flags FindingsFlags
		want  int
	}{
		{"both on", FindingsFlags{IaC: true, IaCDead: true}, 6},
		{"iac only", FindingsFlags{IaC: true}, 5},
		{"dead only", FindingsFlags{IaCDead: true}, 1},
		{"both off", FindingsFlags{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			flipped := 0
			for _, route := range routes {
				method, path, _ := strings.Cut(route, " ")
				for _, target := range []string{path, path + "/", path + "/extra"} {
					library := &countingLibrary{body: `{"local":true}`}
					srv, handler, core := iacServer(t, library, true, true)
					srv.WithFindingsFlags(tc.flags)
					body := ""
					if method == http.MethodPost {
						body = `{}`
					}
					rec := serveIaC(handler, iacRequest{route, method, target, body}, "", nil)
					wantLocal := (route == iacDeadRoute && tc.flags.IaCDead) || (route != iacDeadRoute && tc.flags.IaC)
					gotLocal := library.callCount() == 1 && core.hits == 0
					gotLocal503 := rec.Code == http.StatusServiceUnavailable && library.callCount() == 0 && core.hits == 0
					switch {
					case wantLocal && !gotLocal:
						t.Errorf("%s %s: library %d core %d (%d), want the local terminal", method, target, library.callCount(), core.hits, rec.Code)
					case !wantLocal && !gotLocal503:
						t.Errorf("%s %s: library %d core %d (%d), want fail-closed 503 without core or library", method, target, library.callCount(), core.hits, rec.Code)
					}
					if wantLocal && gotLocal && target == path {
						flipped++
					}
				}
			}
			if flipped != tc.want {
				t.Errorf("flipped patterns = %d, want %d", flipped, tc.want)
			}
		})
	}
}

// TestIaCSlashTwinsAnswerTheLibrary404 pins the census trailing-slash
// row through the real library: ON, each flipped route's slash twin and
// subtree spelling answer the library's 404 locally.
func TestIaCSlashTwinsAnswerTheLibrary404(t *testing.T) {
	t.Parallel()

	srv, handler, core := iacServer(t, iacSeededMux(t, iacSeed(), &iacGraphFake{}), true, true)
	srv.WithFindingsFlags(FindingsFlags{IaC: true, IaCDead: true})
	allReqs := append(iacValidRequests(), iacRequest{"dead", http.MethodPost, iacRoutePath(iacDeadRoute), `{"repo_ids":["repository:r1"]}`})
	for _, in := range allReqs {
		path, _, _ := strings.Cut(in.target, "?")
		for _, target := range []string{path + "/", path + "/extra"} {
			rec := serveIaC(handler, iacRequest{in.name, in.method, target, in.body}, "", nil)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d %q, want the library 404", in.method, target, rec.Code, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
