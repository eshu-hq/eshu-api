// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// liveDSNEnv is the env the live PostgreSQL proofs read; liveDSNLine is the
// only place a workflow may set it: the live-postgres step env, pointed at
// the job's own service container (eshu-hq/eshu-api#540).
const (
	liveDSNEnv  = "ESHU_TEST_PG_DSN"
	liveDSNLine = "          " + liveDSNEnv + ": postgres://postgres:liveproof@localhost:5432/postgres?sslmode=disable\n"
)

var (
	livePkgsLine = regexp.MustCompile(`(?m)^pkgs=\(([^)\n]+)\)$`)
	liveRunLine  = regexp.MustCompile(`(?m)^go test -race "\$\{pkgs\[@\]\}" -run '([^']+)' -count=1 -timeout 5m -v `)
	topLevelFunc = regexp.MustCompile(`^func (?:\([^)]*\) )?([A-Za-z0-9_]+)\(`)
)

// TestLivePostgresJobShape pins the #540 live-proof lane: it needs the
// classifier, runs on the run-test gate, gets the same digest-pinned
// throwaway PostgreSQL as quarantine-fixtures, points the DSN only at that
// container, and runs the proofs under -race with the C standard pin.
func TestLivePostgresJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "live-postgres")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("live-postgres must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("live-postgres gate drifted from the run-test gate %q", gate)
	}
	image := postgresServiceImage.FindString(body)
	if image == "" || image != postgresServiceImage.FindString(block(t, "quarantine-fixtures")) {
		t.Errorf("live-postgres service image %q, want the quarantine-fixtures digest pin", image)
	}
	if strings.Count(body, liveDSNLine) != 1 {
		t.Errorf("live-postgres must set the DSN exactly once, to the service container:\n%s", liveDSNLine)
	}
	workflows, err := filepath.Glob(".github/workflows/*")
	if err != nil || len(workflows) == 0 {
		t.Fatalf("no workflow files found (%v)", err)
	}
	for _, workflow := range workflows {
		want := 0
		if filepath.Base(workflow) == "ci.yml" {
			want = 1
		}
		if n := strings.Count(stripComments(readFile(t, workflow)), liveDSNEnv+":"); n != want {
			t.Errorf("%s sets %s %d times, want %d: only the live-postgres step may set it", workflow, liveDSNEnv, n, want)
		}
	}
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("live-postgres step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := stepRunScript(t, "live-postgres")
	for _, want := range []string{
		"set -euo pipefail",
		`listing="$(go test -race "${pkgs[@]}" -list 'Live')"`,
		`go test -race "${pkgs[@]}" -run 'Live' -count=1 -timeout 5m -v`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("live-postgres run lacks %q", want)
		}
	}
}

// TestLivePostgresRegistersEveryProof walks the test sources: every line
// that names the live DSN must sit in a Test function the lane lists and
// runs, in a package the lane names, so a new proof cannot skip unseen.
func TestLivePostgresRegistersEveryProof(t *testing.T) {
	t.Parallel()

	script := stepRunScript(t, "live-postgres")
	pkgs := livePkgsLine.FindStringSubmatch(script)
	run := liveRunLine.FindStringSubmatch(script)
	if pkgs == nil || run == nil {
		t.Fatalf("live-postgres run has no pkgs=(...) line or go test -race line (pkgs=%v run=%v)", pkgs, run)
	}
	selector, err := regexp.Compile(run[1])
	if err != nil {
		t.Fatal(err)
	}
	var lanePkgs []string
	for _, pkg := range strings.Fields(pkgs[1]) {
		lanePkgs = append(lanePkgs, strings.Trim(strings.TrimPrefix(pkg, "./"), "/"))
	}
	slices.Sort(lanePkgs)

	names := map[string]string{}
	var proofPkgs []string
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == "contracts" || (path != "." && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		if dir == "." || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fn := ""
		for _, line := range strings.Split(string(raw), "\n") {
			if m := topLevelFunc.FindStringSubmatch(line); m != nil {
				fn = m[1]
			}
			if !strings.Contains(line, liveDSNEnv) || strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			switch {
			case !strings.HasPrefix(fn, "Test"):
				t.Errorf("%s: %s is named in %q, want a Test function so the lane can list it", path, liveDSNEnv, fn)
			case !selector.MatchString(fn):
				t.Errorf("%s: %s reads %s but -run %q does not select it", path, fn, liveDSNEnv, run[1])
			case names[fn] != "" && names[fn] != dir:
				t.Errorf("%s is a live proof in both %s and %s: the lane checks PASS by name", fn, names[fn], dir)
			default:
				names[fn] = dir
				if !slices.Contains(proofPkgs, dir) {
					proofPkgs = append(proofPkgs, dir)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(proofPkgs)
	if len(proofPkgs) == 0 || !slices.Equal(proofPkgs, lanePkgs) {
		t.Errorf("live-postgres runs packages %v, the live proofs sit in %v", lanePkgs, proofPkgs)
	}
}

// TestLivePostgresFailOnSkip runs the job's own script against a fake `go`
// (fakeGo, ci_quarantine_test.go): only a log where every listed proof
// passes and nothing skips may exit 0.
func TestLivePostgresFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := stepRunScript(t, "live-postgres")
	proofs := []string{"TestHandlerReaderDSNLiveServesLocally", "TestAdminReadLiveProof", "TestAdminWriteLiveProof"}
	allPass := "=== RUN   TestHandlerReaderDSNLiveServesLocally\n--- PASS: TestHandlerReaderDSNLiveServesLocally (0.20s)\nok  \tcmd/eshu-api\t1.2s\n" +
		"--- PASS: TestAdminReadLiveProof (0.20s)\n--- PASS: TestAdminWriteLiveProof (1.90s)\n" +
		"    --- PASS: TestAdminWriteLiveProof/superuser_DSN_is_refused (0.01s)\nPASS\n"
	cases := []struct {
		name   string
		listed []string
		log    string
		code   int
		wantOK bool
	}{
		{name: "every proof passes", listed: proofs, log: allPass, wantOK: true},
		{name: "proof skips", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestAdminReadLiveProof", "--- SKIP: TestAdminReadLiveProof", 1)},
		{name: "subtest skips", listed: proofs, log: allPass + "    --- SKIP: TestAdminWriteLiveProof/leg (0.00s)\n"},
		{name: "proof absent from log", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestAdminReadLiveProof (0.20s)\n", "", 1)},
		{name: "only a subtest passes", listed: proofs, log: strings.Replace(allPass, "--- PASS: TestAdminWriteLiveProof (1.90s)\n", "", 1)},
		{name: "no proof listed", listed: nil, log: allPass},
		{name: "go test fails", listed: proofs, log: allPass, code: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			bin := fakeGo(t, tc.listed, tc.log, tc.code)
			cmd := exec.Command(bash, "-c", script) //nolint:gosec // script is this repo's own workflow step
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if ok := err == nil; ok != tc.wantOK {
				t.Fatalf("script exit ok=%v, want %v; output:\n%s", ok, tc.wantOK, out)
			}
		})
	}
}
