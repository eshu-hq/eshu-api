// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// authG5bDSNLine is the only place a workflow may name the auth-G5b
// fixture DSN: the auth-g5b-fixtures step env, pointed at the job's own
// service container (eshu-hq/eshu-api#582).
const authG5bDSNLine = "          ESHU_API_AUTH_G5B_PG_DSN: postgres://postgres:authg5b@localhost:5432/postgres?sslmode=disable\n"

// TestAuthG5bFixturesJobShape pins the #582 live-differential lane: it
// needs the classifier, runs on the run-test gate, gets a digest-pinned
// throwaway PostgreSQL, points the fixture DSN only at that container,
// and runs the suites under -race.
func TestAuthG5bFixturesJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "auth-g5b-fixtures")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("auth-g5b-fixtures must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("auth-g5b-fixtures gate drifted from the run-test gate %q", gate)
	}
	if !postgresServiceImage.MatchString(body) {
		t.Error("auth-g5b-fixtures needs the ghcr.io/eshu-hq/ci-postgres-alpine service pinned by sha256 digest")
	}
	if strings.Count(body, authG5bDSNLine) != 1 {
		t.Errorf("auth-g5b-fixtures must set the fixture DSN exactly once, to the service container:\n%s", authG5bDSNLine)
	}
	if n := strings.Count(readFile(t, ".github/workflows/ci.yml"), "ESHU_API_AUTH_G5B_PG_DSN:"); n != 1 {
		t.Errorf("ci.yml sets ESHU_API_AUTH_G5B_PG_DSN %d times, want only the auth-g5b-fixtures step", n)
	}
	// The shared library's transitive tree-sitter graph vendors a BSD
	// bsearch.h that does not build in C23 mode (the runner's default
	// toolchain): the step env must carry the gnu17 pin, as the earlier
	// auth fixture jobs and coreserve-consumer do.
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("auth-g5b-fixtures step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := jobRunScript(t, "auth-g5b-fixtures")
	if strings.Contains(script, "-list '^TestFixture_AuthG5b' | grep") {
		t.Error("the -list pipeline hides a build failure behind a bare count; capture the listing first so set -e fails on a build error")
	}
	for _, want := range []string{
		"set -euo pipefail",
		"go test ./cmd/eshu-api/ -list '^TestFixture_AuthG5b'",
		"go test -race ./cmd/eshu-api/ -run '^TestFixture_AuthG5b' -count=1 -v",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("auth-g5b-fixtures run lacks %q", want)
		}
	}
}

// TestAuthG5bFixturesFailOnSkip runs the job's own script against a fake
// `go` (fakeGo, ci_postgres_lanes_test.go): only a log where every listed
// fixture passes and nothing skips may exit 0.
func TestAuthG5bFixturesFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := jobRunScript(t, "auth-g5b-fixtures")
	eight := []string{
		"TestFixture_AuthG5bDifferential", "TestFixture_AuthG5bStoreDown", "TestFixture_AuthG5bNegativeGrants",
		"TestFixture_AuthG5bContention", "TestFixture_AuthG5bReadYourWrites", "TestFixture_AuthG5bSetupWizardEndToEnd",
		"TestFixture_AuthG5bSetupSealedAnswers410", "TestFixture_AuthG5bIdentityWriteCannotReadPasswordHash",
	}
	var allPass strings.Builder
	for _, name := range eight {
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
		{name: "every fixture passes", listed: eight, log: pass, wantOK: true},
		{name: "fixture skips", listed: eight, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG5bStoreDown", "--- SKIP: TestFixture_AuthG5bStoreDown", 1)},
		{name: "subtest skips", listed: eight, log: pass + "    --- SKIP: TestFixture_AuthG5bDifferential/leg (0.00s)\n"},
		{name: "fixture absent from log", listed: eight, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG5bContention (0.10s)\n", "", 1)},
		{name: "too few fixtures listed", listed: eight[:7], log: pass},
		{name: "go test fails", listed: eight, log: pass, code: 1},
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
