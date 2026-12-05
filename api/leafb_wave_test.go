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

// TestLeafBWaveTerminalDefaultsToCoreForward pins the Wave-1B terminal
// seam: every leafbWave entry (including /api/v0/capabilities and
// /api/v0/ask) and any unlisted path return a non-nil handler pointing
// to serveLeafBTerminated until a family leaf claims its route.
func TestLeafBWaveTerminalDefaultsToCoreForward(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	wantPtr := reflect.ValueOf(srv.serveLeafBTerminated).Pointer()

	seen := map[string]bool{}
	for _, entry := range leafbWave {
		got := srv.leafbWaveTerminal(entry)
		if got == nil {
			t.Fatalf("%s %s: leafbWaveTerminal returned nil", entry.Method, entry.Path)
		}
		if reflect.ValueOf(got).Pointer() != wantPtr {
			t.Errorf("%s %s: leafbWaveTerminal did not return serveLeafBTerminated", entry.Method, entry.Path)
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
	if reflect.ValueOf(unknown).Pointer() != wantPtr {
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
// gated leafbWave registration loop so every mux.Handle call receives
// the handler produced by leafbWaveGate(http.HandlerFunc(leafbWaveTerminal(entry)))
// rather than bypassing the seam or calling serveLeafBTerminated directly.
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

	var leafbLoop *ast.RangeStmt
	ast.Inspect(routesFn.Body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "serveLeafBTerminated" {
			t.Error("routes() references serveLeafBTerminated directly instead of leafbWaveTerminal")
		}
		rs, ok := n.(*ast.RangeStmt)
		if !ok || rs.Body == nil {
			return true
		}
		if id, ok := rs.X.(*ast.Ident); ok && id.Name == "leafbWave" && rangeBodyMentions(rs.Body, "leafbServeGated") {
			if leafbLoop != nil {
				t.Error("multiple gated range loops over leafbWave in routes()")
			}
			leafbLoop = rs
		}
		return true
	})
	if leafbLoop == nil || leafbLoop.Body == nil {
		t.Fatal("range loop over leafbWave not found in routes()")
	}
	entryIdent, ok := leafbLoop.Value.(*ast.Ident)
	if !ok || entryIdent.Name == "" || entryIdent.Name == "_" {
		t.Fatal("leafbWave range loop must bind entry value identifier")
	}

	// Map local variable assignments inside the leafbWave loop so each
	// mux.Handle(pattern, handler) argument resolves to its exact RHS.
	assigned := make(map[string]ast.Expr)
	var handleArgs []ast.Expr
	for _, stmt := range leafbLoop.Body.List {
		switch s := stmt.(type) {
		case *ast.AssignStmt:
			if len(s.Lhs) == 1 && len(s.Rhs) == 1 {
				if id, ok := s.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
					assigned[id.Name] = s.Rhs[0]
				}
			}
		case *ast.ExprStmt:
			call, ok := s.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "Handle" && len(call.Args) == 2 {
				handleArgs = append(handleArgs, call.Args[1])
			}
		}
	}
	if len(handleArgs) != 2 {
		t.Fatalf("leafbWave loop has %d mux.Handle calls, want 2 (canonical + trailing-slash)", len(handleArgs))
	}

	for i, arg := range handleArgs {
		expr := arg
		if id, ok := arg.(*ast.Ident); ok {
			rhs, found := assigned[id.Name]
			if !found {
				t.Fatalf("mux.Handle call %d registers unassigned identifier %q", i, id.Name)
			}
			expr = rhs
		}
		if !exprWiresLeafBWaveTerminal(expr, entryIdent.Name) {
			t.Errorf("mux.Handle call %d handler does not pass leafbWaveTerminal(%s) into leafbWaveGate", i, entryIdent.Name)
		}
	}
}

// rangeBodyMentions reports whether body references the named identifier.
func rangeBodyMentions(body *ast.BlockStmt, name string) bool {
	var found bool
	ast.Inspect(body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
			return false
		}
		return !found
	})
	return found
}

// exprWiresLeafBWaveTerminal verifies that expr invokes leafbWaveGate
// with leafbWaveTerminal(entryName) (optionally converted via
// http.HandlerFunc) as its direct argument.
func exprWiresLeafBWaveTerminal(expr ast.Expr, entryName string) bool {
	var wired bool
	ast.Inspect(expr, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "leafbWaveGate" || len(call.Args) != 1 {
			return true
		}
		inner := call.Args[0]
		if conv, ok := inner.(*ast.CallExpr); ok && len(conv.Args) == 1 {
			if csel, ok := conv.Fun.(*ast.SelectorExpr); ok && csel.Sel.Name == "HandlerFunc" {
				inner = conv.Args[0]
			}
		}
		termCall, ok := inner.(*ast.CallExpr)
		if !ok || len(termCall.Args) != 1 {
			return false
		}
		tsel, ok := termCall.Fun.(*ast.SelectorExpr)
		argID, argOK := termCall.Args[0].(*ast.Ident)
		if ok && tsel.Sel.Name == "leafbWaveTerminal" && argOK && argID.Name == entryName {
			wired = true
		}
		return false
	})
	return wired
}
