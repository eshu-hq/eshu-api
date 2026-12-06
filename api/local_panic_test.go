// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const localPanicSecretCanary = "panic-secret-body-canary-702"

// TestLocalComputeLanesRecoverPanicOverHTTP pins #702 and #710 over HTTP
// across eight representative non-content local compute lanes
// (repositories, impact, status, code flow, wave compute, admin mutation,
// auth library, and supply chain): a pre-write library panic returns a
// 500 JSON error envelope (without dropping the TCP connection), logs
// panic_type and stack without echoing the panic value, and files
// outcome="local_error". TestAllLocalComputeServeFunctionsWrapPanicRecovery
// below structurally pins containment across every local serve function
// in package api.
func TestLocalComputeLanesRecoverPanicOverHTTP(t *testing.T) {
	t.Parallel()

	lanes := []struct {
		name   string
		method string
		path   string
		family string
		mount  func(*Server, http.Handler)
	}{
		{
			name:   "repositories",
			method: http.MethodGet,
			path:   "/api/v0/repositories",
			family: "repositories",
			mount: func(srv *Server, h http.Handler) {
				srv.WithRepositoriesCompute(true).
					WithRepositoriesLibrary(h).
					WithRepositoriesGraphReady(true).
					WithRepositoriesDBReady(true)
			},
		},
		{
			name:   "impact",
			method: http.MethodPost,
			path:   impactBlastRadiusPath,
			family: "impact",
			mount: func(srv *Server, h http.Handler) {
				srv.WithImpactCompute(true).
					WithImpactLibrary(h).
					WithImpactGraphReady(true).
					WithImpactDBReady(true)
			},
		},
		{
			name:   "status",
			method: http.MethodGet,
			path:   statusIngestersPath,
			family: "status",
			mount: func(srv *Server, h http.Handler) {
				srv.WithStatusCompute(true).
					WithStatusLibrary(h).
					WithStatusStoreReady(true)
			},
		},
		{
			name:   "code",
			method: http.MethodPost,
			path:   "/api/v0/code/flow/cfg-summary",
			family: "code_flow",
			mount: func(srv *Server, h http.Handler) {
				srv.WithCodeFlowCfgSummaryCompute(true).
					WithCodeFlowCfgSummaryHandler(h)
			},
		},
		{
			name:   "wave_compute",
			method: http.MethodGet,
			path:   "/api/v0/metrics/timeseries",
			family: "metrics",
			mount: func(srv *Server, h http.Handler) {
				srv.WithWaveCompute(WaveLaneMetrics, true).
					WithWaveComputeHandler(WaveLaneMetrics, h)
			},
		},
		{
			name:   "admin_mutation",
			method: http.MethodPost,
			path:   "/api/v0/admin/replay",
			family: "recovery",
			mount: func(srv *Server, h http.Handler) {
				srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx }).
					WithAdminMutationCompute(AdminMutationReplay, true).
					WithAdminMutationHandler(AdminMutationReplay, h)
			},
		},
		{
			name:   "auth_library",
			method: http.MethodGet,
			path:   "/api/v0/auth/profile",
			family: "profile",
			mount: func(srv *Server, h http.Handler) {
				srv.WithAuthCompute(true).
					WithAuthG2Library(h)
			},
		},
		{
			name:   "supply_chain",
			method: http.MethodGet,
			path:   supplyChainScannerContractPath,
			family: "supply_chain",
			mount: func(srv *Server, h http.Handler) {
				srv.WithSupplyChainCompute(true).
					WithSupplyChainLibrary(h).
					WithSupplyChainStoreReady(true)
			},
		},
	}

	panicker := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(errors.New(localPanicSecretCanary))
	})

	for _, lane := range lanes {
		t.Run(lane.name, func(t *testing.T) {
			t.Parallel()

			var logBuf bytes.Buffer
			tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
			srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel)
			lane.mount(srv, panicker)

			ts := httptest.NewServer(srv.Handler(""))
			defer ts.Close()

			var body io.Reader
			if lane.method == http.MethodPost {
				body = strings.NewReader(`{}`)
			}
			req, err := http.NewRequest(lane.method, ts.URL+lane.path, body)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)

			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("%s: client Do failed (connection dropped on panic): %v", lane.name, err)
			}
			defer func() { _ = resp.Body.Close() }()

			rawBody, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("%s: read body: %v", lane.name, err)
			}
			if resp.StatusCode != http.StatusInternalServerError {
				t.Fatalf("%s: status = %d, want 500; body=%q", lane.name, resp.StatusCode, string(rawBody))
			}
			var decoded errorBody
			if err := json.Unmarshal(rawBody, &decoded); err != nil {
				t.Fatalf("%s: decode JSON error body %q: %v", lane.name, string(rawBody), err)
			}
			if decoded.ErrorCode != http.StatusText(http.StatusInternalServerError) || decoded.Message != libraryPanicMessage {
				t.Fatalf("%s: error body = %+v, want error_code=%q message=%q",
					lane.name, decoded, http.StatusText(http.StatusInternalServerError), libraryPanicMessage)
			}

			logs := logBuf.String()
			if strings.Contains(logs, localPanicSecretCanary) {
				t.Fatalf("%s: logs leaked panic value:\n%s", lane.name, logs)
			}
			if !strings.Contains(logs, "local compute library panicked; contained") {
				t.Fatalf("%s: logs missing panic containment message:\n%s", lane.name, logs)
			}
			if !strings.Contains(logs, `"panic_type":"*errors.errorString"`) {
				t.Fatalf("%s: logs missing panic_type:\n%s", lane.name, logs)
			}

			native := tel.snapshot().dispatches[lane.family][viaNative]
			if native[outcomeLocalError] != 1 {
				t.Fatalf("%s: dispatches[%s][native] = %v, want local_error=1", lane.name, lane.family, native)
			}
			if native[outcomeLocalOK] != 0 {
				t.Fatalf("%s: dispatches[%s][native] unexpectedly filed local_ok: %v", lane.name, lane.family, native)
			}
		})
	}
}

func TestLocalPanicRecoveryEdges(t *testing.T) {
	t.Parallel()

	t.Run("ErrAbortHandler passes through without panic log", func(t *testing.T) {
		t.Parallel()
		var logBuf bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
		srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v0/status/ingesters", nil)
		status := 0

		var got any
		func() {
			defer func() { got = recover() }()
			srv.callLocalWithPanicRecovery(rec, req, &status, func() {
				panic(http.ErrAbortHandler)
			})
		}()
		if got != http.ErrAbortHandler {
			t.Fatalf("recovered = %v, want http.ErrAbortHandler", got)
		}
		if logBuf.Len() != 0 {
			t.Fatalf("unexpected panic log on ErrAbortHandler: %s", logBuf.String())
		}
	})

	t.Run("panic after headers written logs safely and re-panics ErrAbortHandler", func(t *testing.T) {
		t.Parallel()
		var logBuf bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
		srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v0/status/ingesters", nil)
		status := http.StatusOK

		var got any
		func() {
			defer func() { got = recover() }()
			srv.callLocalWithPanicRecovery(rec, req, &status, func() {
				panic(errors.New(localPanicSecretCanary))
			})
		}()
		if got != http.ErrAbortHandler {
			t.Fatalf("recovered = %v, want http.ErrAbortHandler", got)
		}
		logs := logBuf.String()
		if strings.Contains(logs, localPanicSecretCanary) {
			t.Fatalf("logs leaked panic value: %s", logs)
		}
		if !strings.Contains(logs, "local compute library panicked; contained") {
			t.Fatalf("logs missing containment entry: %s", logs)
		}
	})

	t.Run("nil telemetry and nil logger still recover to 500", func(t *testing.T) {
		t.Parallel()
		for _, tel := range []*Telemetry{nil, NewTelemetry(nil)} {
			srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v0/status/ingesters", nil)
			status := 0
			if !srv.callLocalWithPanicRecovery(rec, req, &status, func() { panic("boom") }) {
				t.Fatal("expected recovered=true")
			}
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", rec.Code)
			}
		}
	})
}

// TestAllLocalComputeServeFunctionsWrapPanicRecovery structurally guards
// #702 across every non-test file in package api: every function that
// directly invokes ServeHTTP (excluding pure HTTP middleware, gate
// wrappers, legacy relay routers, and the panic-containment wrappers
// themselves) must wrap that call in one of the approved panic containment
// helpers. Scanning all non-middleware ServeHTTP callers rather than
// filtering by "local" in the name also pins auth write dispatchers
// (serveAuthLibraryWrite, serveAuthG7Login) and serveW8bPGHandler.
func TestAllLocalComputeServeFunctionsWrapPanicRecovery(t *testing.T) {
	t.Parallel()

	nonLocalDispatchAllowlist := map[string]bool{
		"RequireAuth":                     true,
		"deprecationHeadersMiddleware":    true,
		"instrumented":                    true,
		"v1PrefixAliasMiddleware":         true,
		"callLibraryWithPanicContainment": true,
		"serveContentLibrary":             true,
	}
	isNonLocalDispatch := func(name string) bool {
		if nonLocalDispatchAllowlist[name] {
			return true
		}
		return strings.HasSuffix(name, "Gate") || strings.HasSuffix(name, "Routed")
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob api/*.go: %v", err)
	}
	fset := token.NewFileSet()
	checked := make(map[string]bool)
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || isNonLocalDispatch(fn.Name.Name) {
				continue
			}
			callsServeHTTP := false
			hasContainment := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, isCall := n.(*ast.CallExpr)
				if !isCall {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.SelectorExpr:
					switch fun.Sel.Name {
					case "ServeHTTP":
						callsServeHTTP = true
					case "callLocalWithPanicRecovery", "containContentPanic", "callLibraryWithPanicContainment", "serveContentLibrary":
						hasContainment = true
					}
				case *ast.Ident:
					switch fun.Name {
					case "containContentPanic", "callLibraryWithPanicContainment":
						hasContainment = true
					}
				}
				return true
			})
			if callsServeHTTP {
				checked[fn.Name.Name] = true
				if !hasContainment {
					t.Errorf("%s:%s invokes ServeHTTP without panic containment wrapper (#702)", path, fn.Name.Name)
				}
			}
		}
	}
	for _, mustPin := range []string{"serveAuthLibraryWrite", "serveAuthG7Login", "serveW8bPGHandler"} {
		if !checked[mustPin] {
			t.Errorf("expected %s to be scanned by panic containment guard", mustPin)
		}
	}
	if len(checked) < 35 {
		t.Fatalf("expected at least 35 local ServeHTTP functions, scanned %d", len(checked))
	}
}
