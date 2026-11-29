// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// liveEnvOwners parses src without comments and returns, in source order, the
// top-level declaration that encloses each string literal naming env: the
// function name, "(method) Name" for a method, or "" when the literal sits
// outside every function body (a package-level var or const, or a func
// literal assigned at package level). Comments never count, and a file that
// does not parse is an error rather than a silent pass.
func liveEnvOwners(path string, src []byte, env string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var owners []string
	for _, decl := range file.Decls {
		owner := ""
		if fd, ok := decl.(*ast.FuncDecl); ok {
			owner = fd.Name.Name
			if fd.Recv != nil {
				owner = "(method) " + owner
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.Contains(lit.Value, env) {
				owners = append(owners, owner)
			}
			return true
		})
	}
	return owners, nil
}
