// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package invariant

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// invariantImportPath is the module path production code imports to reach
// the Always/Never assertions. The scan resolves the local binding per
// file, so an aliased import (inv "…/invariant") is checked the same way.
const invariantImportPath = "github.com/eshu-hq/eshu-api/internal/invariant"

// invariantRepoRoot is the repository root relative to this package
// directory, mirroring the repoRoot constant in go/internal/invariants.
const invariantRepoRoot = "../.."

// unwrapInvariantParen strips parenthesized expressions, so a parenthesized
// callee ((invariant.Always)(ok, NameX)) and a parenthesized name argument
// (invariant.Always(ok, (NameX))) are judged by the node underneath.
func unwrapInvariantParen(e ast.Expr) ast.Expr {
	for {
		paren, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = paren.X
	}
}

// invariantVerb reports whether name is one of the assertion verbs the scan
// tracks.
func invariantVerb(name string) bool {
	return name == "Always" || name == "Never" || name == "Name"
}

// invariantCallsiteProblems scans the non-test Go files under <root>/go and
// reports every call that breaks the closed Name set. The scan is an
// allowlist: an invariant.Always/Never name argument is clean only when it
// is a SelectorExpr <bound-invariant-pkg>.<Ident> whose identifier is in
// allowed (the constant identifiers declared in go/internal/invariant), or
// — in a dot-imported file only — a bare identifier in allowed. Every other
// form is a finding: a raw literal, an Ident (a typed or untyped const, a
// var, a wrapper parameter), a BinaryExpr concatenation, a CallExpr
// (including alias-type conversions), a selector on another package, an
// undeclared invariant selector, and an invariant.Name(...) conversion (any
// argument — a name must be a Name constant, never a conversion). A bound
// Always/Never/Name selector that is not directly the Fun of a call is a
// finding too: it takes the function value for an aliased call that would
// otherwise pass any name.
//
// Files under go/internal/invariant itself are exempt: that package declares
// the type, so package-internal wrappers stay legal. The exemption is the
// exact directory only — a subpackage of go/internal/invariant is scanned.
// Test files are exempt: they legitimately convert Name("invariant.test_*")
// probes.
//
// It also returns the set of allowed identifier names observed as call-site
// arguments, so the repo-wide test fails closed on set equality instead of
// passing over an empty tree.
func invariantCallsiteProblems(root string, allowed map[string]bool) (findings []string, used map[string]bool, err error) {
	used = map[string]bool{}
	goRoot := root
	err = filepath.WalkDir(goRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if path != goRoot && (name == "testdata" || name == "vendor" || name == "node_modules" || name == "contracts" || name == "coreserveconsumer" || name == "tools" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if pathpkg.Dir(rel) == "internal/invariant" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(raw, []byte("invariant")) {
			return nil
		}
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, path, raw, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		bound := map[string]bool{}
		dotImport := false
		for _, spec := range parsed.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return fmt.Errorf("%s: unquote import: %w", rel, err)
			}
			if imp != invariantImportPath {
				continue
			}
			switch {
			case spec.Name == nil:
				bound["invariant"] = true
			case spec.Name.Name == ".":
				dotImport = true
			case spec.Name.Name == "_":
				// Side-effect import: no callable binding.
			default:
				bound[spec.Name.Name] = true
			}
		}
		if len(bound) == 0 && !dotImport {
			return nil
		}
		at := func(pos token.Pos) string {
			return fmt.Sprintf("%s:%d", rel, fset.Position(pos).Line)
		}
		// callFuns holds the (parentheses-unwrapped) Fun nodes of every
		// recognized bound call, so the alias pass below does not re-flag a
		// Fun — including the Fun of a call that is itself flagged for its
		// argument. selIdents holds SelectorExpr Sel identifiers so the
		// dot-import alias pass does not mistake other.Always for a use of
		// a dot-imported verb.
		callFuns := map[ast.Node]bool{}
		selIdents := map[ast.Node]bool{}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				selIdents[sel.Sel] = true
				return true
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fun := unwrapInvariantParen(call.Fun)
			pkg, verb, dot := "", "", false
			if sel, ok := fun.(*ast.SelectorExpr); ok {
				id, ok := sel.X.(*ast.Ident)
				if !ok || !bound[id.Name] || !invariantVerb(sel.Sel.Name) {
					return true
				}
				pkg, verb = id.Name, sel.Sel.Name
			} else if id, ok := fun.(*ast.Ident); ok && dotImport && invariantVerb(id.Name) {
				verb, dot = id.Name, true
			} else {
				return true
			}
			callFuns[fun] = true
			callee := verb
			if !dot {
				callee = pkg + "." + verb
			}
			if verb == "Name" {
				if dot {
					findings = append(findings, fmt.Sprintf("%s calls Name(...) conversion; pass a Name constant (NameX), never a conversion", at(call.Pos())))
				} else {
					findings = append(findings, fmt.Sprintf("%s calls %s.Name(...) conversion; pass a Name constant (NameX), never a conversion", at(call.Pos()), pkg))
				}
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			arg := unwrapInvariantParen(call.Args[1])
			switch arg := arg.(type) {
			case *ast.SelectorExpr:
				if dot {
					findings = append(findings, fmt.Sprintf("%s passes selector to %s; pass a Name constant declared in go/internal/invariant (NameX)", at(arg.Pos()), callee))
					return true
				}
				qual, ok := arg.X.(*ast.Ident)
				if !ok || !bound[qual.Name] {
					findings = append(findings, fmt.Sprintf("%s passes selector %q from another package to %s; pass a Name constant declared in go/internal/invariant (NameX)", at(arg.Pos()), selectorText(arg), callee))
					return true
				}
				if !allowed[arg.Sel.Name] {
					findings = append(findings, fmt.Sprintf("%s passes undeclared invariant name %q to %s; pass a Name constant declared in go/internal/invariant (NameX)", at(arg.Pos()), arg.Sel.Name, callee))
					return true
				}
				used[arg.Sel.Name] = true
			case *ast.Ident:
				if dot && allowed[arg.Name] {
					used[arg.Name] = true
					return true
				}
				findings = append(findings, fmt.Sprintf("%s passes identifier %q to %s; pass a Name constant declared in go/internal/invariant (NameX), never a const, var, or parameter", at(arg.Pos()), arg.Name, callee))
			case *ast.BasicLit:
				if arg.Kind == token.STRING {
					findings = append(findings, fmt.Sprintf("%s passes raw string literal %s to %s; pass a Name constant declared in go/internal/invariant (NameX)", at(arg.Pos()), arg.Value, callee))
				} else {
					findings = append(findings, fmt.Sprintf("%s passes raw literal %s to %s; pass a Name constant declared in go/internal/invariant (NameX)", at(arg.Pos()), arg.Value, callee))
				}
			case *ast.BinaryExpr:
				findings = append(findings, fmt.Sprintf("%s passes binary expression to %s; pass a Name constant declared in go/internal/invariant (NameX), never a concatenation", at(arg.Pos()), callee))
			case *ast.CallExpr:
				findings = append(findings, fmt.Sprintf("%s passes call expression to %s; pass a Name constant declared in go/internal/invariant (NameX), never a conversion", at(arg.Pos()), callee))
			default:
				findings = append(findings, fmt.Sprintf("%s passes name argument of type %T to %s; pass a Name constant declared in go/internal/invariant (NameX)", at(arg.Pos()), arg, callee))
			}
			return true
		})
		// typeSels holds the SelectorExpr nodes that sit in type positions
		// (parameter/result/field types, annotated var types, type names,
		// type assertions): a `bound.Name` reference there names the
		// assertion-name type and emits no label, so it is not a
		// function-value alias. Always/Never have no type-position use
		// and stay flagged wherever they appear as values.
		typeSels := map[ast.Node]bool{}
		markTypeSels := func(typ ast.Expr) {
			if typ == nil {
				return
			}
			ast.Inspect(typ, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					typeSels[sel] = true
				}
				return true
			})
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.Field:
				markTypeSels(v.Type)
			case *ast.ValueSpec:
				markTypeSels(v.Type)
			case *ast.TypeSpec:
				markTypeSels(v.Type)
			case *ast.TypeAssertExpr:
				markTypeSels(v.Type)
			case *ast.TypeSwitchStmt:
				// Case lists in a type switch are types, unlike the
				// value expressions in a regular switch.
				for _, stmt := range v.Body.List {
					if clause, ok := stmt.(*ast.CaseClause); ok {
						for _, typ := range clause.List {
							markTypeSels(typ)
						}
					}
				}
			}
			return true
		})
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.SelectorExpr:
				id, ok := v.X.(*ast.Ident)
				if !ok || !bound[id.Name] || !invariantVerb(v.Sel.Name) {
					return true
				}
				if callFuns[v] {
					return true
				}
				if v.Sel.Name == "Name" {
					if typeSels[v] {
						// A Name type reference alone emits no label.
						return true
					}
					findings = append(findings, fmt.Sprintf("%s takes function value of %s.Name; pass a Name constant declared in go/internal/invariant (NameX) instead of aliasing the conversion", at(v.Pos()), id.Name))
					return true
				}
				findings = append(findings, fmt.Sprintf("%s takes function value of %s.%s; call %s.%s(cond, NameX) directly instead of aliasing it", at(v.Pos()), id.Name, v.Sel.Name, id.Name, v.Sel.Name))
			case *ast.Ident:
				// Bare Always/Never in a dot-imported file: the only legal
				// use is directly as a call Fun. (Bare Name is skipped here:
				// it also appears in type positions such as `var x Name`.)
				// Sel identifiers are skipped so other.Always is not mistaken
				// for a dot-imported verb. A dot-imported file that declares
				// its own Always/Never symbol would be flagged here; no such
				// file exists, and shadowing the assertion verbs is banned by
				// the same reasoning as the alias ban.
				if !dotImport || !invariantVerb(v.Name) || v.Name == "Name" {
					return true
				}
				if callFuns[v] || selIdents[v] {
					return true
				}
				findings = append(findings, fmt.Sprintf("%s takes function value of %s; call %s(cond, NameX) directly instead of aliasing it", at(v.Pos()), v.Name, v.Name))
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	slices.Sort(findings)
	return findings, used, nil
}

// selectorText renders a selector argument for a finding without resolving
// types; it falls back to the selector name when the qualifier is complex.
func selectorText(sel *ast.SelectorExpr) string {
	if id, ok := sel.X.(*ast.Ident); ok {
		return id.Name + "." + sel.Sel.Name
	}
	return sel.Sel.Name
}

// writeInvariantTree writes a throwaway module subtree and returns its root,
// mirroring the writeTree helper in go/internal/invariants without importing
// it (this package stays standard-library-only).
func writeInvariantTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// invariantFixtureAllowed builds the allowed identifier set for fixtures.
func invariantFixtureAllowed(names ...string) map[string]bool {
	allowed := map[string]bool{}
	for _, name := range names {
		allowed[name] = true
	}
	return allowed
}
