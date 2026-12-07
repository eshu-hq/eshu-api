// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// zeroCoreCmdForbiddenIdents lists core-relay identifiers that must never
// appear anywhere in non-test cmd/eshu-api/*.go after ADR-0002 Phase P8.
var zeroCoreCmdForbiddenIdents = map[string]bool{
	"forwardToCore":       true,
	"coreBaseURL":         true,
	"RelayExplicit":       true,
	"coreMissingForLocal": true,
}

// zeroCoreCmdForbiddenLiterals lists core-relay flag, env, and symbol strings
// that must never appear in non-test cmd/eshu-api/*.go string literals.
var zeroCoreCmdForbiddenLiterals = []string{
	"core-base-url",
	"ESHU_API_CORE_BASE_URL",
	"forwardToCore",
	"coreBaseURL",
	"RelayExplicit",
	"coreMissingForLocal",
}

// zeroCoreCmdForbiddenHTTPSelectors lists net/http package selectors that
// perform ad-hoc outbound HTTP or use global defaults.
var zeroCoreCmdForbiddenHTTPSelectors = map[string]bool{
	"Get":              true,
	"Post":             true,
	"PostForm":         true,
	"Head":             true,
	"DefaultClient":    true,
	"DefaultTransport": true,
}

// zeroCoreCmdOutboundAllowlist pins the exact non-test cmd/eshu-api
// declarations allowed to construct a bounded outbound transport/dialer
// (file:decl). Currently ONLY metrics_boot.go:newMetricsHTTPClient is
// permitted (bounded, TLS 1.2, Proxy: nil, ErrUseLastResponse Prometheus/Mimir
// client); authG6dNewProbeClient (auth_g6d_boot.go) and authG7bNewLoginClient
// (auth_g7b_boot.go) delegate to internal/idpegress and do not need raw
// dialers or http.Transport literals here.
var zeroCoreCmdOutboundAllowlist = map[string]bool{
	"metrics_boot.go:newMetricsHTTPClient": true,
}

// scanZeroCoreCmdFile walks one parsed AST and returns any P8 zero-core
// violations found in imports, identifiers, string literals, or outbound
// HTTP/dial primitives. Comment text is intentionally ignored by AST parsing.
func scanZeroCoreCmdFile(fset *token.FileSet, filename string, file *ast.File, allow map[string]bool) []string {
	var violations []string
	add := func(pos token.Pos, msg string) {
		p := fset.Position(pos)
		violations = append(violations, fmt.Sprintf("%s:%d: %s", filename, p.Line, msg))
	}

	// Track local package identifiers for net/http, net, and crypto/tls so
	// aliased imports cannot bypass the census.
	httpAliases := map[string]bool{}
	netAliases := map[string]bool{}
	tlsAliases := map[string]bool{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if path == "net/http/httputil" {
			add(imp.Pos(), `forbidden import "net/http/httputil"`)
			continue
		}
		local := filepath.Base(path)
		if imp.Name != nil && imp.Name.Name != "" {
			local = imp.Name.Name
		}
		if local == "_" || local == "." {
			continue
		}
		switch path {
		case "net/http":
			httpAliases[local] = true
		case "net":
			netAliases[local] = true
		case "crypto/tls":
			tlsAliases[local] = true
		}
	}

	inspectNode := func(declName string, node ast.Node) {
		allowKey := filename + ":" + declName
		allowedOutbound := allow[allowKey]
		ast.Inspect(node, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.Ident:
				if zeroCoreCmdForbiddenIdents[v.Name] || (strings.HasPrefix(v.Name, "fetch") && strings.HasSuffix(v.Name, "Core")) {
					add(v.Pos(), fmt.Sprintf("forbidden core-relay identifier %q", v.Name))
				}
			case *ast.BasicLit:
				if v.Kind != token.STRING {
					return true
				}
				raw, err := strconv.Unquote(v.Value)
				if err != nil {
					return true
				}
				for _, bad := range zeroCoreCmdForbiddenLiterals {
					if strings.Contains(raw, bad) {
						add(v.Pos(), fmt.Sprintf("forbidden core-relay literal %q", bad))
					}
				}
			case *ast.SelectorExpr:
				pkg, ok := v.X.(*ast.Ident)
				if !ok {
					return true
				}
				sel := v.Sel.Name
				switch {
				case httpAliases[pkg.Name] && zeroCoreCmdForbiddenHTTPSelectors[sel]:
					add(v.Pos(), fmt.Sprintf("forbidden outbound HTTP selector %s.%s", pkg.Name, sel))
				case netAliases[pkg.Name] && strings.HasPrefix(sel, "Dial"):
					if !allowedOutbound {
						add(v.Pos(), fmt.Sprintf("unallowlisted net dial selector %s.%s in %s", pkg.Name, sel, allowKey))
					}
				case tlsAliases[pkg.Name] && strings.HasPrefix(sel, "Dial"):
					if !allowedOutbound {
						add(v.Pos(), fmt.Sprintf("unallowlisted tls dial selector %s.%s in %s", pkg.Name, sel, allowKey))
					}
				}
			case *ast.CompositeLit:
				sel, ok := v.Type.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || !httpAliases[pkg.Name] {
					return true
				}
				if (sel.Sel.Name == "Client" || sel.Sel.Name == "Transport") && !allowedOutbound {
					add(v.Pos(), fmt.Sprintf("unallowlisted %s.%s literal in %s", pkg.Name, sel.Sel.Name, allowKey))
				}
			}
			return true
		})
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			inspectNode(d.Name.Name, d)
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			for _, spec := range d.Specs {
				name := ""
				if vs, ok := spec.(*ast.ValueSpec); ok && len(vs.Names) > 0 {
					name = vs.Names[0].Name
				}
				inspectNode(name, spec)
			}
		}
	}
	return violations
}

// scanZeroCoreCmdSource parses synthetic Go source and runs the cmd census.
func scanZeroCoreCmdSource(filename, src string, allow map[string]bool) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return nil, err
	}
	return scanZeroCoreCmdFile(fset, filename, file, allow), nil
}

// TestZeroCore_CmdPackageHasZeroCorePaths enforces ADR-0002 Phase P8 across
// every non-test *.go file in cmd/eshu-api: zero httputil imports, zero
// core-relay identifiers/literals, and zero unallowlisted outbound HTTP/dial
// primitives. A mutant-control subtest proves the census is non-vacuous.
func TestZeroCore_CmdPackageHasZeroCorePaths(t *testing.T) {
	t.Parallel()

	t.Run("production_files", func(t *testing.T) {
		t.Parallel()
		_, caller, _, ok := runtime.Caller(0)
		if !ok {
			t.Fatal("locate package dir: runtime.Caller failed")
		}
		dir := filepath.Dir(caller)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		fset := token.NewFileSet()
		scanned := 0
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			scanned++
			for _, v := range scanZeroCoreCmdFile(fset, name, file, zeroCoreCmdOutboundAllowlist) {
				t.Errorf("zero-core cmd census violation: %s", v)
			}
		}
		if scanned == 0 {
			t.Fatalf("zero-core cmd census scanned 0 non-test files in %s", dir)
		}
	})

	t.Run("mutant_controls", func(t *testing.T) {
		t.Parallel()
		mutants := []struct {
			name string
			src  string
			want []string
		}{
			{
				name: "httputil_and_coreBaseURL",
				src: `package main
import "net/http/httputil"
func bad(coreBaseURL string) *httputil.ReverseProxy { _ = coreBaseURL; return &httputil.ReverseProxy{} }
`,
				want: []string{`net/http/httputil`, `coreBaseURL`},
			},
			{
				name: "forbidden_literals_and_idents",
				src: `package main
const (
	flagName = "core-base-url"
	envName  = "ESHU_API_CORE_BASE_URL"
)
func forwardToCore() { _ = RelayExplicit; _ = coreMissingForLocal }
`,
				want: []string{"core-base-url", "ESHU_API_CORE_BASE_URL", "forwardToCore", "RelayExplicit", "coreMissingForLocal"},
			},
			{
				name: "outbound_http_and_net_dial",
				src: `package main
import (
	"net"
	"net/http"
)
func leak() {
	_, _ = http.Get("http://core.invalid")
	_, _ = http.Post("http://core.invalid", "application/json", nil)
	_, _ = http.Head("http://core.invalid")
	_ = http.DefaultClient
	_, _ = net.Dial("tcp", "core.invalid:8080")
}
`,
				want: []string{"http.Get", "http.Post", "http.Head", "http.DefaultClient", "net.Dial"},
			},
		}
		for _, tc := range mutants {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got, err := scanZeroCoreCmdSource("mutant.go", tc.src, zeroCoreCmdOutboundAllowlist)
				if err != nil {
					t.Fatalf("parse mutant %s: %v", tc.name, err)
				}
				if len(got) == 0 {
					t.Fatalf("mutant %s returned 0 violations, want violations for %v", tc.name, tc.want)
				}
				joined := strings.Join(got, "\n")
				for _, want := range tc.want {
					if !strings.Contains(joined, want) {
						t.Errorf("mutant %s violations missing %q:\n%s", tc.name, want, joined)
					}
				}
			})
		}
	})
}
