// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// neo4jDriverImport is the driver module path the CI guard confines.
const neo4jDriverImport = "github.com/neo4j/neo4j-go-driver"

// loneDriverImporter is the only non-test package allowed to import the
// driver, relative to the module root.
const loneDriverImporter = "internal/graphread"

// allowedDriverSelectors is the closed set of driver-package members
// non-test code may reference. Everything else (AccessModeWrite,
// ExecuteQuery, the legacy NewDriver, ...) is refused: a deny-list of write
// verbs misses surfaces like the zero-value SessionConfig, which is write
// mode, so the guard is a positive allowlist instead.
var allowedDriverSelectors = map[string]bool{
	"NewDriverWithContext": true,
	"BasicAuth":            true,
	"SessionConfig":        true,
	"AccessModeRead":       true,
	"DriverWithContext":    true,
	"SessionWithContext":   true,
	"WithTxTimeout":        true,
	"Neo4jError":           true,
	"ConnectivityError":    true,
	"IsRetryable":          true,
	"Config":               true,
}

// moduleRoot returns the module root (two levels above this package).
func moduleRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve module root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root %s has no go.mod: %v", root, err)
	}
	return root
}

// nonTestGoFiles lists the module's non-test .go files, skipping VCS
// metadata and the parity-evidence tree (nested go.mod, never built).
func nonTestGoFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel == ".git" || rel == filepath.Join("contracts", "upstream") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}
	return files
}

// driverImportingPackages returns the sorted set of package directories
// (relative to root) whose non-test files import the neo4j driver.
func driverImportingPackages(t *testing.T, root string, files []string) []string {
	t.Helper()
	set := map[string]bool{}
	for _, path := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(p, neo4jDriverImport) {
				rel, _ := filepath.Rel(root, filepath.Dir(path))
				set[filepath.ToSlash(rel)] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for pkg := range set {
		out = append(out, pkg)
	}
	sort.Strings(out)
	return out
}

// driverSurface is what one source file does with the driver packages.
type driverSurface struct {
	// hits are violations: a selector outside the allowlist, a dot or blank
	// import, or a SessionConfig literal that is not explicitly read mode.
	hits []string
	// methodHits are write or transaction verbs reached as methods, or
	// methods outside allowedDriverMethods on a driver, session, or result
	// value. They are only enforced for the graphread package.
	methodHits []string
	// methodCalls counts allowlisted method calls on driver values.
	methodCalls map[string]int
	// sessionLiterals counts neo4j.SessionConfig composite literals.
	sessionLiterals int
	// newSessionCalls counts calls whose selector name is NewSession.
	newSessionCalls int
}

// scanDriverSurface inspects src on the AST (comments and strings never
// count) and reports how it uses the driver import(s).
func scanDriverSurface(t *testing.T, name, src string) driverSurface {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	var out driverSurface
	qualifiers := map[string]bool{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if !strings.HasPrefix(p, neo4jDriverImport) {
			continue
		}
		local := path.Base(p)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == "." || local == "_" {
			out.hits = append(out.hits, name+": "+local+" import of the driver")
			continue
		}
		qualifiers[local] = true
	}
	isDriverSel := func(n ast.Node) (*ast.SelectorExpr, bool) {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return nil, false
		}
		id, ok := sel.X.(*ast.Ident)
		return sel, ok && qualifiers[id.Name]
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.SelectorExpr:
			if sel, ok := isDriverSel(v); ok && !allowedDriverSelectors[sel.Sel.Name] {
				out.hits = append(out.hits, name+": driver selector "+sel.Sel.Name+" is not allowlisted")
			}
		case *ast.CallExpr:
			if sel, ok := v.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "NewSession" {
				out.newSessionCalls++
			}
		case *ast.CompositeLit:
			sel, ok := isDriverSel(v.Type)
			if !ok || sel.Sel.Name != "SessionConfig" {
				return true
			}
			out.sessionLiterals++
			if !setsReadAccessMode(v, isDriverSel) {
				out.hits = append(out.hits, name+": SessionConfig literal does not set AccessMode: AccessModeRead")
			}
		}
		return true
	})
	out.methodHits, out.methodCalls = scanDriverMethods(name, f, qualifiers)
	return out
}

// setsReadAccessMode reports whether lit has a keyed AccessMode element
// whose value is the driver's AccessModeRead.
func setsReadAccessMode(lit *ast.CompositeLit, isDriverSel func(ast.Node) (*ast.SelectorExpr, bool)) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "AccessMode" {
			continue
		}
		sel, ok := isDriverSel(kv.Value)
		return ok && sel.Sel.Name == "AccessModeRead"
	}
	return false
}

// TestGuard_OnlyOnePackageImportsTheDriver pins control (c): the driver
// is confined to a single non-test package.
func TestGuard_OnlyOnePackageImportsTheDriver(t *testing.T) {
	t.Parallel()

	root := moduleRoot(t)
	got := driverImportingPackages(t, root, nonTestGoFiles(t, root))
	if len(got) != 1 || got[0] != loneDriverImporter {
		t.Fatalf("driver importers = %v, want exactly [%s]", got, loneDriverImporter)
	}
}

// TestGuard_DriverImportIsConfinedToOneFile pins that, inside the lone
// package, the driver import sits in driver.go only.
func TestGuard_DriverImportIsConfinedToOneFile(t *testing.T) {
	t.Parallel()

	root := moduleRoot(t)
	var importers []string
	for _, path := range nonTestGoFiles(t, root) {
		if filepath.Base(filepath.Dir(path)) != "graphread" {
			continue
		}
		if len(driverImportingPackages(t, filepath.Dir(path), []string{path})) > 0 {
			importers = append(importers, filepath.Base(path))
		}
	}
	if len(importers) != 1 || importers[0] != "driver.go" {
		t.Fatalf("driver-importing files = %v, want exactly [driver.go]", importers)
	}
}

// TestGuard_DriverSurfaceIsTheReadOnlyAllowlist pins control (c): every
// driver package member non-test code touches is in the closed allowlist,
// there is exactly one SessionConfig literal and it is explicitly read mode,
// and there is exactly one NewSession call site. In the graphread package it
// also refuses write or transaction verbs reached as methods (ExecuteWrite,
// BeginTransaction, Query*, ...) and any method outside Run, Close, Collect,
// NewSession on a driver, session, or result value. The method check is
// name-based per file and scoped to graphread so unrelated stdlib calls
// elsewhere in the module are not judged.
func TestGuard_DriverSurfaceIsTheReadOnlyAllowlist(t *testing.T) {
	t.Parallel()

	root := moduleRoot(t)
	var literals, calls int
	for _, file := range nonTestGoFiles(t, root) {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		surface := scanDriverSurface(t, file, string(src))
		if len(surface.hits) > 0 {
			t.Fatalf("driver surface outside the read-only allowlist: %v", surface.hits)
		}
		if filepath.ToSlash(filepath.Dir(file)) == filepath.ToSlash(filepath.Join(root, loneDriverImporter)) && len(surface.methodHits) > 0 {
			t.Fatalf("driver methods outside the read-only allowlist: %v", surface.methodHits)
		}
		literals += surface.sessionLiterals
		calls += surface.newSessionCalls
	}
	if literals != 1 {
		t.Fatalf("SessionConfig literals in non-test code = %d, want exactly 1", literals)
	}
	if calls != 1 {
		t.Fatalf("NewSession call sites in non-test code = %d, want exactly 1", calls)
	}
}

// TestGuard_ScannersGoRedOnViolations proves the guards bite on the
// write-capable surfaces a deny-list misses, while the shipped driver.go
// and a comment that merely names banned identifiers pass.
func TestGuard_ScannersGoRedOnViolations(t *testing.T) {
	t.Parallel()

	const head = "package x\n\nimport \"github.com/neo4j/neo4j-go-driver/v5/neo4j\"\n\n"
	violations := map[string]string{
		"zero-value SessionConfig is write mode": head + `func f(d neo4j.DriverWithContext) { _ = d.NewSession(nil, neo4j.SessionConfig{DatabaseName: "x"}) }`,
		"empty SessionConfig":                    head + `func f(d neo4j.DriverWithContext) { _ = d.NewSession(nil, neo4j.SessionConfig{}) }`,
		"unkeyed SessionConfig":                  head + `var c = neo4j.SessionConfig{0}`,
		"explicit write mode":                    head + `var c = neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite}`,
		"ExecuteQuery":                           head + `func f(d neo4j.DriverWithContext) { _, _ = neo4j.ExecuteQuery[any](nil, d, "CREATE ()", nil, nil) }`,
		"legacy NewDriver":                       head + `func f() { _, _ = neo4j.NewDriver("x", nil); _ = neo4j.WriteTransaction }`,
		"session.ExecuteWrite":                   head + `func f(s neo4j.SessionWithContext) { _, _ = s.ExecuteWrite(nil, nil) }`,
		"session.ExecuteRead":                    head + `func f(s neo4j.SessionWithContext) { _, _ = s.ExecuteRead(nil, nil) }`,
		"session.BeginTransaction":               head + `func f(s neo4j.SessionWithContext) { _, _ = s.BeginTransaction(nil) }`,
		"chained NewSession.ExecuteWrite":        head + `func f(d neo4j.DriverWithContext) { _, _ = d.NewSession(nil, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead}).ExecuteWrite(nil, nil) }`,
		"inferred session.ExecuteWrite":          head + `func f(d neo4j.DriverWithContext) { s := d.NewSession(nil, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead}); _, _ = s.ExecuteWrite(nil, nil) }`,
		"field session non-allowlisted method":   head + `type t struct{ s neo4j.SessionWithContext }; func (x t) f() { _ = x.s.LastBookmarks() }`,
		"driver ExecuteQueryBookmarkManager":     head + `func f(d neo4j.DriverWithContext) { _ = d.ExecuteQueryBookmarkManager() }`,
		"any-receiver Query method":              "package x\n\nfunc f(x interface{ QueryRow() }) { x.QueryRow() }",
		"dot import":                             "package x\n\nimport . \"github.com/neo4j/neo4j-go-driver/v5/neo4j\"\n",
	}
	for name, src := range violations {
		if got := scanDriverSurface(t, "bad.go", src); len(got.hits)+len(got.methodHits) == 0 {
			t.Errorf("%s: scanner found no violation in %q", name, src)
		}
	}

	second := head + `func f(d neo4j.DriverWithContext) {
	c := neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead}
	_ = d.NewSession(nil, c)
	_ = d.NewSession(nil, c)
}
`
	if got := scanDriverSurface(t, "second.go", second); len(got.hits) != 0 || got.newSessionCalls != 2 {
		t.Errorf("second NewSession: hits=%v calls=%d, want no hits and 2 calls (the count guard catches it)", got.hits, got.newSessionCalls)
	}

	shipped, err := os.ReadFile("driver.go")
	if err != nil {
		t.Fatalf("read driver.go: %v", err)
	}
	if got := scanDriverSurface(t, "driver.go", string(shipped)); len(got.hits)+len(got.methodHits) != 0 || got.sessionLiterals != 1 || got.newSessionCalls != 1 {
		t.Errorf("shipped driver.go: hits=%v method hits=%v literals=%d calls=%d, want clean with 1 literal and 1 call", got.hits, got.methodHits, got.sessionLiterals, got.newSessionCalls)
	} else if want := map[string]int{"NewSession": 1, "Run": 1, "Close": 2, "Collect": 1}; !reflect.DeepEqual(got.methodCalls, want) {
		t.Errorf("shipped driver.go driver-value method calls = %v, want %v", got.methodCalls, want)
	}

	benign := "package x\n\n// AccessModeWrite, ExecuteWrite and BeginTransaction are banned here.\nvar s = \"ExecuteWrite\"\n"
	if got := scanDriverSurface(t, "benign.go", benign); len(got.hits)+len(got.methodHits) != 0 {
		t.Errorf("comment/string mentions flagged: %v", got.hits)
	}

	dir := t.TempDir()
	other := filepath.Join(dir, "other", "o.go")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(violations["explicit write mode"]), 0o600); err != nil {
		t.Fatal(err)
	}
	got := driverImportingPackages(t, dir, []string{other})
	if len(got) != 1 || got[0] != "other" {
		t.Fatalf("second importer = %v, want [other]", got)
	}
}
