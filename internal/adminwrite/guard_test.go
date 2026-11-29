// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGuardNonTestSourcesAreStatementFree scans every non-test file in the
// package: no statement execution call, no statement word in any string
// literal, no EnsureSchema identifier, and only allowlisted imports. The
// package configures and opens pools; the stores run statements. A leaf
// that needs more extends the allowlists here under review.
func TestGuardNonTestSourcesAreStatementFree(t *testing.T) {
	files, err := filepath.Glob("*.go")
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
	if scanned < 6 {
		t.Fatalf("scanned %d non-test files, want the whole package", scanned)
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
