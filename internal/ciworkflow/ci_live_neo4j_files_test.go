// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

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

const (
	liveNeo4jPkg    = "internal/graphread"
	liveNeo4jModule = "github.com/eshu-hq/eshu-api/"
)

// fileAccess lists the file-opening imports and os calls src makes, in
// source order. Since Wave 3C (#890), the live-neo4j lane runs on the
// run-test gate (including fixtures) because its test closure embeds
// internal/eol/snapshots/*.json, snapshots/snapshot_date, and
// frameworks/frameworks.json; this guard ensures no non-test file or
// live_test.go reads files directly and that any embed keeps live-neo4j
// on the run-test gate.
func fileAccess(path string, src []byte) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if slices.Contains([]string{"embed", "io/ioutil", "io/fs", "path/filepath"}, p) {
			found = append(found, "import "+p)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" &&
			slices.Contains([]string{"ReadFile", "Open", "OpenFile", "ReadDir", "Create", "DirFS"}, sel.Sel.Name) {
			found = append(found, "os."+sel.Sel.Name)
		}
		return true
	})
	return found, nil
}

// repoImports returns the in-module import paths (module prefix removed) src names.
func repoImports(t *testing.T, path string, src []byte) []string {
	t.Helper()

	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if rest, ok := strings.CutPrefix(p, liveNeo4jModule); ok {
			out = append(out, rest)
		}
	}
	return out
}

// TestFileAccess pins what fileAccess reports.
func TestFileAccess(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"env and strings only": {"package p\nimport (\"os\"; \"strings\")\nvar _ = strings.TrimSpace(os.Getenv(\"X\"))\n", nil},
		"os.ReadFile":          {"package p\nimport \"os\"\nvar _, _ = os.ReadFile(\"f\")\n", []string{"os.ReadFile"}},
		"os.Open":              {"package p\nimport \"os\"\nvar _, _ = os.Open(\"f\")\n", []string{"os.Open"}},
		"embed import":         {"package p\nimport _ \"embed\"\n", []string{"import embed"}},
		"filepath import":      {"package p\nimport \"path/filepath\"\nvar _ = filepath.Join\n", []string{"import path/filepath"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := fileAccess("x_test.go", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("fileAccess = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLiveNeo4jProofOpensNoFile fails when live_test.go or the non-test
// graphread closure reads files directly, or when the closure embeds files
// without live-neo4j carrying the run-test gate (needs.changes.outputs.fixtures).
// Since Wave 3C (#890), internal/graphread's test closure imports local
// internal/query/runtime/declaration -> internal/eol (which embeds
// internal/eol/snapshots/*.json, snapshots/snapshot_date, and
// frameworks/frameworks.json), so live-neo4j must stay on the run-test gate.
func TestLiveNeo4jProofOpensNoFile(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	queue := []string{liveNeo4jPkg}
	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]
		if seen[pkg] {
			continue
		}
		seen[pkg] = true
		entries, err := os.ReadDir(repoPath(pkg))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			isTest := strings.HasSuffix(name, "_test.go")
			if e.IsDir() || !strings.HasSuffix(name, ".go") || (isTest && pkg != liveNeo4jPkg) {
				continue
			}
			path := filepath.Join(pkg, name)
			src, err := os.ReadFile(repoPath(path))
			if err != nil {
				t.Fatal(err)
			}
			queue = append(queue, repoImports(t, path, src)...)
			found, err := fileAccess(path, src)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range found {
				if f == "import embed" {
					// Since Wave 3C (#890), live-neo4j runs on the run-test gate
					// (which includes fixtures), so embedded EOL data
					// (internal/eol/snapshots/*.json, snapshots/snapshot_date,
					// frameworks/frameworks.json) triggers live-neo4j honestly.
					if !strings.Contains(block(t, "live-neo4j"), "needs.changes.outputs.fixtures == 'true'") {
						t.Errorf("%s: %s: the closure embeds files, so a fixture-only change can alter the proof; move live-neo4j to the run-test gate", path, f)
					}
				}
				if name == "live_test.go" || (!isTest && strings.HasPrefix(f, "os.")) {
					t.Errorf("%s: %s: the live proof or its non-test closure reads a file, so fixture-only PRs can change it; move live-neo4j to the run-test gate", path, f)
				}
			}
		}
	}
	if len(seen) < 2 {
		t.Errorf("closure walk saw %v, want graphread and its in-repo imports", seen)
	}
}
