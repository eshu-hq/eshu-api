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
	"strings"
	"testing"
)

// TestW8bNarrowWaveFrozen pins the frozen W8b-narrow termination
// target entry by entry (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#101): exactly the 15 narrow-family routes behind
// the fourteen versioned narrow pins, v0. A wave change moves the
// ownership note, the fragment reference, and this mirror together.
// The 2 drift routes stay out (Wave-4 Drift lane,
// eshu-hq/eshu-api#117); the 6 no-port routes stay out (no core
// mint, relay with a TODO). The component-extensions pair moved to
// the Wave-1b lane (api/compext_wave.go).
func TestW8bNarrowWaveFrozen(t *testing.T) {
	t.Parallel()

	want := []w8bNarrowRoute{
		{Method: "GET", Path: "/api/v0/kubernetes/correlations", Family: "kubernetes", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/infrastructure/kubernetes.go"},
		{Method: "GET", Path: "/api/v0/observability/coverage/correlations", Family: "observability", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/infrastructure/observability_coverage.go"},
		{Method: "GET", Path: "/api/v0/work-items/evidence", Family: "work_items", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/evidence/work_item.go"},
		{Method: "GET", Path: "/api/v0/semantic/code-hints", Family: "semantic", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/search/semantic_evidence.go"},
		{Method: "GET", Path: "/api/v0/semantic/documentation-observations", Family: "semantic", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/search/semantic_evidence.go"},
		{Method: "GET", Path: "/api/v0/dependencies", Family: "dependencies", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/repository/dependencies.go"},
		{Method: "GET", Path: "/api/v0/graph/entities", Family: "graph_entities", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/search/graph_entities.go"},
		{Method: "GET", Path: "/api/v0/images", Family: "images", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/supply/chain/images.go"},
		{Method: "GET", Path: "/api/v0/images/tag-history", Family: "images", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/supply/chain/tag_history.go"},
		{Method: "GET", Path: "/api/v0/incidents/{incident_id}/context", Family: "incidents", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/evidence/incident_context.go"},
		{Method: "POST", Path: "/api/v0/runtime-declarations/query", Family: "runtime_declarations", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/repository/runtime_declarations.go"},
		{Method: "GET", Path: "/api/v0/cloud/inventory", Family: "cloud_inventory", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/cloud/inventory.go"},
		{Method: "GET", Path: "/api/v0/cloud/ssm-host-inventory", Family: "cloud_inventory", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/cloud/ssm_host_inventory.go"},
		{Method: "GET", Path: "/api/v0/service-catalog/correlations", Family: "service_catalog", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/service/catalog.go"},
		{Method: "GET", Path: "/api/v0/codeowners/ownership", Family: "codeowners", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/code/owners.go"},
	}

	if len(w8bNarrowWave) != len(want) {
		t.Fatalf("w8bNarrowWave rows = %d, want %d: the wave is frozen, move it deliberately", len(w8bNarrowWave), len(want))
	}
	for i, w := range want {
		if w8bNarrowWave[i] != w {
			t.Errorf("w8bNarrowWave[%d] = %+v, want %+v: move the wave, the ownership note, and the fragment together", i, w8bNarrowWave[i], w)
		}
	}
}

// TestW8bNarrowWaveTerminalSelector pins the extracted terminal seam with
// every compute flag at its default OFF state: all 15 frozen w8bNarrowWave
// entries return a non-nil handler preserving exact core-forward termination
// on the native lane. Flag-ON local-compute branches for
// /api/v0/graph/entities and /api/v0/dependencies are pinned separately by
// TestGraphEntitiesFlagAndSiblingW8bNarrowRoutesUntouched and
// TestDependenciesFlagOffIdentityAndFlagOnLocal.
func TestW8bNarrowWaveTerminalSelector(t *testing.T) {
	t.Parallel()

	seen := make(map[string]bool, len(w8bNarrowWave))
	for _, entry := range w8bNarrowWave {
		seen[entry.Path] = true
		entry := entry
		t.Run(entry.Method+" "+entry.Path, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"ok":true,"seam":"w8bnarrow"}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel)

			term := srv.w8bNarrowWaveTerminal(entry)
			if term == nil {
				t.Fatalf("w8bNarrowWaveTerminal(%s %s) = nil, want serveW8bNarrowTerminated", entry.Method, entry.Path)
			}

			reqPath := strings.ReplaceAll(entry.Path, "{incident_id}", "abc123")
			reqBody := ""
			if entry.Method == http.MethodPost {
				reqBody = `{}`
			}
			rec := httptest.NewRecorder()
			term(rec, w8bNarrowAuthedReq(entry.Method, reqPath, reqBody))

			res := rec.Result()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200 from core forward", res.StatusCode)
			}
			gotBody, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if string(gotBody) != `{"ok":true,"seam":"w8bnarrow"}` {
				t.Errorf("body = %q, want core bytes untouched", gotBody)
			}
			if core.hits != 1 {
				t.Fatalf("core hits = %d, want 1", core.hits)
			}
			if core.lastMethod != entry.Method {
				t.Errorf("upstream method = %q, want %q", core.lastMethod, entry.Method)
			}
			if core.lastPath != reqPath {
				t.Errorf("upstream path = %q, want %q", core.lastPath, reqPath)
			}
			if core.lastAuth != "Bearer "+skeletonTestKey {
				t.Errorf("upstream auth = %q, want shared-key credential intact", core.lastAuth)
			}
			if core.lastBody != reqBody {
				t.Errorf("upstream body = %q, want %q", core.lastBody, reqBody)
			}

			snap := tel.snapshot()
			if got := snap.authorizer[entry.Family][decisionAllow]; got != 1 {
				t.Errorf("authorizer[%s][allow] = %d, want 1", entry.Family, got)
			}
			if got := snap.authorizer[entry.Family][decisionDeny]; got != 0 {
				t.Errorf("authorizer[%s][deny] = %d, want 0", entry.Family, got)
			}
			if got := snap.dispatches[entry.Family][viaNative][outcomeCoreOK]; got != 1 {
				t.Errorf("dispatches[%s][native][core_ok] = %d, want 1", entry.Family, got)
			}
		})
	}

	for _, required := range []string{
		"/api/v0/graph/entities",
		"/api/v0/dependencies",
		"/api/v0/codeowners/ownership",
	} {
		if !seen[required] {
			t.Errorf("w8bNarrowWave missing expected Wave-2 seam target %q", required)
		}
	}
}

// TestW8bNarrowWaveTerminalUnknownPathTerminates pins the default
// branch of w8bNarrowWaveTerminal: an unrecognized entry falls
// through to serveW8bNarrowTerminated (permanent 503 when no core
// origin is configured).
func TestW8bNarrowWaveTerminalUnknownPathTerminates(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	term := srv.w8bNarrowWaveTerminal(w8bNarrowRoute{
		Method: http.MethodGet,
		Path:   "/api/v0/w8b-narrow/unknown",
	})
	if term == nil {
		t.Fatal("w8bNarrowWaveTerminal(unknown) = nil, want serveW8bNarrowTerminated")
	}

	rec := httptest.NewRecorder()
	term(rec, w8bNarrowAuthedReq(http.MethodGet, "/api/v0/w8b-narrow/unknown", ""))
	res := rec.Result()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when core origin is unconfigured", res.StatusCode)
	}
	if res.Header.Get("Retry-After") != "" {
		t.Errorf("Retry-After = %q, want empty (permanent 503)", res.Header.Get("Retry-After"))
	}
}

// TestW8bNarrowRegisterUsesWaveTerminal pins that registerW8bNarrowWave
// routes every frozen entry through w8bNarrowWaveTerminal rather than
// bypassing the seam with a direct serveW8bNarrowTerminated reference.
func TestW8bNarrowRegisterUsesWaveTerminal(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "w8bnarrow_wave.go", nil, 0)
	if err != nil {
		t.Fatalf("parse w8bnarrow_wave.go: %v", err)
	}
	var regFn *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "registerW8bNarrowWave" {
			regFn = fn
			break
		}
	}
	if regFn == nil || regFn.Body == nil {
		t.Fatal("registerW8bNarrowWave not found in w8bnarrow_wave.go")
	}

	var sawTerminalCall, sawDirectServe bool
	ast.Inspect(regFn.Body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "w8bNarrowWaveTerminal":
			sawTerminalCall = true
		case "serveW8bNarrowTerminated":
			sawDirectServe = true
		}
		return true
	})
	if !sawTerminalCall {
		t.Error("registerW8bNarrowWave does not call w8bNarrowWaveTerminal")
	}
	if sawDirectServe {
		t.Error("registerW8bNarrowWave references serveW8bNarrowTerminated directly instead of w8bNarrowWaveTerminal")
	}
}
