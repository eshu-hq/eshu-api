// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// pathsFilterPin is the dorny/paths-filter commit whose matching rules the
// classifier replay below ports (src/filter.ts some-with-excludes, picomatch
// 2.3.1 with dot: true). A pin move fails the tests until the port is
// re-checked against the new action (eshu-hq/eshu-api#537).
const pathsFilterPin = "dorny/paths-filter@ceb8a2b8f2d89434be7ff52d3de7ec3738c5cc9d"

// filterPattern is one compiled entry of a paths-filter class.
type filterPattern struct {
	negated bool
	re      *regexp.Regexp
}

var (
	filterClassLine   = regexp.MustCompile(`^            ([a-z][a-z0-9_-]*):$`)
	filterPatternLine = regexp.MustCompile(`^              - '([^']+)'$`)
	jobIfLine         = regexp.MustCompile(`(?m)^    if: (.+)$`)
	gateTerm          = regexp.MustCompile(`^needs\.changes\.outputs\.([a-z]+) == 'true'$`)
)

// globRegexp translates the glob subset ci.yml uses into an anchored regexp
// with picomatch dot: true semantics. Anything outside that subset is an
// error, so a new glob form fails the replay instead of matching wrongly.
func globRegexp(pattern string) (*regexp.Regexp, error) {
	if pattern == "**" {
		return regexp.Compile(`^.*$`)
	}
	prefix, suffix, rest := "", "", pattern
	if strings.HasPrefix(rest, "**/") {
		prefix, rest = `(?:.*/)?`, strings.TrimPrefix(rest, "**/")
	}
	if strings.HasSuffix(rest, "/**") {
		suffix, rest = `(?:/.*)?`, strings.TrimSuffix(rest, "/**")
	}
	if rest == "" || strings.Contains(rest, "**") || strings.ContainsAny(rest, `?[]{}()+@|\!`) {
		return nil, &globError{pattern: pattern}
	}
	parts := strings.Split(rest, "*")
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	return regexp.Compile("^" + prefix + strings.Join(parts, `[^/]*`) + suffix + "$")
}

type globError struct{ pattern string }

func (e *globError) Error() string {
	return "glob " + e.pattern + " is outside the supported subset"
}

// classifierFilters reads the `filters: |` block of the changes job and
// returns the class names in file order with their compiled patterns.
func classifierFilters(t *testing.T) ([]string, map[string][]filterPattern) {
	t.Helper()

	body := block(t, "changes")
	var pins []string
	for _, m := range usesLine.FindAllStringSubmatch(stripComments(body), -1) {
		if strings.HasPrefix(m[1], "dorny/paths-filter@") {
			pins = append(pins, m[1])
		}
	}
	if len(pins) != 1 || pins[0] != pathsFilterPin {
		t.Fatalf("changes uses paths-filter %v, want exactly %s: re-check the replay against the new pin", pins, pathsFilterPin)
	}
	if !strings.Contains(body, "\n          predicate-quantifier: 'some-with-excludes'\n") {
		t.Fatal("changes lost predicate-quantifier 'some-with-excludes': the replay models only that quantifier")
	}

	var (
		names   []string
		classes = map[string][]filterPattern{}
		in      bool
		cur     string
	)
	for _, line := range strings.Split(body, "\n") {
		if line == "          filters: |" {
			in = true
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !in || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := filterClassLine.FindStringSubmatch(line); m != nil {
			cur = m[1]
			names = append(names, cur)
			continue
		}
		m := filterPatternLine.FindStringSubmatch(line)
		if m == nil || cur == "" {
			t.Fatalf("changes filters line %q is neither a class header nor a quoted pattern", line)
		}
		glob, negated := strings.CutPrefix(m[1], "!")
		re, err := globRegexp(glob)
		if err != nil {
			t.Fatalf("class %s: %v", cur, err)
		}
		classes[cur] = append(classes[cur], filterPattern{negated: negated, re: re})
	}
	if len(names) == 0 {
		t.Fatal("changes has no filters block")
	}
	return names, classes
}

// classify replays some-with-excludes: a path joins a class when at least
// one plain pattern matches it and no negated pattern does; a class is true
// when any path joins it.
func classify(t *testing.T, paths []string) map[string]bool {
	t.Helper()

	names, classes := classifierFilters(t)
	out := make(map[string]bool, len(names))
	for _, name := range names {
		for _, path := range paths {
			included, excluded := false, false
			for _, p := range classes[name] {
				if !p.re.MatchString(path) {
					continue
				}
				if p.negated {
					excluded = true
				} else {
					included = true
				}
			}
			if included && !excluded {
				out[name] = true
			}
		}
	}
	return out
}

// prGateClasses returns the classes that select a lane on a pull_request
// event, each checked against the filter's class names. Only the gate
// shapes ci.yml uses are accepted.
func prGateClasses(t *testing.T, gate string, names []string) []string {
	t.Helper()

	expr := strings.TrimSpace(gate)
	if inner, ok := strings.CutPrefix(expr, "${{ "); ok {
		expr, ok = strings.CutSuffix(inner, " }}")
		if !ok {
			t.Fatalf("gate %q opens ${{ without closing it", gate)
		}
	}
	if expr == "false" {
		return nil
	}
	for _, event := range []string{"push", "schedule"} {
		expr = strings.TrimPrefix(expr, "github.event_name == '"+event+"' || ")
	}
	expr, ok := strings.CutPrefix(expr, "(github.event_name == 'pull_request' && ")
	if !ok || !strings.HasSuffix(expr, ")") {
		t.Fatalf("gate %q is not a shape the classifier replay understands", gate)
	}
	expr = strings.TrimSuffix(expr, ")")
	if strings.HasPrefix(expr, "(") {
		if !strings.HasSuffix(expr, ")") {
			t.Fatalf("gate %q has an unbalanced term list", gate)
		}
		expr = strings.TrimSuffix(strings.TrimPrefix(expr, "("), ")")
	}
	var out []string
	for _, term := range strings.Split(expr, " || ") {
		m := gateTerm.FindStringSubmatch(term)
		if m == nil {
			t.Fatalf("gate %q has term %q, want needs.changes.outputs.<class> == 'true'", gate, term)
		}
		if !slices.Contains(names, m[1]) {
			t.Fatalf("gate %q reads class %q that the filter never sets", gate, m[1])
		}
		out = append(out, m[1])
	}
	return out
}

// selectedLanes returns, sorted, every lane a pull_request touching paths
// runs: the reusable's run-* lanes plus the repo's own gated jobs.
func selectedLanes(t *testing.T, paths []string) []string {
	t.Helper()

	gates := map[string]string{}
	for input, gate := range withInputs(block(t, "lanes")) {
		if lane, ok := strings.CutPrefix(input, "run-"); ok {
			gates[lane] = gate
		}
	}
	jobs, _ := jobBlocks(t)
	for _, job := range jobs {
		if job == "changes" || job == "lanes" || job == "ci-complete" {
			continue
		}
		m := jobIfLine.FindStringSubmatch(block(t, job))
		if m == nil {
			t.Fatalf("job %s has no if: gate", job)
		}
		gates[job] = m[1]
	}

	names, _ := classifierFilters(t)
	hit := classify(t, paths)
	lanes := []string{}
	for lane, gate := range gates {
		for _, class := range prGateClasses(t, gate, names) {
			if hit[class] {
				lanes = append(lanes, lane)
				break
			}
		}
	}
	sort.Strings(lanes)
	return lanes
}

var (
	goDerivationLanes  = []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "coreserve-consumer", "gosec", "lint", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "race", "satellite-coverage", "test"}
	pinDerivationLanes = []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "coreserve-consumer", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "test"}
	parityScriptLanes  = []string{"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures", "coreserve-consumer", "live-impact", "live-neo4j", "live-postgres", "live-postgres-content", "live-postgres-search", "live-postgres-status", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-w8bnarrow-pg", "parity", "satellite-coverage", "shell", "test"}
)

// TestClassifierPinOnlyRunsDerivationLanes pins eshu-hq/eshu-api#537: the
// Go derivation tests in api/ and internal/ open the contracts/upstream/**
// copies, and the lint lane's 500-line cap counts the .go ones, so a
// pin-only PR must run every lane that reads the copies. Parity scripts also
// run the test lanes since #540 (ci_classifier_inputs_test.go reads them);
// docs-only PRs stay laneless.
func TestClassifierPinOnlyRunsDerivationLanes(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		paths []string
		want  []string
	}{
		"pinned .go copy":       {[]string{"contracts/upstream/api_boundary.go"}, goDerivationLanes},
		"pinned .sql copy":      {[]string{"contracts/upstream/example_migration.sql"}, pinDerivationLanes},
		"pinned .md copy":       {[]string{"contracts/upstream/example-design.md"}, pinDerivationLanes},
		"pinned .txt copy":      {[]string{"contracts/upstream/admin-read-wire-shapes.txt"}, pinDerivationLanes},
		"nested module marker":  {[]string{"contracts/upstream/go.mod"}, pinDerivationLanes},
		"parity fragment":       {[]string{"scripts/parity.d/example-lane.sh"}, parityScriptLanes},
		"parity gate":           {[]string{"scripts/check-parity.sh"}, parityScriptLanes},
		"parity gate self-test": {[]string{"scripts/check-parity-selftest.sh"}, parityScriptLanes},
		"other shell script":    {[]string{"scripts/api-seed-matrix.sh"}, []string{"satellite-coverage", "shell"}},
		"docs only":             {[]string{"README.md", "CONTRIBUTING.md", "docs/internal/parity.md", "LICENSE"}, []string{}},
		"go source":             {[]string{"api/family.go"}, goDerivationLanes},
		"docs plus a pin":       {[]string{"README.md", "contracts/upstream/api_boundary.go"}, goDerivationLanes},
	} {
		if got := selectedLanes(t, tc.paths); !slices.Equal(got, tc.want) {
			t.Errorf("%s %v: lanes = %v, want %v", name, tc.paths, got, tc.want)
		}
	}
}

// TestClassifierEveryPinnedCopySelectsTest walks the pinned tree so a new
// copy of any extension is covered the day it lands.
func TestClassifierEveryPinnedCopySelectsTest(t *testing.T) {
	t.Parallel()

	var sawGo, sawOther bool
	err := filepath.WalkDir("contracts/upstream", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		path = filepath.ToSlash(path)
		lanes := selectedLanes(t, []string{path})
		want := []string{"parity", "test"}
		if strings.HasSuffix(path, ".go") {
			sawGo = true
			want = append(want, "lint")
		} else {
			sawOther = true
		}
		for _, lane := range want {
			if !slices.Contains(lanes, lane) {
				t.Errorf("%s alone selects %v, missing %s", path, lanes, lane)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawGo || !sawOther {
		t.Fatalf("contracts/upstream walk saw .go=%v other=%v, want both", sawGo, sawOther)
	}
}

// TestClassifierGlobSubset pins the glob port to vectors checked against
// picomatch 2.3.1 (dot: true) and keeps unsupported syntax an error.
func TestClassifierGlobSubset(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"**/*.go", "a.go", true},
		{"**/*.go", "a/b.go", true},
		{"**/*.go", ".h.go", true},
		{"**/*.go", "a.gox", false},
		{"go.mod", "go.mod", true},
		{"go.mod", "contracts/upstream/go.mod", false},
		{"testdata/**", "testdata/a", true},
		{"testdata/**", "api/testdata/a", false},
		{"**", ".gitignore", true},
		{"**/*.example.*", "a/b.example.yaml", true},
		{"contracts/upstream/**", "contracts/upstream/a.go", true},
		{"contracts/upstream/**", "contracts/upstream/x/y.md", true},
		{"contracts/upstream/**", "contracts/upstreamx/a", false},
		{".github/**", ".github/workflows/ci.yml", true},
		{"contracts/*.md", "contracts/a.md", true},
		{"contracts/*.md", "contracts/.a.md", true},
		{"contracts/*.md", "contracts/upstream/a.md", false},
		{"contracts/*.md", "docs/a.md", false},
	} {
		re, err := globRegexp(tc.pattern)
		if err != nil {
			t.Fatalf("%s: %v", tc.pattern, err)
		}
		if got := re.MatchString(tc.path); got != tc.want {
			t.Errorf("%s vs %s = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
	for _, pattern := range []string{"a/**/b", "*.{go,md}", "[ab].go", "!(x)", "a?.go", "a/**b"} {
		if _, err := globRegexp(pattern); err == nil {
			t.Errorf("globRegexp(%q) accepted syntax outside the supported subset", pattern)
		}
	}
}
