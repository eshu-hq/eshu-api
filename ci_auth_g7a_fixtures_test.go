// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// authG7aDSNLine is the only place a workflow may name the auth-G7a
// fixture DSN: the auth-g7a-fixtures step env, pointed at the job's own
// service container (eshu-hq/eshu-api#606).
const authG7aDSNLine = "          ESHU_API_AUTH_G7A_PG_DSN: postgres://postgres:authg7a@localhost:5432/postgres?sslmode=disable\n"

// TestAuthG7aFixturesJobShape pins the #606 live-differential lane: it
// needs the classifier, runs on the run-test gate, gets a digest-pinned
// throwaway PostgreSQL, points the fixture DSN only at that container,
// and runs the suites under -race.
func TestAuthG7aFixturesJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "auth-g7a-fixtures")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("auth-g7a-fixtures must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("auth-g7a-fixtures gate drifted from the run-test gate %q", gate)
	}
	if !postgresServiceImage.MatchString(body) {
		t.Error("auth-g7a-fixtures needs the ghcr.io/eshu-hq/ci-postgres-alpine service pinned by sha256 digest")
	}
	if strings.Count(body, authG7aDSNLine) != 1 {
		t.Errorf("auth-g7a-fixtures must set the fixture DSN exactly once, to the service container:\n%s", authG7aDSNLine)
	}
	if n := strings.Count(readFile(t, ".github/workflows/ci.yml"), "ESHU_API_AUTH_G7A_PG_DSN:"); n != 1 {
		t.Errorf("ci.yml sets ESHU_API_AUTH_G7A_PG_DSN %d times, want only the auth-g7a-fixtures step", n)
	}
	// The shared library's transitive tree-sitter graph vendors a BSD
	// bsearch.h that does not build in C23 mode (the runner's default
	// toolchain): the step env must carry the gnu17 pin, as the earlier
	// auth fixture jobs and coreserve-consumer do.
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("auth-g7a-fixtures step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := jobRunScript(t, "auth-g7a-fixtures")
	if strings.Contains(script, "-list '^TestFixture_AuthG7a' | grep") {
		t.Error("the -list pipeline hides a build failure behind a bare count; capture the listing first so set -e fails on a build error")
	}
	for _, want := range []string{
		"set -euo pipefail",
		"go test ./cmd/eshu-api/ -list '^TestFixture_AuthG7a'",
		"go test -race ./cmd/eshu-api/ -run '^TestFixture_AuthG7a' -count=1 -v",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("auth-g7a-fixtures run lacks %q", want)
		}
	}
}

// TestAuthG7aFixturesFailOnSkip runs the job's own script against a fake
// `go` (fakeGo, ci_postgres_lanes_test.go): only a log where every listed
// fixture passes and nothing skips may exit 0.
func TestAuthG7aFixturesFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := jobRunScript(t, "auth-g7a-fixtures")
	ten := []string{
		"TestFixture_AuthG7aDifferential", "TestFixture_AuthG7aStoreDown", "TestFixture_AuthG7aNegativeGrants",
		"TestFixture_AuthG7aReadYourWrites", "TestFixture_AuthG7aStartOnOneReplicaCallbackOnTheOther",
		"TestFixture_AuthG7aReplayRejected", "TestFixture_AuthG7aContention", "TestFixture_AuthG7aReaderACSNeedsTwoConnections",
		"TestFixture_AuthG7aRealLibraryLogsCarryNoSecrets", "TestFixture_AuthG7aMetadataURLNoEgress",
	}
	var allPass strings.Builder
	for _, name := range ten {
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
		{name: "every fixture passes", listed: ten, log: pass, wantOK: true},
		{name: "fixture skips", listed: ten, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG7aStoreDown", "--- SKIP: TestFixture_AuthG7aStoreDown", 1)},
		{name: "subtest skips", listed: ten, log: pass + "    --- SKIP: TestFixture_AuthG7aDifferential/leg (0.00s)\n"},
		{name: "fixture absent from log", listed: ten, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG7aContention (0.10s)\n", "", 1)},
		{name: "too few fixtures listed", listed: ten[:9], log: pass},
		{name: "go test fails", listed: ten, log: pass, code: 1},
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
