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

// The live-proof lanes (live-postgres and its supply-chain siblings #540,
// live-neo4j #543) share one script shape: a pkgs=(...) line, a -list
// census, a -race run (with an optional -skip partition), a fail on any
// SKIP, and a PASS check per listed proof. These helpers read that shape
// out of a job so each lane's guards stay thin callers.
var (
	livePkgsLine = regexp.MustCompile(`(?m)^pkgs=\(([^)\n]+)\)$`)
	liveRunLine  = regexp.MustCompile(`(?m)^go test -race "\$\{pkgs\[@\]\}" -run '([^']+)'(?: -skip '([^']+)')? -count=1 -timeout (?:5|10)m -v `)
)

// liveLane is one job's parsed live-proof selection: the packages its
// pkgs=(...) line names and the -run/-skip selectors of its go test line.
type liveLane struct {
	job  string
	pkgs []string
	run  *regexp.Regexp
	skip *regexp.Regexp
}

// selects reports whether the lane's go test invocation runs fn in dir:
// the -run selector matches, the -skip selector (when present) does not,
// and the package is one the lane names.
func (l liveLane) selects(fn, dir string) bool {
	if !l.run.MatchString(fn) {
		return false
	}
	if l.skip != nil && l.skip.MatchString(fn) {
		return false
	}
	return slices.Contains(l.pkgs, dir)
}

// parseLiveLane reads job's pkgs=(...) line and go test line into a liveLane.
func parseLiveLane(t *testing.T, job string) liveLane {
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
	lane := liveLane{job: job, run: selector}
	if run[2] != "" {
		skip, err := regexp.Compile(run[2])
		if err != nil {
			t.Fatal(err)
		}
		lane.skip = skip
	}
	for _, pkg := range strings.Fields(pkgs[1]) {
		lane.pkgs = append(lane.pkgs, strings.Trim(strings.TrimPrefix(pkg, "./"), "/"))
	}
	slices.Sort(lane.pkgs)
	return lane
}

// checkLiveProofRegistration parses the test sources (liveEnvOwners): every
// string literal that names env must sit in a top-level Test function that
// exactly one of the lanes selects (its -run selector matches, its -skip
// selector does not, and its pkgs=(...) line names the package), so a new
// proof cannot skip unseen and a partitioned proof cannot fall between
// lanes or run in two of them. A mention in a package-level var or const
// fails: a non-Live test could read it and skip unseen. The scan sees single
// string literals only: an env name built by concatenation ("ESHU_TEST_" +
// "NEO4J_URI") is a known gap, because catching deliberate obfuscation needs
// dataflow tracking and this guard is a tripwire for honest mistakes.
func checkLiveProofRegistration(t *testing.T, env string, jobs ...string) {
	t.Helper()

	if len(jobs) == 0 {
		t.Fatal("checkLiveProofRegistration needs at least one lane job")
	}
	var lanes []liveLane
	for _, job := range jobs {
		lanes = append(lanes, parseLiveLane(t, job))
	}

	type proof struct{ fn, dir, path string }
	names := map[string]string{}
	var proofs []proof
	root := repoRoot()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			if relSlash == "contracts" || (relSlash != "." && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		if dir == "." || dir == "internal/ciworkflow" || !strings.HasSuffix(relSlash, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		owners, err := liveEnvOwners(relSlash, raw, env)
		if err != nil {
			return err
		}
		for _, fn := range owners {
			switch {
			case fn == "":
				t.Errorf("%s: %s is named outside a function body (package-level var, const or func literal), want a Test function so the lane can list it", relSlash, env)
			case !strings.HasPrefix(fn, "Test"):
				t.Errorf("%s: %s is named in %q, want a Test function so the lane can list it", relSlash, env, fn)
			case names[fn] != "" && names[fn] != dir:
				t.Errorf("%s is a live proof in both %s and %s: the lane checks PASS by name", fn, names[fn], dir)
			default:
				if names[fn] == "" {
					proofs = append(proofs, proof{fn: fn, dir: dir, path: relSlash})
				}
				names[fn] = dir
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	assigned := make(map[string][]string, len(lanes))
	for _, p := range proofs {
		var selected []string
		for _, lane := range lanes {
			if lane.selects(p.fn, p.dir) {
				selected = append(selected, lane.job)
			}
		}
		switch len(selected) {
		case 0:
			t.Errorf("%s: %s reads %s but no lane in %v selects it (package %s)", p.path, p.fn, env, jobs, p.dir)
		case 1:
			if !slices.Contains(assigned[selected[0]], p.dir) {
				assigned[selected[0]] = append(assigned[selected[0]], p.dir)
			}
		default:
			t.Errorf("%s: %s reads %s and lanes %v all select it, want exactly one", p.path, p.fn, env, selected)
		}
	}
	for _, lane := range lanes {
		proofPkgs := slices.Clone(assigned[lane.job])
		slices.Sort(proofPkgs)
		if len(proofPkgs) == 0 || !slices.Equal(proofPkgs, lane.pkgs) {
			t.Errorf("%s runs packages %v, the live proofs assigned to it sit in %v", lane.job, lane.pkgs, proofPkgs)
		}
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
// ci_postgres_lanes_test.go) once per case and checks the exit status.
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
			cmd := exec.Command(bash, "-c", script) // script is this repo's own workflow step
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if ok := err == nil; ok != tc.wantOK {
				t.Fatalf("script exit ok=%v, want %v; output:\n%s", ok, tc.wantOK, out)
			}
		})
	}
}
