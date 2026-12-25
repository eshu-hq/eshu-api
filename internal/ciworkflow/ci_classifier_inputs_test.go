// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

var (
	docPinLanes   = []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "test"}
	goSourceLanes = []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "gosec", "lint", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "race", "satellite-coverage", "test"}

	// parityScriptPath finds repo-relative path literals in the parity
	// scripts. Only the ones that exist in this tree are local inputs.
	parityScriptPath = regexp.MustCompile(`(?:api|cmd|contracts|docs|internal|openapi|scripts|tools)/[A-Za-z0-9_./-]*[A-Za-z0-9_]`)
)

// TestClassifierContractDocsSelectTest pins eshu-hq/eshu-api#540 A: the
// api tests read the contract docs and the pin record, so a change to one
// runs the lanes that read test inputs. Prose stays laneless.
func TestClassifierContractDocsSelectTest(t *testing.T) {
	t.Parallel()

	withParity := append(slices.Clone(docPinLanes), "parity")
	slices.Sort(withParity)
	for name, tc := range map[string]struct {
		paths []string
		want  []string
	}{
		"contract doc":           {[]string{"contracts/d7-admin-four.md"}, docPinLanes},
		"pin record":             {[]string{"docs/internal/provenance.md"}, withParity},
		"verbatim contract copy": {[]string{"contracts/content-search-read-admission.md"}, withParity},
		"prose with a contract":  {[]string{"README.md", "contracts/setup-admission.md"}, docPinLanes},
		"prose only": {[]string{
			"README.md", "CONTRIBUTING.md", "LICENSE", "docs/internal/parity.md", "docs/contributing/README.md",
			"docs/internal/decisions/admin-p0-census.md",
		}, []string{}},
	} {
		if got := selectedLanes(t, tc.paths); !slices.Equal(got, tc.want) {
			t.Errorf("%s %v: lanes = %v, want %v", name, tc.paths, got, tc.want)
		}
	}
}

// TestClassifierEveryContractDocSelectsTest walks contracts/ so a new
// contract doc is a test input the day it lands, without widening misc.
func TestClassifierEveryContractDocSelectsTest(t *testing.T) {
	t.Parallel()

	docs, err := filepath.Glob(repoPath("contracts", "*.md"))
	if err != nil || len(docs) == 0 {
		t.Fatalf("contracts/*.md matched %d files (%v), want the contract docs", len(docs), err)
	}
	var untested, wide []string
	for _, doc := range docs {
		rel, err := filepath.Rel(repoRoot(), doc)
		if err != nil {
			t.Fatal(err)
		}
		doc = filepath.ToSlash(rel)
		if !slices.Contains(selectedLanes(t, []string{doc}), "test") {
			untested = append(untested, doc)
		}
		if classify(t, []string{doc})["misc"] {
			wide = append(wide, doc)
		}
	}
	if len(untested) > 0 {
		t.Errorf("%d contract docs select no test lane, first %s", len(untested), untested[0])
	}
	if len(wide) > 0 {
		t.Errorf("%d contract docs set misc and run the full Go lanes, first %s", len(wide), wide[0])
	}
}

// TestClassifierParityInputsSelectParity pins eshu-hq/eshu-api#540 B: the
// parity gate runs go list over api/, internal/ and cmd/, reads go.mod for
// the library pins, and compares openapi/ and contract files, so each of
// them selects parity.
func TestClassifierParityInputsSelectParity(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		paths []string
		want  []string
	}{
		"api source":                 {[]string{"api/family.go"}, goSourceLanes},
		"internal source":            {[]string{"internal/adminread/adminread.go"}, goSourceLanes},
		"ciworkflow test":            {[]string{"internal/ciworkflow/ci_workflow_test.go"}, goSourceLanes},
		"cmd source":                 {[]string{"cmd/eshu-api/main.go"}, goSourceLanes},
		"openapi copy":               {[]string{"openapi/paths/status/compare.go"}, goSourceLanes},
		"go.mod":                     {[]string{"go.mod"}, append([]string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "gosec", "govulncheck"}, goSourceLanes[12:]...)},
		"component schemas":          {[]string{"openapi/components.json"}, []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "test"}},
		"openapi conformance ledger": {[]string{"openapi/conformance/testdata/pending_routes.json"}, []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "test"}},
		"nested tool mod":            {[]string{"tools/corebootstrap/go.mod"}, []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "image", "lint", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "race", "satellite-coverage", "test"}},
		"lint config":                {[]string{".golangci.yml"}, []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "gosec", "lint", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "race", "satellite-coverage", "test"}},
	} {
		if got := selectedLanes(t, tc.paths); !slices.Equal(got, tc.want) {
			t.Errorf("%s %v: lanes = %v, want %v", name, tc.paths, got, tc.want)
		}
	}
}

// TestClassifierParityScriptFilesSelectParity reads the parity scripts and
// requires every file of this tree they name to select parity, so a new
// local input cannot land outside the class.
func TestClassifierParityScriptFilesSelectParity(t *testing.T) {
	t.Parallel()

	globbed, err := filepath.Glob(repoPath("scripts", "parity.d", "*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	scripts := make([]string, 0, len(globbed)+2)
	for _, s := range globbed {
		rel, err := filepath.Rel(repoRoot(), s)
		if err != nil {
			t.Fatal(err)
		}
		scripts = append(scripts, filepath.ToSlash(rel))
	}
	scripts = append(scripts, "scripts/check-parity.sh", "scripts/check-parity-selftest.sh")
	seen := map[string]bool{}
	var (
		checked int
		missing []string
	)
	for _, script := range scripts {
		for _, path := range parityScriptPath.FindAllString(stripComments(readFile(t, script)), -1) {
			if seen[path] {
				continue
			}
			seen[path] = true
			if info, err := os.Stat(repoPath(path)); err != nil || !info.Mode().IsRegular() {
				continue
			}
			checked++
			if !slices.Contains(selectedLanes(t, []string{path}), "parity") {
				missing = append(missing, path)
			}
		}
	}
	if len(missing) > 0 {
		t.Errorf("%d files the parity scripts name select no parity lane, first %s", len(missing), missing[0])
	}
	if checked == 0 {
		t.Fatal("parity scripts named zero existing local files, want at least one")
	}
}

// TestClassifierImageInputsSelectTest keeps the Dockerfile contract test
// (dockerfile_test.go) running on a PR that touches only the Dockerfile,
// while .dockerignore, which no test reads, runs the image lane alone.
func TestClassifierImageInputsSelectTest(t *testing.T) {
	t.Parallel()

	want := append(slices.Clone(docPinLanes), "image")
	slices.Sort(want)
	if got := selectedLanes(t, []string{"Dockerfile"}); !slices.Equal(got, want) {
		t.Errorf("Dockerfile: lanes = %v, want %v", got, want)
	}
	if got := selectedLanes(t, []string{".dockerignore"}); !slices.Equal(got, []string{"image"}) {
		t.Errorf(".dockerignore: lanes = %v, want [image]", got)
	}
}
