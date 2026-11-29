// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terminalfailure

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Derivation tests: every table, constant, and function body in this
// package is compared with the byte-pinned core copies in
// contracts/upstream (eshu 826eb8b9d2, gated by
// scripts/parity.d/admin-322-collector-failures.sh). A pin refresh that
// changes any of them fails here until the mirror moves in the same
// change.

const upstreamDir = "../../contracts/upstream"

const (
	upstreamClasses    = "status_collector_terminal_failure_classes.go"
	upstreamFailure    = "status_collector_terminal_failure.go"
	upstreamKinds      = "scope_collector_kind.go"
	upstreamWindow     = "workflow_terminal_failure_status.go"
	upstreamStatus     = "workflow_status.go"
	upstreamSchedule   = "schedule_derivation.go"
	localClassesFile   = "classes.go"
	localOperationFile = "operation.go"
	localWindowFile    = "window.go"
)

// parseGo parses one Go file without comments or object resolution, so
// the tree is acyclic and printable without positions.
func parseGo(t *testing.T, path string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(path), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return file
}

func upstream(t *testing.T, name string) *ast.File {
	t.Helper()
	return parseGo(t, filepath.Join(upstreamDir, name))
}

// values maps every top-level const and var name to its value
// expression.
func values(files ...*ast.File) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, file := range files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						out[name.Name] = vs.Values[i]
					}
				}
			}
		}
	}
	return out
}

// funcDecl returns the named top-level function.
func funcDecl(t *testing.T, file *ast.File, name string) *ast.FuncDecl {
	t.Helper()
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name {
			return fn
		}
	}
	t.Fatalf("function %s not found", name)
	return nil
}

// stripPositions zeroes every token.Pos in the tree, so printing
// depends on structure only, never on the source layout.
func stripPositions(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			stripPositions(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Field(i)
			if field.Type() == reflect.TypeFor[token.Pos]() && field.CanSet() {
				field.SetInt(0)
				continue
			}
			stripPositions(field)
		}
	case reflect.Slice:
		for i := range v.Len() {
			stripPositions(v.Index(i))
		}
	}
}

// render prints node with positions stripped.
func render(t *testing.T, node any) string {
	t.Helper()
	stripPositions(reflect.ValueOf(node))
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, token.NewFileSet(), node); err != nil {
		t.Fatalf("print: %v", err)
	}
	return buf.String()
}

// tableEval evaluates the string-table expressions core writes: string
// literals, string(scope.X) conversions, references to other tables,
// slices.Clone, and append.
type tableEval struct {
	t      *testing.T
	vals   map[string]ast.Expr
	scopes map[string]string
}

func (e tableEval) str(expr ast.Expr) string {
	e.t.Helper()
	switch x := expr.(type) {
	case *ast.BasicLit:
		value, err := strconv.Unquote(x.Value)
		if err != nil {
			e.t.Fatalf("unquote %s: %v", x.Value, err)
		}
		return value
	case *ast.Ident:
		return e.str(e.vals[x.Name])
	case *ast.CallExpr:
		if fn, ok := x.Fun.(*ast.Ident); ok && fn.Name == "string" && len(x.Args) == 1 {
			if sel, ok := x.Args[0].(*ast.SelectorExpr); ok {
				if value, ok := e.scopes[sel.Sel.Name]; ok {
					return value
				}
			}
		}
	}
	e.t.Fatalf("cannot evaluate string %T", expr)
	return ""
}

func (e tableEval) list(expr ast.Expr) []string {
	e.t.Helper()
	switch x := expr.(type) {
	case *ast.CompositeLit:
		out := make([]string, 0, len(x.Elts))
		for _, elt := range x.Elts {
			out = append(out, e.str(elt))
		}
		return out
	case *ast.Ident:
		return e.list(e.vals[x.Name])
	case *ast.CallExpr:
		switch fn := x.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "append" {
				out := slices.Clone(e.list(x.Args[0]))
				for _, arg := range x.Args[1:] {
					out = append(out, e.str(arg))
				}
				return out
			}
		case *ast.SelectorExpr:
			if fn.Sel.Name == "Clone" {
				return slices.Clone(e.list(x.Args[0]))
			}
		}
	}
	e.t.Fatalf("cannot evaluate list %T", expr)
	return nil
}

func (e tableEval) table(expr ast.Expr) map[string][]string {
	e.t.Helper()
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		e.t.Fatalf("table is %T, want a composite literal", expr)
	}
	out := map[string][]string{}
	for _, elt := range lit.Elts {
		kv := elt.(*ast.KeyValueExpr)
		out[e.str(kv.Key)] = e.list(kv.Value)
	}
	return out
}

// scopeKinds returns the core collector-kind constants by name and
// AllCollectorKinds in order.
func scopeKinds(t *testing.T) (map[string]string, []string) {
	t.Helper()
	file := upstream(t, upstreamKinds)
	consts := map[string]string{}
	for name, expr := range values(file) {
		lit, ok := expr.(*ast.BasicLit)
		if !ok {
			continue
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("unquote %s: %v", name, err)
		}
		consts[name] = value
	}
	ret := funcDecl(t, file, "AllCollectorKinds").Body.List[0].(*ast.ReturnStmt)
	var order []string
	for _, elt := range ret.Results[0].(*ast.CompositeLit).Elts {
		order = append(order, consts[elt.(*ast.Ident).Name])
	}
	return consts, order
}

// TestClassTablesMatchUpstream derives every class table and the
// first-party kind set from the pinned core copies.
func TestClassTablesMatchUpstream(t *testing.T) {
	t.Parallel()

	consts, order := scopeKinds(t)
	if !slices.Equal(collectorKinds, order) {
		t.Errorf("collectorKinds = %v\nwant core AllCollectorKinds %v", collectorKinds, order)
	}
	classes := upstream(t, upstreamClasses)
	eval := tableEval{t: t, vals: values(classes, upstream(t, upstreamFailure)), scopes: consts}
	for name, local := range map[string][]string{
		"commonFailureClasses":        commonFailureClasses,
		"registryFailureClasses":      registryFailureClasses,
		"extensionHostFailureClasses": extensionHostFailureClasses,
	} {
		if want := eval.list(eval.vals[name]); !slices.Equal(local, want) {
			t.Errorf("%s = %v\nwant %v", name, local, want)
		}
	}
	if want := eval.table(eval.vals["kindFailureClasses"]); !reflect.DeepEqual(kindFailureClasses, want) {
		t.Errorf("kindFailureClasses = %v\nwant %v", kindFailureClasses, want)
	}
	for name, local := range map[string]string{
		"ExtensionDefinedFailureToken": ExtensionDefinedFailureToken,
		"UnknownFailureToken":          UnknownFailureToken,
	} {
		if want := eval.str(eval.vals[name]); local != want {
			t.Errorf("%s = %q, want %q", name, local, want)
		}
	}
	pattern := eval.vals["extensionFailureClassPattern"].(*ast.CallExpr)
	if want := eval.str(pattern.Args[0]); extensionFailureClassPattern.String() != want {
		t.Errorf("extensionFailureClassPattern = %q, want %q", extensionFailureClassPattern.String(), want)
	}
	want := map[string]struct{}{}
	for _, kind := range order {
		want[kind] = struct{}{}
	}
	if !reflect.DeepEqual(firstPartyKinds, want) {
		t.Errorf("firstPartyKinds = %v, want %v", firstPartyKinds, want)
	}
}

// TestBoundingFunctionsMatchUpstream requires the two bounding
// functions to equal the core declarations as printed AST, with zero
// renames.
func TestBoundingFunctionsMatchUpstream(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ upstreamFile, localFile, name string }{
		{upstreamClasses, localClassesFile, "BoundedFailureClassForInstance"},
		{upstreamFailure, localOperationFile, "BoundedFailureOperation"},
	} {
		want := funcDecl(t, upstream(t, tc.upstreamFile), tc.name)
		got := funcDecl(t, parseGo(t, tc.localFile), tc.name)
		want.Doc, got.Doc = nil, nil
		if g, w := render(t, got), render(t, want); g != w {
			t.Errorf("%s drifted from core:\n got %s\nwant %s", tc.name, g, w)
		}
	}
}

// TestCutoffMatchesUpstream requires Cutoff to equal core
// terminalFailureCutoff with exactly one substitution: the core
// schedule.DefaultReconcileInterval selector reads the local
// DefaultReconcileInterval.
func TestCutoffMatchesUpstream(t *testing.T) {
	t.Parallel()

	core := funcDecl(t, upstream(t, upstreamWindow), "terminalFailureCutoff")
	local := funcDecl(t, parseGo(t, localWindowFile), "Cutoff")
	if g, w := render(t, local.Type), render(t, core.Type); g != w {
		t.Errorf("Cutoff signature = %s, want %s", g, w)
	}
	want := render(t, core.Body)
	if n := strings.Count(want, "schedule.DefaultReconcileInterval"); n != 1 {
		t.Fatalf("core cutoff names schedule.DefaultReconcileInterval %d times, want 1", n)
	}
	want = strings.Replace(want, "schedule.DefaultReconcileInterval", "DefaultReconcileInterval", 1)
	if got := render(t, local.Body); got != want {
		t.Errorf("Cutoff body drifted from core:\n got %s\nwant %s", got, want)
	}
}

// durationOf evaluates the `N * time.Unit` constant shape.
func durationOf(t *testing.T, expr ast.Expr) time.Duration {
	t.Helper()
	bin, ok := expr.(*ast.BinaryExpr)
	if !ok || bin.Op != token.MUL {
		t.Fatalf("duration %T is not N * time.Unit", expr)
	}
	n, err := strconv.Atoi(bin.X.(*ast.BasicLit).Value)
	if err != nil {
		t.Fatalf("duration factor: %v", err)
	}
	units := map[string]time.Duration{"Second": time.Second, "Minute": time.Minute, "Hour": time.Hour}
	unit, ok := units[bin.Y.(*ast.SelectorExpr).Sel.Name]
	if !ok {
		t.Fatalf("unknown duration unit")
	}
	return time.Duration(n) * unit
}

func intOf(t *testing.T, expr ast.Expr) int {
	t.Helper()
	n, err := strconv.Atoi(expr.(*ast.BasicLit).Value)
	if err != nil {
		t.Fatalf("int constant: %v", err)
	}
	return n
}

// TestWindowConstantsMatchUpstream derives the window cycles, the
// 30-minute floor, the reconcile default, and the operation length cap.
func TestWindowConstantsMatchUpstream(t *testing.T) {
	t.Parallel()

	vals := values(upstream(t, upstreamWindow), upstream(t, upstreamStatus), upstream(t, upstreamSchedule), upstream(t, upstreamFailure))
	if want := intOf(t, vals["terminalFailureWindowCycles"]); terminalFailureWindowCycles != want {
		t.Errorf("terminalFailureWindowCycles = %d, want %d", terminalFailureWindowCycles, want)
	}
	if want := intOf(t, vals["maxFailureOperationLength"]); maxFailureOperationLength != want {
		t.Errorf("maxFailureOperationLength = %d, want %d", maxFailureOperationLength, want)
	}
	for name, local := range map[string]time.Duration{
		"defaultCoordinatorRecentFailureWindow": defaultCoordinatorRecentFailureWindow,
		"DefaultReconcileInterval":              DefaultReconcileInterval,
	} {
		if want := durationOf(t, vals[name]); local != want {
			t.Errorf("%s = %v, want %v", name, local, want)
		}
	}
}
