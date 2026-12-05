// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// quarantineDSNLine is the only place a workflow may name the fixture
// DSN: the quarantine-fixtures step env, pointed at the job's own
// service container (eshu-hq/eshu-api#482 Q1).
const quarantineDSNLine = "          ESHU_API_N2_QUARANTINE_PG_DSN: postgres://postgres:quarantine@localhost:5432/postgres?sslmode=disable\n"

// postgresMirrorRef is the org's GHCR mirror of the PostgreSQL 18.7 index
// the three Postgres lanes pin (eshu-hq/eshu-api#545). The digest is the
// same one the lanes used on Docker Hub: this swap changes the registry,
// not the server version. TestPostgresLanesShareOnePinnedImage compares the
// lanes to this literal so a silent move back to an older index fails.
const postgresMirrorRef = "ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71"

var postgresServiceImage = regexp.MustCompile(`(?m)^        image: ghcr\.io/eshu-hq/ci-postgres-alpine@sha256:[0-9a-f]{64}$`)

// quarantineRunScript returns the body of the quarantine-fixtures step
// that runs the fixtures, dedented to column zero.
func quarantineRunScript(t *testing.T) string {
	t.Helper()

	return stepRunScript(t, "quarantine-fixtures")
}

// stepRunScript returns the body of the single `run: |` step of job,
// dedented to column zero.
func stepRunScript(t *testing.T, job string) string {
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

// TestQuarantineFixturesJobShape pins the #482 live-fixture lane: it
// needs the classifier, runs on the run-test gate, gets a digest-pinned
// throwaway PostgreSQL, and points the fixture DSN only at that
// container.
func TestQuarantineFixturesJobShape(t *testing.T) {
	t.Parallel()

	body := block(t, "quarantine-fixtures")
	if !strings.Contains(body, "\n    needs: [changes]\n") {
		t.Error("quarantine-fixtures must need exactly [changes]")
	}
	gate := strings.TrimSuffix(strings.TrimPrefix(retiredGates["run-test"], "${{ "), " }}")
	if !strings.Contains(body, "\n    if: "+gate+"\n") {
		t.Errorf("quarantine-fixtures gate drifted from the run-test gate %q", gate)
	}
	if !postgresServiceImage.MatchString(body) {
		t.Error("quarantine-fixtures needs the ghcr.io/eshu-hq/ci-postgres-alpine service pinned by sha256 digest")
	}
	if strings.Count(body, quarantineDSNLine) != 1 {
		t.Errorf("quarantine-fixtures must set the fixture DSN exactly once, to the service container:\n%s", quarantineDSNLine)
	}
	script := quarantineRunScript(t)
	for _, want := range []string{
		"set -euo pipefail",
		"go test ./internal/sessionstore/ -list '^TestFixture_'",
		"go test ./internal/sessionstore/ -run 'TestFixture_|TestQuarantine_' -count=1 -v",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("quarantine-fixtures run lacks %q", want)
		}
	}
}

// fakeGo writes a stand-in `go` that lists the given fixtures and
// prints the given test log, exiting with code.
func fakeGo(t *testing.T, listed []string, log string, code int) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "list.txt"), []byte(strings.Join(listed, "\n")+"\nok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "log.txt"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	stub := "#!/usr/bin/env bash\nfor a in \"$@\"; do [ \"$a\" = -list ] && { cat '" + dir + "/list.txt'; exit 0; }; done\n" +
		"cat '" + dir + "/log.txt'\nexit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(stub), 0o700); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	return dir
}

// TestQuarantineFixturesFailOnSkip runs the job's own script against a
// fake `go`: only a log where every listed fixture passes and nothing
// skips may exit 0.
func TestQuarantineFixturesFailOnSkip(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to execute the workflow script: %v", err)
	}
	script := quarantineRunScript(t)
	four := []string{"TestFixture_Postgres", "TestFixture_LoginState", "TestFixture_LoginStatePurge", "TestFixture_QuarantineRefuses"}
	allPass := "=== RUN   TestFixture_Postgres\n--- PASS: TestFixture_Postgres (0.10s)\n" +
		"--- PASS: TestFixture_LoginState (0.10s)\n--- PASS: TestFixture_LoginStatePurge (0.10s)\n" +
		"--- PASS: TestFixture_QuarantineRefuses (0.30s)\n--- PASS: TestQuarantine_NoRuntimeExecutor (0.01s)\nPASS\n"
	cases := []struct {
		name   string
		listed []string
		log    string
		code   int
		wantOK bool
	}{
		{name: "every fixture passes", listed: four, log: allPass, wantOK: true},
		{name: "fixture skips", listed: four, log: strings.Replace(allPass, "--- PASS: TestFixture_QuarantineRefuses", "--- SKIP: TestFixture_QuarantineRefuses", 1)},
		{name: "subtest skips", listed: four, log: allPass + "    --- SKIP: TestFixture_Postgres/apply (0.00s)\n"},
		{name: "fixture absent from log", listed: four, log: strings.Replace(allPass, "--- PASS: TestFixture_LoginState (0.10s)\n", "", 1)},
		{name: "too few fixtures listed", listed: four[:3], log: allPass},
		{name: "go test fails", listed: four, log: allPass, code: 1},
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

// postgresLanes are the jobs that start the pinned PostgreSQL service
// container; the ci.yml header names the same twenty-one.
var postgresLanes = []string{"quarantine-fixtures", "live-postgres", "live-postgres-supplychain", "live-postgres-supplychain-impact", "live-postgres-supplychain-sweeps", "live-postgres-status", "live-impact", "live-postgres-content", "live-postgres-search", "live-postgres-w8bnarrow-pg", "auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures", "auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures", "auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures"}

// TestPostgresLanesShareOnePinnedImage keeps the header's claim true: every
// PostgreSQL lane carries the same digest pin exactly once, and the header
// records that reference verbatim. A partial bump would leave the lanes on
// different PostgreSQL minors (eshu-hq/eshu-api#545). The dual-store
// lanes (live-postgres-status since PR5, live-impact since census L8)
// additionally carry the pinned Neo4j service image, and no lane carries
// any other service image.
func TestPostgresLanesShareOnePinnedImage(t *testing.T) {
	t.Parallel()

	want := strings.TrimSpace(postgresServiceImage.FindString(block(t, postgresLanes[0])))
	if want == "" {
		t.Fatalf("%s has no digest-pinned ghcr.io/eshu-hq/ci-postgres-alpine service image", postgresLanes[0])
	}
	for _, job := range postgresLanes {
		body := block(t, job)
		wantImages := 1
		if job == "live-postgres-status" || job == "live-impact" {
			wantImages = 2
			if !strings.Contains(body, "\n"+liveNeo4jImageLine) {
				t.Errorf("%s: second service image is not the pinned Neo4j image", job)
			}
		}
		if n := strings.Count(body, "\n        image: "); n != wantImages || !strings.Contains(body, "\n        "+want+"\n") {
			t.Errorf("%s: %d service image line(s); want %d including exactly one equal to the %s pin %q", job, n, wantImages, postgresLanes[0], want)
		}
	}
	ref := strings.TrimPrefix(want, "image: ")
	if ref != postgresMirrorRef {
		t.Errorf("postgres lane image = %q, want the PostgreSQL 18.7 mirror %q", ref, postgresMirrorRef)
	}
	header, _, ok := strings.Cut(readFile(t, ".github/workflows/ci.yml"), "\nname: ci\n")
	if !ok || !strings.Contains(header, "\n#     "+ref+"\n") {
		t.Errorf("ci.yml header does not record the pinned service image %s", ref)
	}
}
