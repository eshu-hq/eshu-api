// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// authG6cDSNLine is the only place a workflow may name the auth-G6c
// fixture DSN: the auth-g6c-fixtures step env, pointed at the job's own
// service container (eshu-hq/eshu-api#600).
const authG6cDSNLine = "          ESHU_API_AUTH_G6C_PG_DSN: postgres://postgres:authg6c@localhost:5432/postgres?sslmode=disable\n"

// TestAuthG6cFixturesJobShape pins the #600 live-differential lane: it
// needs the classifier, runs on the run-test gate, gets a digest-pinned
// throwaway PostgreSQL, points the fixture DSN only at that container,
// and runs the suites under -race.
func TestAuthG6cFixturesJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "auth-g6c-fixtures")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("auth-g6c-fixtures must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("auth-g6c-fixtures gate drifted from the run-test gate %q", gate)
	}
	if !postgresServiceImage.MatchString(body) {
		t.Error("auth-g6c-fixtures needs the ghcr.io/eshu-hq/ci-postgres-alpine service pinned by sha256 digest")
	}
	if strings.Count(body, authG6cDSNLine) != 1 {
		t.Errorf("auth-g6c-fixtures must set the fixture DSN exactly once, to the service container:\n%s", authG6cDSNLine)
	}
	if n := strings.Count(readFile(t, ".github/workflows/ci.yml"), "ESHU_API_AUTH_G6C_PG_DSN:"); n != 1 {
		t.Errorf("ci.yml sets ESHU_API_AUTH_G6C_PG_DSN %d times, want only the auth-g6c-fixtures step", n)
	}
	// The shared library's transitive tree-sitter graph vendors a BSD
	// bsearch.h that does not build in C23 mode (the runner's default
	// toolchain): the step env must carry the gnu17 pin, as the earlier
	// auth fixture jobs and coreserve-consumer do.
	if !strings.Contains(body, "\n          CGO_CFLAGS: -std=gnu17\n") {
		t.Error("auth-g6c-fixtures step env must pin CGO_CFLAGS: -std=gnu17 like coreserve-consumer")
	}
	script := jobRunScript(t, "auth-g6c-fixtures")
	if strings.Contains(script, "-list '^TestFixture_AuthG6c' | grep") {
		t.Error("the -list pipeline hides a build failure behind a bare count; capture the listing first so set -e fails on a build error")
	}
	for _, want := range []string{
		"set -euo pipefail",
		"go test ./cmd/eshu-api/ -list '^TestFixture_AuthG6c'",
		"go test -race ./cmd/eshu-api/ -run '^TestFixture_AuthG6c' -count=1 -v",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("auth-g6c-fixtures run lacks %q", want)
		}
	}
}

// TestAuthG6cFixturesFailOnSkip runs the job's own script against a fake
// `go` (fakeGo, ci_postgres_lanes_test.go): only a log where every listed
// fixture passes and nothing skips may exit 0.
func TestAuthG6cFixturesFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := jobRunScript(t, "auth-g6c-fixtures")
	seven := []string{
		"TestFixture_AuthG6cDifferential", "TestFixture_AuthG6cStoreDown", "TestFixture_AuthG6cNegativeGrants",
		"TestFixture_AuthG6cCannotWrite", "TestFixture_AuthG6cNoAuditRows", "TestFixture_AuthG6cSealedSecretNeverInResponse",
		"TestFixture_AuthG6cRequestLogNeverCarriesBodyQueryOrSecrets",
	}
	var allPass strings.Builder
	for _, name := range seven {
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
		{name: "every fixture passes", listed: seven, log: pass, wantOK: true},
		{name: "fixture skips", listed: seven, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG6cStoreDown", "--- SKIP: TestFixture_AuthG6cStoreDown", 1)},
		{name: "subtest skips", listed: seven, log: pass + "    --- SKIP: TestFixture_AuthG6cDifferential/leg (0.00s)\n"},
		{name: "fixture absent from log", listed: seven, log: strings.Replace(pass, "--- PASS: TestFixture_AuthG6cNoAuditRows (0.10s)\n", "", 1)},
		{name: "too few fixtures listed", listed: seven[:6], log: pass},
		{name: "go test fails", listed: seven, log: pass, code: 1},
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
