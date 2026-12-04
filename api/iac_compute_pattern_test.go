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
// registered pattern and slash twin, flag ON and OFF, and pins who
// answered: ON, the five flipped patterns reach the library (the slash
// twins included: the library 404s them, census "trailing slash") and
// dead reaches core; OFF, every pattern reaches core and never the
// library.
func TestIaCEveryRegisteredPatternReachesItsTerminal(t *testing.T) {
	t.Parallel()

	routes := append(append([]string(nil), iacNativeRoutes...), iacResourcesRoutes...)
	if len(routes) != 6 {
		t.Fatalf("router registers %d IaC routes, want the census six: re-pin this test", len(routes))
	}
	flipped := 0
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		for _, target := range []string{path, path + "/", path + "/extra"} {
			for _, on := range []bool{true, false} {
				library := &countingLibrary{body: `{"local":true}`}
				srv, handler, core, _ := iacServer(t, library, true, true)
				if !on {
					srv.WithFindingsFlags(FindingsFlags{})
				}
				body := ""
				if method == http.MethodPost {
					body = `{}`
				}
				rec := serveIaC(handler, iacRequest{route, method, target, body}, "", nil)
				wantLocal := on && route != iacDeadRoute
				gotLocal := library.callCount() == 1 && core.hits == 0
				gotCore := library.callCount() == 0 && core.hits == 1
				switch {
				case wantLocal && !gotLocal:
					t.Errorf("ON %s %s: library %d core %d (%d), want the local terminal", method, target, library.callCount(), core.hits, rec.Code)
				case !wantLocal && !gotCore:
					t.Errorf("on=%v %s %s: library %d core %d (%d), want the forward", on, method, target, library.callCount(), core.hits, rec.Code)
				}
				if wantLocal && gotLocal && target == path {
					flipped++
				}
			}
		}
	}
	if flipped != 5 {
		t.Errorf("flipped patterns = %d, want 5 (every IaC route but dead)", flipped)
	}
}

// TestIaCSlashTwinsAnswerTheLibrary404 pins the census trailing-slash
// row through the real library: ON, each flipped route's slash twin and
// subtree spelling answer the library's 404 locally.
func TestIaCSlashTwinsAnswerTheLibrary404(t *testing.T) {
	t.Parallel()

	_, handler, core, _ := iacServer(t, iacSeededMux(t, iacSeed(), &iacGraphFake{}), true, true)
	for _, in := range iacValidRequests() {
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
