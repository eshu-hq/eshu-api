// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/openapi/paths/status"
)

// Pinned core copies of the three status path files at eshu 1b0fb89a56
// (merge of eshu-hq/eshu#11783), gated byte-for-byte by
// scripts/check-parity.sh. The D7 fragment derives from their evaluated
// constants, not from their raw lines, because core splices the shared
// schema constants into the route entries with string concatenation.
var d7UpstreamFiles = []string{
	"../contracts/upstream/openapi_status_admin.go",
	"../contracts/upstream/openapi_status_admin_queries.go",
	"../contracts/upstream/openapi_status_admin_schemas.go",
}

// d7UpstreamConsts parses the pinned core copies and evaluates every
// top-level constant. It follows string literals, identifiers, `+`, and
// parentheses, which is the whole grammar core uses for these fragments.
// Any other expression, a constant declared twice, a constant with no
// value, or a reference to an undeclared name fails the test, so a core
// change to the splicing form cannot be evaluated silently wrong.
func d7UpstreamConsts(t *testing.T) map[string]string {
	t.Helper()

	exprs := map[string]ast.Expr{}
	for _, path := range d7UpstreamFiles {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(path), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse pinned core copy %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					t.Fatalf("%s: const spec %T is not a value spec", path, spec)
				}
				if len(vs.Values) != len(vs.Names) {
					t.Fatalf("%s: const %s has %d values for %d names", path, vs.Names[0].Name, len(vs.Values), len(vs.Names))
				}
				for i, name := range vs.Names {
					if _, dup := exprs[name.Name]; dup {
						t.Fatalf("%s: const %s declared twice across the pinned copies", path, name.Name)
					}
					exprs[name.Name] = vs.Values[i]
				}
			}
		}
	}

	var eval func(expr ast.Expr, depth int) string
	eval = func(expr ast.Expr, depth int) string {
		if depth > len(exprs) {
			t.Fatalf("constant reference cycle at %T", expr)
		}
		switch x := expr.(type) {
		case *ast.BasicLit:
			if x.Kind != token.STRING {
				t.Fatalf("non-string literal %s in a pinned fragment constant", x.Value)
			}
			value, err := strconv.Unquote(x.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", x.Value, err)
			}
			return value
		case *ast.Ident:
			ref, ok := exprs[x.Name]
			if !ok {
				t.Fatalf("pinned fragment references undeclared constant %s", x.Name)
			}
			return eval(ref, depth+1)
		case *ast.BinaryExpr:
			if x.Op != token.ADD {
				t.Fatalf("unsupported operator %s in a pinned fragment constant", x.Op)
			}
			return eval(x.X, depth) + eval(x.Y, depth)
		case *ast.ParenExpr:
			return eval(x.X, depth)
		default:
			t.Fatalf("unsupported expression %T in a pinned fragment constant", expr)
		}
		return ""
	}

	out := make(map[string]string, len(exprs))
	for name, expr := range exprs {
		out[name] = eval(expr, 0)
	}
	return out
}

// d7UpstreamEntry returns one path entry of an evaluated core fragment:
// the bytes from the `    "<path>": {` line through the first `    },`
// line after it, trailing newline included. It fails unless the opener
// occurs exactly once and a closer follows it.
func d7UpstreamEntry(t *testing.T, fragment, path string) string {
	t.Helper()

	opener := "\n    \"" + path + "\": {\n"
	if n := strings.Count(fragment, opener); n != 1 {
		t.Fatalf("pinned core fragment carries the %s opener %d times, want 1", path, n)
	}
	start := strings.Index(fragment, opener) + 1
	const closer = "\n    },\n"
	end := strings.Index(fragment[start:], closer)
	if end < 0 {
		t.Fatalf("pinned core fragment has no closer after the %s opener", path)
	}
	return fragment[start : start+end+len(closer)]
}

// TestSpec_D7FragmentMatchesPinnedCore proves the served D7 fragment is
// core's evaluated text: AdminD7 must equal, byte for byte, a newline
// plus the reindex entry of core Admin and the dead-letter, skip, and
// backfill entries of core AdminQueries, in that order. It evaluates the
// splices, so a dropped line, a changed schema constant, or a reordered
// entry fails here even when every remaining line is still verbatim.
func TestSpec_D7FragmentMatchesPinnedCore(t *testing.T) {
	t.Parallel()

	consts := d7UpstreamConsts(t)
	admin, ok := consts["Admin"]
	if !ok {
		t.Fatal("pinned core copies carry no Admin constant")
	}
	queries, ok := consts["AdminQueries"]
	if !ok {
		t.Fatal("pinned core copies carry no AdminQueries constant")
	}

	want := "\n" +
		d7UpstreamEntry(t, admin, "/api/v0/admin/reindex") +
		d7UpstreamEntry(t, queries, "/api/v0/admin/dead-letter") +
		d7UpstreamEntry(t, queries, "/api/v0/admin/skip") +
		d7UpstreamEntry(t, queries, "/api/v0/admin/backfill")

	if status.AdminD7 != want {
		t.Fatalf("status.AdminD7 drifted from the pinned core entries (%d bytes, want %d)", len(status.AdminD7), len(want))
	}
}
