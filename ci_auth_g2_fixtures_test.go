// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// authG2DSNLine is the only place a workflow may name the auth-G2
// fixture DSN: the auth-g2-fixtures step env, pointed at the job's own
// service container (eshu-hq/eshu-api#514).
const authG2DSNLine = "          ESHU_API_AUTH_G2_PG_DSN: postgres://postgres:authg2@localhost:5432/postgres?sslmode=disable\n"

// jobRunScript returns the single run: | body of job, dedented.
func jobRunScript(t *testing.T, job string) string {
	t.Helper()

	var (
		b    strings.Builder
		in   bool
		seen bool
	)
	for _, line := range strings.Split(block(t, job), "\n") {
		if line == "        run: |" {
			if seen {
				t.Fatalf("%s has more than one run block", job)
			}
			in, seen = true, true
			continue
		}
		if !in {
			continue
		}
		if line != "" && !strings.HasPrefix(line, "          ") {
			in = false
			continue
		}
		b.WriteString(strings.TrimPrefix(line, "          "))
		b.WriteByte('\n')
	}
	if !seen {
		t.Fatalf("%s has no run: | block", job)
	}
	return b.String()
}

// TestAuthG2FixturesJobShape pins the #514 live-differential lane: it
// needs the classifier, runs on the run-test gate, gets a digest-pinned
// throwaway PostgreSQL, points the fixture DSN only at that container,
// and runs the suites under -race.
func TestAuthG2FixturesJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "auth-g2-fixtures")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("auth-g2-fixtures must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("auth-g2-fixtures gate drifted from the run-test gate %q", gate)
	}
	if !postgresServiceImage.MatchString(body) {
		t.Error("auth-g2-fixtures needs the ghcr.io/eshu-hq/ci-postgres-alpine service pinned by sha256 digest")
	}
	if strings.Count(body, authG2DSNLine) != 1 {
		t.Errorf("auth-g2-fixtures must set the fixture DSN exactly once, to the service container:\n%s", authG2DSNLine)
	}
	if n := strings.Count(readFile(t, ".github/workflows/ci.yml"), "ESHU_API_AUTH_G2_PG_DSN:"); n != 1 {
		t.Errorf("ci.yml sets ESHU_API_AUTH_G2_PG_DSN %d times, want only the auth-g2-fixtures step", n)
	}
	// The shared library's transitive tree-sitter graph vendors a BSD
	// bsearch.h that does not build in C23 mode (the runner's default
	// toolchain); the first CI run of this job failed to compile the test
	// binary until the same CGO_CFLAGS pin the coreserve-consumer job uses
	// was set. The step env must carry it.
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("auth-g2-fixtures step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := jobRunScript(t, "auth-g2-fixtures")
	if strings.Contains(script, "-list '^TestFixture_AuthG2' | grep") {
		t.Error("the -list pipeline hides a build failure behind a bare count; capture the listing first so set -e fails on a build error")
	}
	for _, want := range []string{
		"set -euo pipefail",
		"go test ./cmd/eshu-api/ -list '^TestFixture_AuthG2'",
		"go test -race ./cmd/eshu-api/ -run '^TestFixture_AuthG2' -count=1 -v",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("auth-g2-fixtures run lacks %q", want)
		}
	}
}

// TestAuthG2FixturesFailOnSkip runs the job's own script against a fake
// `go` (fakeGo, ci_postgres_lanes_test.go): only a log where every listed
// fixture passes and nothing skips may exit 0.
func TestAuthG2FixturesFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := jobRunScript(t, "auth-g2-fixtures")
	four := []string{"TestFixture_AuthG2Differential", "TestFixture_AuthG2StoreDown", "TestFixture_AuthG2NegativeGrants", "TestFixture_AuthG2Contention"}
	var allPass strings.Builder
	for _, name := range four {
		allPass.WriteString("=== RUN   " + name + "\n--- PASS: " + name + " (0.10s)\n")
	}
	allPass.WriteString("PASS\n")
	pass := allPass.String()
	cases := []struct {
		name   string
		listed []string
		log    string
		code   int
		wantOK bool
	}{
		{name: "every fixture passes", listed: four, log: pass, wantOK: true},
		{name: "fixture skips", listed: four, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG2StoreDown", "--- SKIP: TestFixture_AuthG2StoreDown", 1)},
		{name: "subtest skips", listed: four, log: pass + "    --- SKIP: TestFixture_AuthG2Differential/leg (0.00s)\n"},
		{name: "fixture absent from log", listed: four, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG2Contention (0.10s)\n", "", 1)},
		{name: "too few fixtures listed", listed: four[:3], log: pass},
		{name: "go test fails", listed: four, log: pass, code: 1},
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
