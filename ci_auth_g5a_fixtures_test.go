// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// authG5aDSNLine is the only place a workflow may name the auth-G5a
// fixture DSN: the auth-g5a-fixtures step env, pointed at the job's own
// service container (eshu-hq/eshu-api#581).
const authG5aDSNLine = "          ESHU_API_AUTH_G5A_PG_DSN: postgres://postgres:authg5a@localhost:5432/postgres?sslmode=disable\n"

// TestAuthG5aFixturesJobShape pins the #581 live-differential lane: it
// needs the classifier, runs on the run-test gate, gets a digest-pinned
// throwaway PostgreSQL, points the fixture DSN only at that container,
// runs every suite but the contention burst under -race, and runs the
// contention burst in a plain run (bcrypt under the race detector cannot
// meet the lane budget at a 2 x 32 burst; TestFixture_AuthG5aContention).
func TestAuthG5aFixturesJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "auth-g5a-fixtures")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("auth-g5a-fixtures must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("auth-g5a-fixtures gate drifted from the run-test gate %q", gate)
	}
	if !postgresServiceImage.MatchString(body) {
		t.Error("auth-g5a-fixtures needs the ghcr.io/eshu-hq/ci-postgres-alpine service pinned by sha256 digest")
	}
	if strings.Count(body, authG5aDSNLine) != 1 {
		t.Errorf("auth-g5a-fixtures must set the fixture DSN exactly once, to the service container:\n%s", authG5aDSNLine)
	}
	if n := strings.Count(readFile(t, ".github/workflows/ci.yml"), "ESHU_API_AUTH_G5A_PG_DSN:"); n != 1 {
		t.Errorf("ci.yml sets ESHU_API_AUTH_G5A_PG_DSN %d times, want only the auth-g5a-fixtures step", n)
	}
	// The shared library's transitive tree-sitter graph vendors a BSD
	// bsearch.h that does not build in C23 mode: the step env must carry
	// the gnu17 pin, as the earlier auth fixture jobs do.
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("auth-g5a-fixtures step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := jobRunScript(t, "auth-g5a-fixtures")
	if strings.Contains(script, "-list '^TestFixture_AuthG5a' | grep") {
		t.Error("the -list pipeline hides a build failure behind a bare count; capture the listing first so set -e fails on a build error")
	}
	for _, want := range []string{
		"set -euo pipefail",
		"go test ./cmd/eshu-api/ -list '^TestFixture_AuthG5a'",
		"go test -race ./cmd/eshu-api/ -run '^TestFixture_AuthG5a' -skip '^TestFixture_AuthG5aContention$' -count=1 -v",
		"go test ./cmd/eshu-api/ -run '^TestFixture_AuthG5aContention$' -count=1 -v",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("auth-g5a-fixtures run lacks %q", want)
		}
	}
	if strings.Count(script, "-race") != 1 {
		t.Error("auth-g5a-fixtures must run exactly one -race step (every suite but the contention burst)")
	}
}

// TestAuthG5aFixturesFailOnSkip runs the job's own script against a fake
// `go` (fakeGo, ci_postgres_lanes_test.go): only a log where every listed
// fixture passes and nothing skips may exit 0.
func TestAuthG5aFixturesFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := jobRunScript(t, "auth-g5a-fixtures")
	nine := []string{
		"TestFixture_AuthG5aDifferential", "TestFixture_AuthG5aStoreDown", "TestFixture_AuthG5aNegativeGrants",
		"TestFixture_AuthG5aContention", "TestFixture_AuthG5aReadYourWrites", "TestFixture_AuthG5aLockoutAcrossReplicas",
		"TestFixture_AuthG5aTOTPBeginConfirmSameDEK", "TestFixture_AuthG5aLoginConsumesBootstrapEnvelope",
		"TestFixture_AuthG5aAuditSurvivesExpiredRequest",
	}
	var allPass strings.Builder
	for _, name := range nine {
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
		{name: "every fixture passes", listed: nine, log: pass, wantOK: true},
		{name: "fixture skips", listed: nine, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG5aStoreDown", "--- SKIP: TestFixture_AuthG5aStoreDown", 1)},
		{name: "subtest skips", listed: nine, log: pass + "    --- SKIP: TestFixture_AuthG5aDifferential/leg (0.00s)\n"},
		{name: "fixture absent from log", listed: nine, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG5aContention (0.10s)\n", "", 1)},
		{name: "too few fixtures listed", listed: nine[:8], log: pass},
		{name: "go test fails", listed: nine, log: pass, code: 1},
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
