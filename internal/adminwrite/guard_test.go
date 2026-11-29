// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestGuardNonTestSourcesAreStatementFree scans every non-test file in the
// package and in its sibling ../authwrite (eshu-hq/eshu-api#512), which
// opens its pools through OpenPinned: no statement execution call, no
// statement word in any string literal, no EnsureSchema identifier, and
// only allowlisted imports. Both packages configure and open pools; the
// stores run statements. A leaf that needs more extends the allowlists
// here under review.
func TestGuardNonTestSourcesAreStatementFree(t *testing.T) {
	for pattern, minFiles := range map[string]int{"*.go": 7, "../authwrite/*.go": 5} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		scanned := 0
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			findings, err := scanSource(name, string(src))
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, f := range findings {
				t.Errorf("guard: %s", f)
			}
			scanned++
		}
		if scanned < minFiles {
			t.Fatalf("%s: scanned %d non-test files, want the whole package (at least %d)", pattern, scanned, minFiles)
		}
	}
}

func TestGuardFileSizeCap(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(src), "\n"); n > 500 {
			t.Errorf("%s has %d lines, cap is 500", name, n)
		}
	}
}

func TestScanSourceFindings(t *testing.T) {
	const head = "package p\n"
	bad := map[string]string{
		"insert literal":  head + `const s = "INSERT INTO t"`,
		"update literal":  head + "const s = `update t set x`",
		"lone set":        head + `const s = "set"`,
		"mixed case verb": head + `var s = "Drop table"`,
		"exec call":       head + "func f(db D) { db.ExecContext(nil, \"x\") }",
		"query row call":  head + "func f(db D) { db.QueryRow(\"x\") }",
		"ensure schema":   head + "func EnsureSchema() {}",
		"core import":     head + `import _ "github.com/eshu-hq/eshu/go/coreserve"`,
		"other import":    head + `import _ "example.com/x"`,
	}
	for name, src := range bad {
		findings, err := scanSource("x.go", src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(findings) == 0 {
			t.Errorf("%s: want a finding", name)
		}
	}
	good := map[string]string{
		"unset":            head + `const s = "unset"`,
		"offset":           head + `const s = "offset"`,
		"env name":         head + `const s = "ESHU_API_ADMIN_WRITE_REINDEX_DSN"`,
		"operation name":   head + `const s = "recover_generations"`,
		"fixed text":       head + `const s = "adminwrite: %s writer connect failed (reason=%s)"`,
		"stdlib import":    head + `import _ "database/sql"`,
		"allowed import":   head + `import _ "github.com/jackc/pgx/v5/pgconn"`,
		"non call field":   head + "func f(db D) { _ = db.Exec }",
		"other method":     head + "func f(db D) { db.Stats() }",
		"import path word": head + `import _ "github.com/jackc/pgx/v5/stdlib"`,
	}
	for name, src := range good {
		findings, err := scanSource("x.go", src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(findings) != 0 {
			t.Errorf("%s: unexpected findings %v", name, findings)
		}
	}
}

func TestScanSourceParseError(t *testing.T) {
	if _, err := scanSource("x.go", "not go"); err == nil {
		t.Fatal("want a parse error")
	}
}

// adminwriteImportPath is the import path no code outside this package may
// use until a scaffold-wiring leaf adds its importer to
// allowedOutsideImporters.
const adminwriteImportPath = "github.com/eshu-hq/eshu-api/internal/adminwrite"

// allowedOutsideImporters lists repo-relative directories (slash-separated)
// that may import the package. internal/authwrite reuses the primary pin
// through OpenPinned and ConnectReason (eshu-hq/eshu-api#512) and opens
// no adminwrite pool. The S3 wiring leaf adds its importer here
// deliberately, under review.
var allowedOutsideImporters = map[string]bool{"internal/authwrite": true}

// importsPackage reports whether the Go source in src imports path. It
// parses the import block only.
func importsPackage(name, src, path string) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return false, err
	}
	for _, imp := range f.Imports {
		if got, err := strconv.Unquote(imp.Path.Value); err == nil && got == path {
			return true, nil
		}
	}
	return false, nil
}

// TestGuardNoOutsideImporters fails when any Go file outside this directory
// imports the package: nothing wires the writer pools until a later leaf
// does so on purpose.
func TestGuardNoOutsideImporters(t *testing.T) {
	pkgDir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(pkgDir, "..", ".."))
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == pkgDir || d.Name() == "vendor" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if allowedOutsideImporters[filepath.ToSlash(filepath.Dir(rel))] {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		hit, err := importsPackage(path, string(src), adminwriteImportPath)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		if hit {
			t.Errorf("%s imports %s; the writer pools are not wired yet, add the importer to allowedOutsideImporters deliberately", rel, adminwriteImportPath)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 10 {
		t.Fatalf("scanned %d outside files, want the whole repo", scanned)
	}
}

func TestImportsPackageDetectsImporter(t *testing.T) {
	const importer = "package x\n\nimport (\n\t\"fmt\"\n\taw \"" + adminwriteImportPath + "\"\n)\n"
	hit, err := importsPackage("x.go", importer, adminwriteImportPath)
	if err != nil || !hit {
		t.Fatalf("importer = (%v, %v), want (true, nil)", hit, err)
	}
	for name, src := range map[string]string{
		"no import":      "package x\n",
		"sibling path":   "package x\n\nimport _ \"" + adminwriteImportPath + "/sub\"\n",
		"other package":  "package x\n\nimport _ \"fmt\"\n",
		"path in string": "package x\n\nvar s = \"" + adminwriteImportPath + "\"\n",
	} {
		if hit, err := importsPackage("x.go", src, adminwriteImportPath); err != nil || hit {
			t.Errorf("%s = (%v, %v), want (false, nil)", name, hit, err)
		}
	}
	if _, err := importsPackage("x.go", "not go", adminwriteImportPath); err == nil {
		t.Fatal("want a parse error")
	}
}
