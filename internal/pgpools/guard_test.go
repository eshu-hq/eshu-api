// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// dmlPattern matches a SQL write statement at a word boundary in a
// Go source line. Privilege keywords inside identifiers (privInsert)
// do not match: the scan looks for statement verbs followed by INTO,
// SET, FROM, or a table-shaped token.
var dmlPattern = regexp.MustCompile(`(?i)\b(INSERT\s+INTO|UPDATE\s+\w+\s+SET|DELETE\s+FROM|CREATE\s+(TABLE|INDEX|ROLE)|DROP\s+(TABLE|INDEX|ROLE)|ALTER\s+TABLE|TRUNCATE\s+)`)

// TestGuardNoDML proves pgpools non-test sources carry no data
// manipulation: the package opens pools, renders grants, and reads
// pg_catalog (probe_*.go hold the only SELECTs). GRANT text appears
// only as generated grant vocabulary, never executed.
func TestGuardNoDML(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d)", err, len(files))
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue // comments may name privileges; they issue nothing
			}
			if dmlPattern.MatchString(line) {
				t.Errorf("%s:%d looks like a write statement: %s", f, i+1, strings.TrimSpace(line))
			}
			if strings.Contains(line, ".Exec(") || strings.Contains(line, ".ExecContext(") {
				if strings.HasPrefix(f, "span_connector") {
					continue // driver forwarding, never a statement this package issues
				}
				t.Errorf("%s:%d executes SQL outside the probe seam: %s", f, i+1, strings.TrimSpace(line))
			}
		}
		if strings.HasPrefix(f, "probe") {
			continue
		}
		if strings.Contains(string(src), "SELECT ") && !strings.Contains(string(src), "SELECT-only") && !strings.Contains(f, "doc") {
			// Grant privilege names and comments aside, statement SQL
			// lives only in probe_*.go.
			for i, line := range strings.Split(string(src), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "priv") || strings.Contains(line, "Privilege") {
					continue
				}
				if strings.Contains(line, "SELECT ") && strings.Contains(line, " FROM ") {
					t.Errorf("%s:%d carries query SQL outside probe_*.go: %s", f, i+1, trimmed)
				}
			}
		}
	}
}

// TestGuardFileSizeCap pins every pgpools Go file at or under the
// 500-line repo cap.
func TestGuardFileSizeCap(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d)", err, len(files))
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(src), "\n") + 1; n > 500 {
			t.Errorf("%s has %d lines, cap is 500", f, n)
		}
	}
}

// TestGuardProbeIsReadOnly proves the probe statement itself only
// reads pg_catalog: no write verb appears in probe_sql.go outside
// privilege keywords and comments.
func TestGuardProbeIsReadOnly(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("probe_sql.go")
	if err != nil {
		t.Fatal(err)
	}
	if dmlPattern.MatchString(string(src)) {
		t.Fatal("probe_sql.go must stay read-only")
	}
	if !strings.Contains(string(src), "pg_catalog.pg_class") {
		t.Fatal("probe must judge through pg_catalog")
	}
}

// TestGuardSinglePoolOpenHome proves cmd/eshu-api/pgpools_boot.go is
// the only production file in cmd/eshu-api that opens a Postgres
// pool: no other non-test file may call pgpools.Open/OpenPinned,
// database/sql's openers, or pgxpool. Comment lines may name them.
func TestGuardSinglePoolOpenHome(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("..", "..", "cmd", "eshu-api")
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d)", err, len(files))
	}
	openers := []string{"pgpools.Open", "sql.Open(", "sql.OpenDB(", "pgxpool.New"}
	sawHome := false
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		isHome := filepath.Base(f) == "pgpools_boot.go"
		sawHome = sawHome || isHome
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, opener := range openers {
				if strings.Contains(line, opener) && !isHome {
					t.Errorf("%s:%d opens a pool outside pgpools_boot.go: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
		if isHome && !strings.Contains(string(src), "pgpools.Open") {
			t.Errorf("%s must stay the pgpools.Open home", f)
		}
	}
	if !sawHome {
		t.Fatal("cmd/eshu-api/pgpools_boot.go not found")
	}
}
