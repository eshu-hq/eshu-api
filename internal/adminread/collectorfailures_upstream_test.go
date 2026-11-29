// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Pinned core copies at eshu 826eb8b9d2 (gated by
// scripts/parity.d/admin-322-collector-failures.sh).
const (
	failuresUpstreamList   = "../../contracts/upstream/collector_terminal_failure_list.go"
	failuresUpstreamStatus = "../../contracts/upstream/workflow_terminal_failure_status.go"
	failuresUpstreamDoc    = "../../contracts/upstream/terminal-failure-acknowledgement.md"
)

// upstreamConsts evaluates every top-level string or int constant of the
// files, following core's `literal + name + literal` concatenation.
func upstreamConsts(t *testing.T, paths ...string) map[string]string {
	t.Helper()
	exprs := map[string]ast.Expr{}
	for _, path := range paths {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(path), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						exprs[name.Name] = vs.Values[i]
					}
				}
			}
		}
	}
	var eval func(ast.Expr) (string, bool)
	eval = func(expr ast.Expr) (string, bool) {
		switch x := expr.(type) {
		case *ast.BasicLit:
			if x.Kind == token.INT {
				return x.Value, true
			}
			value, err := strconv.Unquote(x.Value)
			return value, err == nil
		case *ast.Ident:
			if e, ok := exprs[x.Name]; ok {
				return eval(e)
			}
		case *ast.BinaryExpr:
			if x.Op == token.ADD {
				left, ok1 := eval(x.X)
				right, ok2 := eval(x.Y)
				return left + right, ok1 && ok2
			}
		}
		return "", false
	}
	out := map[string]string{}
	for name, expr := range exprs {
		if value, ok := eval(expr); ok {
			out[name] = value
		}
	}
	return out
}

// sqlFences returns the ```sql blocks of the pinned core doc.
func sqlFences(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(failuresUpstreamDoc))
	if err != nil {
		t.Fatalf("read core doc: %v", err)
	}
	var out []string
	rest := string(raw)
	for {
		start := strings.Index(rest, "```sql\n")
		if start < 0 {
			return out
		}
		rest = rest[start+len("```sql\n"):]
		end := strings.Index(rest, "```")
		if end < 0 {
			t.Fatal("unterminated sql fence in core doc")
		}
		out = append(out, rest[:end])
		rest = rest[end+3:]
	}
}

// collapse folds every whitespace run to one space.
func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// TestCollectorFailuresSQLMatchesUpstream requires the three list SQL
// constants and both limits to equal core after evaluating core's
// string concatenation.
func TestCollectorFailuresSQLMatchesUpstream(t *testing.T) {
	t.Parallel()

	core := upstreamConsts(t, failuresUpstreamList, failuresUpstreamStatus)
	for name, local := range map[string]string{
		"terminalFailureListQuery":          terminalFailureListQuery,
		"workflowTerminalFailureResolvedBy": workflowTerminalFailureResolvedBy,
		"workflowTerminalFailureAckCovers":  workflowTerminalFailureAckCovers,
		"defaultTerminalFailureListLimit":   strconv.Itoa(defaultTerminalFailureListLimit),
		"maxTerminalFailureListLimit":       strconv.Itoa(maxTerminalFailureListLimit),
	} {
		want, ok := core[name]
		if !ok {
			t.Errorf("core copy has no constant %s", name)
			continue
		}
		if local != want {
			t.Errorf("%s drifted from core:\n got %q\nwant %q", name, local, want)
		}
	}
}

// TestCollectorFailuresInstanceReadAndGrantsMatchUpstream requires the
// instance read to equal core's documented reference read byte for
// byte, the grant manifest to equal core's three column GRANTs, and the
// package doc to carry each grant.
func TestCollectorFailuresInstanceReadAndGrantsMatchUpstream(t *testing.T) {
	t.Parallel()

	var grants, instanceRead string
	for _, fence := range sqlFences(t) {
		switch {
		case strings.HasPrefix(fence, "GRANT "):
			grants = fence
		case strings.Contains(fence, "FROM collector_instances"):
			instanceRead = fence
		}
	}
	if want := strings.TrimSuffix(instanceRead, "\n"); collectorInstanceProjectionQuery != want {
		t.Errorf("collectorInstanceProjectionQuery = %q\nwant core %q", collectorInstanceProjectionQuery, want)
	}
	var want []string
	for _, stmt := range strings.Split(grants, ";") {
		if stmt = collapse(stmt); stmt != "" {
			want = append(want, stmt)
		}
	}
	if !slices.Equal(CollectorFailuresGrants, want) {
		t.Errorf("CollectorFailuresGrants = %q\nwant core %q", CollectorFailuresGrants, want)
	}

	file, err := parser.ParseFile(token.NewFileSet(), "adminread.go", nil, parser.ParseComments|parser.PackageClauseOnly)
	if err != nil {
		t.Fatal(err)
	}
	doc := collapse(file.Doc.Text())
	for _, grant := range CollectorFailuresGrants {
		if !strings.Contains(doc, grant+";") {
			t.Errorf("package doc does not carry %q", grant)
		}
	}
	for _, column := range []string{"configuration", "last_failure_message", "reason"} {
		for _, grant := range CollectorFailuresGrants {
			if strings.Contains(grant, column) {
				t.Errorf("grant %q names %s", grant, column)
			}
		}
	}
}
