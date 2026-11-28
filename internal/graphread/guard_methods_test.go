// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"go/ast"
	"strings"
)

// allowedDriverMethods is the closed set of methods non-test code may call
// on a driver, session, or result value. Write and transaction verbs
// (ExecuteWrite, BeginTransaction, ...) are methods, not package members,
// so the package-qualifier allowlist cannot see them.
var allowedDriverMethods = map[string]bool{
	"Run":        true,
	"Close":      true,
	"Collect":    true,
	"NewSession": true,
}

// bannedMethodNames are write or transaction verbs refused on any receiver
// in the graphread package, whatever the receiver's static type.
var bannedMethodNames = map[string]bool{
	"ExecuteWrite":                true,
	"ExecuteRead":                 true,
	"BeginTransaction":            true,
	"ExecuteQuery":                true,
	"ExecuteQueryBookmarkManager": true,
}

// driverTypeNames are the driver types whose values the method check follows.
var driverTypeNames = map[string]bool{
	"DriverWithContext":  true,
	"SessionWithContext": true,
	"ResultWithContext":  true,
}

// driverHolder returns a predicate reporting whether an expression in f
// holds a driver, session, or result value, over the identifiers
// (variables, parameters, struct fields) that do. The match is
// by name, per file: either the declared type is a driver type, or the value
// comes from NewDriverWithContext, NewSession, or Run on a driver value, or
// is a copy of one. Files are small and the driver import is confined to
// one, so a name-level over-approximation fails closed.
func driverHolder(f *ast.File, qualifiers map[string]bool) func(ast.Expr) bool {
	names := map[string]bool{}
	isDriverType := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && qualifiers[id.Name] && driverTypeNames[sel.Sel.Name]
	}
	var holds func(e ast.Expr) bool
	holds = func(e ast.Expr) bool {
		switch v := e.(type) {
		case *ast.ParenExpr:
			return holds(v.X)
		case *ast.StarExpr:
			return holds(v.X)
		case *ast.Ident:
			return names[v.Name]
		case *ast.SelectorExpr:
			if id, ok := v.X.(*ast.Ident); ok && qualifiers[id.Name] {
				return false
			}
			return names[v.Sel.Name]
		case *ast.CallExpr:
			sel, ok := v.Fun.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			if id, ok := sel.X.(*ast.Ident); ok && qualifiers[id.Name] {
				return sel.Sel.Name == "NewDriverWithContext"
			}
			return (sel.Sel.Name == "NewSession" || sel.Sel.Name == "Run") && holds(sel.X)
		}
		return false
	}
	for changed := true; changed; {
		changed = false
		mark := func(id *ast.Ident) {
			if id != nil && id.Name != "_" && !names[id.Name] {
				names[id.Name] = true
				changed = true
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.Field:
				if isDriverType(v.Type) {
					for _, id := range v.Names {
						mark(id)
					}
				}
			case *ast.ValueSpec:
				if v.Type != nil && isDriverType(v.Type) {
					for _, id := range v.Names {
						mark(id)
					}
				}
			case *ast.AssignStmt:
				if len(v.Rhs) >= 1 && len(v.Lhs) >= 1 && holds(v.Rhs[0]) {
					if id, ok := v.Lhs[0].(*ast.Ident); ok {
						mark(id)
					}
				}
			}
			return true
		})
	}
	return holds
}

// scanDriverMethods flags method selectors that reach a write or
// transaction verb: any banned verb or Query* name on any receiver, and any
// method outside allowedDriverMethods on a value that holds a driver,
// session, or result. It also counts the allowlisted driver-value calls.
func scanDriverMethods(name string, f *ast.File, qualifiers map[string]bool) (hits []string, calls map[string]int) {
	calls = map[string]int{}
	holds := driverHolder(f, qualifiers)
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && qualifiers[id.Name] {
			return true // package members are the selector allowlist's job
		}
		method := sel.Sel.Name
		switch {
		case bannedMethodNames[method] || strings.HasPrefix(method, "Query"):
			hits = append(hits, name+": method "+method+" is a write or transaction verb")
		case holds(sel.X):
			if allowedDriverMethods[method] {
				calls[method]++
			} else {
				hits = append(hits, name+": driver value method "+method+" is not allowlisted")
			}
		}
		return true
	})
	return hits, calls
}
