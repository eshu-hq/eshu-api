// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sessionstore

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// quarantineDSNEnv names the only DSN the sessionstore fixtures read.
// It points at a throwaway PostgreSQL cluster and is never a runtime
// env (eshu-hq/eshu-api#482 Q1).
const quarantineDSNEnv = "ESHU_API_N2_QUARANTINE_PG_DSN"

const (
	guardBeginMarker = "-- QUARANTINE-GUARD-BEGIN"
	guardEndMarker   = "-- QUARANTINE-GUARD-END"
)

// migrationFiles globs the shipped N2/N5 migration set in apply order.
func migrationFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("migrations", "*.sql"))
	if err != nil {
		t.Fatalf("glob migrations: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no migrations found: the glob must see the shipped set")
	}
	return files
}

// guardBlock returns the quarantine guard of one migration, from the
// begin marker line through the end marker line. It fails the test
// unless the only text before the guard is comments, blank lines and
// a single `BEGIN;`, so no statement can run ahead of the guard.
func guardBlock(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	i := 0
	for ; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		if line != "BEGIN;" {
			t.Fatalf("%s: first statement must be BEGIN;, found %q", path, line)
		}
		break
	}
	if i == len(lines) {
		t.Fatalf("%s: no BEGIN; found", path)
	}
	for i++; i < len(lines) && strings.TrimSpace(lines[i]) == ""; i++ {
	}
	if i == len(lines) || !strings.HasPrefix(lines[i], guardBeginMarker) {
		t.Fatalf("%s: the quarantine guard must directly follow BEGIN;", path)
	}
	start := i
	for ; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], guardEndMarker) {
			return strings.Join(lines[start:i+1], "")
		}
	}
	t.Fatalf("%s: quarantine guard has no end marker", path)
	return ""
}

// TestQuarantine_EveryMigrationCarriesGuard pins that each N2/N5
// migration refuses to run outside a dedicated quarantine database
// before any DDL or GRANT executes, and that the guard is the same
// bytes in every file (derived from 001, never hand-copied).
func TestQuarantine_EveryMigrationCarriesGuard(t *testing.T) {
	t.Parallel()
	files := migrationFiles(t)
	want := guardBlock(t, files[0])
	for _, needle := range []string{
		"DO $quarantine$",
		"left(current_database(), 23) <> 'eshu_api_n2_quarantine_'",
		"object_not_in_prerequisite_state",
		"eshu-hq/eshu-api#482",
		"pg_catalog.pg_class",
		"pg_catalog.pg_attribute",
	} {
		if !strings.Contains(want, needle) {
			t.Fatalf("%s guard is missing %q", files[0], needle)
		}
	}
	for _, f := range files[1:] {
		if got := guardBlock(t, f); got != want {
			t.Fatalf("%s guard differs from %s guard: every file must carry the identical block", f, files[0])
		}
	}
}

// fixtureJobDSN is the one workflow line allowed to name the fixture
// DSN: the ci.yml quarantine-fixtures job's step env, pointed at that
// job's own throwaway service container.
const fixtureJobDSN = "          " + quarantineDSNEnv + ": postgres://postgres:quarantine@localhost:5432/postgres?sslmode=disable\n"

// withoutFixtureJob returns ci.yml with the quarantine-fixtures job's
// single DSN line removed, so the caller's scan still fails on any
// other mention. The job must run only the sessionstore fixtures.
func withoutFixtureJob(t *testing.T, ci string) string {
	t.Helper()
	start := strings.Index(ci, "\n  quarantine-fixtures:\n")
	if start < 0 {
		return ci
	}
	end := len(ci)
	if next := regexp.MustCompile(`\n  [A-Za-z][A-Za-z0-9_-]*:\n`).FindStringIndex(ci[start+1:]); next != nil {
		end = start + 1 + next[0]
	}
	job := ci[start:end]
	if strings.Count(job, fixtureJobDSN) != 1 || !strings.Contains(job, "\n        image: ghcr.io/eshu-hq/ci-postgres-alpine@sha256:") {
		t.Errorf("ci.yml quarantine-fixtures must set the DSN once, to its own postgres service:\n%s", fixtureJobDSN)
		return ci
	}
	for _, line := range strings.Split(job, "\n") {
		if strings.Contains(line, "go test ") && !strings.Contains(line, "go test ./internal/sessionstore/ ") {
			t.Errorf("ci.yml quarantine-fixtures runs %q: it may run only the sessionstore fixtures", strings.TrimSpace(line))
		}
	}
	return ci[:start] + strings.Replace(job, fixtureJobDSN, "\n", 1) + ci[end:]
}

// TestQuarantine_NoRuntimeExecutor pins that nothing shipped can run
// the quarantined set: the fixture DSN env is read by no non-test Go
// file, Dockerfile, Makefile or workflow, and the package embeds no
// files, so the SQL never reaches a binary. The one exception is the
// ci.yml quarantine-fixtures job, which hands the fixtures a throwaway
// service-container cluster (withoutFixtureJob).
func TestQuarantine_NoRuntimeExecutor(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root not found at %s: %v", root, err)
	}
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && strings.HasPrefix(name, ".") && name != ".github" {
				return filepath.SkipDir
			}
			return nil
		}
		shipped := (strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")) ||
			strings.HasPrefix(name, "Dockerfile") || name == "Makefile" ||
			(strings.Contains(filepath.ToSlash(path), ".github/workflows/") &&
				(strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")))
		if !shipped {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		text := string(raw)
		if filepath.ToSlash(path) == "../../.github/workflows/ci.yml" {
			text = withoutFixtureJob(t, text)
		}
		if strings.Contains(text, quarantineDSNEnv) {
			t.Errorf("%s names %s: the quarantine DSN must stay test-only", path, quarantineDSNEnv)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
	if scanned == 0 {
		t.Fatal("scanned no shipped files: the walk must cover the repo")
	}
	pkgFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob package: %v", err)
	}
	for _, f := range pkgFiles {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if strings.Contains(string(raw), `"embed"`) || strings.Contains(string(raw), "//go:embed") {
			t.Fatalf("%s embeds files: the quarantined migrations must never ship in a binary", f)
		}
	}
}
