// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// TestLeafBWaveTerminalDefaultsToCoreForward pins the Leaf B terminal
// seam: /api/v0/capabilities returns serveCapabilitiesRouted,
// /api/v0/service/report/compose returns serveServiceReportComposeRouted,
// and /api/v0/ask returns serveAskRouted (all whose default-OFF paths
// call serveLeafBTerminated), Wave 2 compute routes return their
// per-request waveComputeSwitch wrapper (whose default-OFF path calls
// serveLeafBTerminated), and every other leafbWave entry and any
// unlisted path return serveLeafBTerminated until a family leaf claims
// its route.
func TestLeafBWaveTerminalDefaultsToCoreForward(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	wantDefault := reflect.ValueOf(srv.serveLeafBTerminated).Pointer()
	wantCap := reflect.ValueOf(srv.serveCapabilitiesRouted).Pointer()
	wantServiceReport := reflect.ValueOf(srv.serveServiceReportComposeRouted).Pointer()
	wantServiceIntel := reflect.ValueOf(srv.serveServiceIntelligenceReportRouted).Pointer()
	wantAsk := reflect.ValueOf(srv.serveAskRouted).Pointer()

	seen := map[string]bool{}
	for _, entry := range leafbWave {
		got := srv.leafbWaveTerminal(entry)
		if got == nil {
			t.Fatalf("%s %s: leafbWaveTerminal returned nil", entry.Method, entry.Path)
		}
		gotPtr := reflect.ValueOf(got).Pointer()
		_, isWaveCompute := waveComputeRouteIndex(entry.Method, entry.Path)
		switch {
		case entry.Path == capabilitiesPath:
			if gotPtr != wantCap {
				t.Errorf("%s %s: leafbWaveTerminal did not return serveCapabilitiesRouted", entry.Method, entry.Path)
			}
		case entry.Path == serviceReportComposePath:
			if gotPtr != wantServiceReport {
				t.Errorf("%s %s: leafbWaveTerminal did not return serveServiceReportComposeRouted", entry.Method, entry.Path)
			}
		case entry.Path == serviceIntelligenceReportPath:
			if gotPtr != wantServiceIntel {
				t.Errorf("%s %s: leafbWaveTerminal did not return serveServiceIntelligenceReportRouted", entry.Method, entry.Path)
			}
		case entry.Path == askPath:
			if gotPtr != wantAsk {
				t.Errorf("%s %s: leafbWaveTerminal did not return serveAskRouted", entry.Method, entry.Path)
			}
		case isWaveCompute:
			if gotPtr == wantDefault || gotPtr == wantCap || gotPtr == wantServiceReport || gotPtr == wantServiceIntel || gotPtr == wantAsk {
				t.Errorf("%s %s: leafbWaveTerminal did not return a waveComputeSwitch handler", entry.Method, entry.Path)
			}
		default:
			if gotPtr != wantDefault {
				t.Errorf("%s %s: leafbWaveTerminal did not return serveLeafBTerminated", entry.Method, entry.Path)
			}
		}
		if entry.Serve == leafbServeGated {
			seen[entry.Path] = true
		}
	}
	for _, required := range []string{"/api/v0/capabilities", "/api/v0/ask"} {
		if !seen[required] {
			t.Errorf("expected %s among gated leafbWave entries", required)
		}
	}

	unknown := srv.leafbWaveTerminal(leafbRoute{
		Method: http.MethodGet,
		Path:   "/api/v0/leafb/unknown",
		Serve:  leafbServeGated,
	})
	if unknown == nil {
		t.Fatal("unknown leafbRoute: leafbWaveTerminal returned nil")
	}
	if reflect.ValueOf(unknown).Pointer() != wantDefault {
		t.Error("unknown leafbRoute: leafbWaveTerminal did not default to serveLeafBTerminated")
	}
}

// TestLeafBWaveTerminalPreservesCoreForward exercises the handler
// returned by leafbWaveTerminal for every gated leafbWave entry,
// verifying exact core-forward bytes, upstream hit, and native-lane
// telemetry.
func TestLeafBWaveTerminalPreservesCoreForward(t *testing.T) {
	t.Parallel()

	const body = `{"data":{"ok":true},"error":null,"truth":null}`
	checked := map[string]bool{}

	for _, entry := range leafbWave {
		if entry.Serve != leafbServeGated {
			continue
		}
		checked[entry.Path] = true
		t.Run(entry.Method+" "+entry.Path, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{
				status: http.StatusOK,
				body:   body,
				header: http.Header{"X-Upstream": []string{"leafb-core"}},
			}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel)

			key := entry.Method + " " + entry.Path
			target, ok := leafbConcretePaths[key]
			if !ok {
				t.Fatalf("no concrete path for wave route %q", key)
			}
			req := authedRequest(entry.Method, target)
			if entry.Method == http.MethodPost {
				req.Body = io.NopCloser(http.NoBody)
			}
			rec := httptest.NewRecorder()
			srv.leafbWaveTerminal(entry)(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if rec.Body.String() != body {
				t.Errorf("body = %q, want %q", rec.Body.String(), body)
			}
			if got := rec.Header().Get("X-Upstream"); got != "leafb-core" {
				t.Errorf("X-Upstream = %q, want %q", got, "leafb-core")
			}
			if core.hits != 1 {
				t.Errorf("core.hits = %d, want 1", core.hits)
			}
			snap := tel.snapshot()
			family := classifyFamily(target)
			if got := snap.dispatches[family][viaNative][outcomeCoreOK]; got != 1 {
				t.Errorf("family %q native core_ok = %d, want 1", family, got)
			}
		})
	}
	for _, required := range []string{"/api/v0/capabilities", "/api/v0/ask"} {
		if !checked[required] {
			t.Errorf("expected %s to be exercised in gated loop", required)
		}
	}
}

// TestLeafBWaveTerminalFailClosedWithoutOrigin confirms the seam
// preserves serveLeafBTerminated's fail-closed 503 when no core origin
// is configured.
func TestLeafBWaveTerminalFailClosedWithoutOrigin(t *testing.T) {
	t.Parallel()

	for _, entry := range []leafbRoute{
		{Method: http.MethodGet, Path: "/api/v0/capabilities", Family: "capabilities", Serve: leafbServeGated},
		{Method: http.MethodPost, Path: "/api/v0/ask", Family: "ask", Serve: leafbServeGated},
	} {
		t.Run(entry.Method+" "+entry.Path, func(t *testing.T) {
			t.Parallel()

			tel := NewTelemetry(nil)
			srv := NewServer("", skeletonTestKey).WithTelemetry(tel)
			req := authedRequest(entry.Method, entry.Path)
			rec := httptest.NewRecorder()
			srv.leafbWaveTerminal(entry)(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", rec.Code)
			}
			snap := tel.snapshot()
			family := classifyFamily(entry.Path)
			if got := snap.dispatches[family][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("family %q native local_503 = %d, want 1", family, got)
			}
		})
	}
}

// TestLeafBWaveTerminalRouterPreservesGate pins end-to-end routing
// through routes() for /api/v0/capabilities and /api/v0/ask (including
// trailing-slash twins): keyless callers get 401 with zero core
// contact, foreign bearers relay on viaRelay, and shared-key callers
// terminate on viaNative.
func TestLeafBWaveTerminalRouterPreservesGate(t *testing.T) {
	t.Parallel()

	const body = `{"data":{"ok":true},"error":null,"truth":null}`
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v0/capabilities"},
		{http.MethodGet, "/api/v0/capabilities/"},
		{http.MethodPost, "/api/v0/ask"},
		{http.MethodPost, "/api/v0/ask/"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: body}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			// Keyless caller gets 401 with zero core contact.
			unauthed := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			rec401 := httptest.NewRecorder()
			handler.ServeHTTP(rec401, unauthed)
			if rec401.Code != http.StatusUnauthorized {
				t.Fatalf("keyless status = %d, want 401", rec401.Code)
			}
			if core.hits != 0 {
				t.Fatalf("keyless core.hits = %d, want 0", core.hits)
			}

			// Foreign bearer relays explicitly on viaRelay.
			foreign := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			foreign.Header.Set("Authorization", "Bearer scoped-token")
			recRelay := httptest.NewRecorder()
			handler.ServeHTTP(recRelay, foreign)
			if recRelay.Code != http.StatusOK || recRelay.Body.String() != body {
				t.Fatalf("foreign status=%d body=%q, want 200 %q", recRelay.Code, recRelay.Body.String(), body)
			}

			// Shared key terminates natively on viaNative.
			authed := authedRequest(tc.method, tc.path)
			authed.Body = io.NopCloser(http.NoBody)
			recNative := httptest.NewRecorder()
			handler.ServeHTTP(recNative, authed)
			if recNative.Code != http.StatusOK || recNative.Body.String() != body {
				t.Fatalf("shared-key status=%d body=%q, want 200 %q", recNative.Code, recNative.Body.String(), body)
			}

			snap := tel.snapshot()
			family := classifyFamily(tc.path)
			if got := snap.dispatches[family][viaRelay][outcomeCoreOK]; got != 1 {
				t.Errorf("family %q relay core_ok = %d, want 1", family, got)
			}
			if got := snap.dispatches[family][viaNative][outcomeCoreOK]; got != 1 {
				t.Errorf("family %q native core_ok = %d, want 1", family, got)
			}
		})
	}
}

// TestLeafBRegisterUsesWaveTerminal pins that Server.routes() wires the
// gated leafbWave loop through leafbWaveTerminal rather than calling
// serveLeafBTerminated directly.
func TestLeafBRegisterUsesWaveTerminal(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "router.go", nil, 0)
	if err != nil {
		t.Fatalf("parse router.go: %v", err)
	}
	var routesFn *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "routes" {
			routesFn = fn
			break
		}
	}
	if routesFn == nil || routesFn.Body == nil {
		t.Fatal("routes() not found in router.go")
	}

	var sawTerminalCall, sawDirectServe bool
	ast.Inspect(routesFn.Body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "leafbWaveTerminal":
			sawTerminalCall = true
		case "serveLeafBTerminated":
			sawDirectServe = true
		}
		return true
	})
	if !sawTerminalCall {
		t.Error("routes() does not call leafbWaveTerminal")
	}
	if sawDirectServe {
		t.Error("routes() references serveLeafBTerminated directly instead of leafbWaveTerminal")
	}
}
