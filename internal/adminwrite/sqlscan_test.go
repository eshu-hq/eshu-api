// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"unicode"
)

// sqlVerbs is the closed set of statement words no string literal in this
// package may contain. REINDEX is deliberately absent: reindex is an
// operation name. Underscore counts as a letter, so env names and operation
// names are single tokens and never match.
var sqlVerbs = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"MERGE": true, "TRUNCATE": true, "CREATE": true, "ALTER": true,
	"DROP": true, "GRANT": true, "REVOKE": true, "LOCK": true, "SET": true,
	"COPY": true, "CALL": true,
}

// bannedCalls are the selector names that execute a statement. A call to
// any of them in non-test code means this package started doing the stores'
// job.
var bannedCalls = map[string]bool{
	"Exec": true, "ExecContext": true, "Query": true, "QueryContext": true,
	"QueryRow": true, "QueryRowContext": true, "Prepare": true,
	"PrepareContext": true, "Begin": true, "BeginTx": true,
	"SendBatch": true, "CopyFrom": true,
}

// allowedImports is the closed non-standard-library import set.
var allowedImports = map[string]bool{
	"github.com/jackc/pgx/v5":                         true,
	"github.com/jackc/pgx/v5/pgconn":                  true,
	"github.com/jackc/pgx/v5/stdlib":                  true,
	"github.com/eshu-hq/eshu-api/internal/poolbudget": true,
	// authwrite (scanned by the same guard) imports this package for
	// the shared primary pin.
	"github.com/eshu-hq/eshu-api/internal/adminwrite": true,
}

// sqlTokens splits a literal into letter-and-underscore tokens.
func sqlTokens(lit string) []string {
	return strings.FieldsFunc(lit, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' })
}

// scanSource parses one non-test file and returns its guard findings.
func scanSource(name, src string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var findings []string
	report := func(pos token.Pos, msg string) {
		findings = append(findings, fset.Position(pos).String()+": "+msg)
	}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") && !allowedImports[path] {
			report(imp.Pos(), "import not allowlisted: "+path)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false // import paths are not statement text
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			lit, err := strconv.Unquote(n.Value)
			if err != nil {
				lit = n.Value
			}
			for _, tok := range sqlTokens(lit) {
				if sqlVerbs[strings.ToUpper(tok)] {
					report(n.Pos(), "string literal contains statement word "+strconv.Quote(tok))
				}
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && bannedCalls[sel.Sel.Name] {
				report(n.Pos(), "statement execution call "+sel.Sel.Name)
			}
		case *ast.Ident:
			if n.Name == "EnsureSchema" {
				report(n.Pos(), "identifier EnsureSchema is banned")
			}
		}
		return true
	})
	return findings, nil
}
