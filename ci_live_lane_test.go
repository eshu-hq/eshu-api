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

// The live-proof lanes (live-postgres #540, live-neo4j #543) share one
// script shape: a pkgs=(...) line, a -list 'Live' census, a -race run, a
// fail on any SKIP, and a PASS check per listed proof. These helpers read
// that shape out of a job so each lane's guards stay thin callers.
var (
	livePkgsLine = regexp.MustCompile(`(?m)^pkgs=\(([^)\n]+)\)$`)
	liveRunLine  = regexp.MustCompile(`(?m)^go test -race "\$\{pkgs\[@\]\}" -run '([^']+)' -count=1 -timeout 5m -v `)
)

// checkLiveProofRegistration parses the test sources (liveEnvOwners): every
// string literal that names env must sit in a top-level Test function the
// job's -run selector picks, in a package the job's pkgs=(...) line names, so
// a new proof cannot skip unseen. A mention in a package-level var or const
// fails: a non-Live test could read it and skip unseen. The scan sees single
// string literals only: an env name built by concatenation ("ESHU_TEST_" +
// "NEO4J_URI") is a known gap, because catching deliberate obfuscation needs
// dataflow tracking and this guard is a tripwire for honest mistakes.
func checkLiveProofRegistration(t *testing.T, job, env string) {
	t.Helper()

	script := stepRunScript(t, job)
	pkgs := livePkgsLine.FindStringSubmatch(script)
	run := liveRunLine.FindStringSubmatch(script)
	if pkgs == nil || run == nil {
		t.Fatalf("%s run has no pkgs=(...) line or go test -race line (pkgs=%v run=%v)", job, pkgs, run)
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
		owners, err := liveEnvOwners(path, raw, env)
		if err != nil {
			return err
		}
		for _, fn := range owners {
			switch {
			case fn == "":
				t.Errorf("%s: %s is named outside a function body (package-level var, const or func literal), want a Test function so the lane can list it", path, env)
			case !strings.HasPrefix(fn, "Test"):
				t.Errorf("%s: %s is named in %q, want a Test function so the lane can list it", path, env, fn)
			case !selector.MatchString(fn):
				t.Errorf("%s: %s reads %s but -run %q does not select it", path, fn, env, run[1])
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
		t.Errorf("%s runs packages %v, the live proofs sit in %v", job, lanePkgs, proofPkgs)
	}
}

// laneScriptCase is one fake-go run of a live lane's script: the tests the
// -list call prints, the log the run prints, its exit code, and whether
// the script must exit 0.
type laneScriptCase struct {
	name   string
	listed []string
	log    string
	code   int
	wantOK bool
}

// runLaneScriptCases runs job's own script against a fake `go` (fakeGo,
// ci_quarantine_test.go) once per case and checks the exit status.
func runLaneScriptCases(t *testing.T, job string, cases []laneScriptCase) {
	t.Helper()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := stepRunScript(t, job)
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
