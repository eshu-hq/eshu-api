// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// postgresMirrorRef is the org's GHCR mirror of the PostgreSQL 18.7 index
// the Postgres lanes pin (eshu-hq/eshu-api#545). The digest is the same
// one the lanes used on Docker Hub: this swap changes the registry, not
// the server version. TestPostgresLanesShareOnePinnedImage compares the
// lanes to this literal so a silent move back to an older index fails.
const postgresMirrorRef = "ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71"

var postgresServiceImage = regexp.MustCompile(`(?m)^        image: ghcr\.io/eshu-hq/ci-postgres-alpine@sha256:[0-9a-f]{64}$`)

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

// postgresLanes are the jobs that start the pinned PostgreSQL service
// container; the ci.yml header names the same twenty.
var postgresLanes = []string{
	"live-postgres", "live-postgres-supplychain", "live-postgres-supplychain-impact",
	"live-postgres-supplychain-sweeps", "live-postgres-status", "live-impact",
	"live-postgres-content", "live-postgres-search", "live-postgres-w8bnarrow-pg",
	"auth-g2-fixtures", "auth-g3-fixtures", "auth-g4-fixtures", "auth-g5a-fixtures",
	"auth-g5b-fixtures", "auth-g6a-fixtures", "auth-g6b-fixtures", "auth-g6c-fixtures",
	"auth-g6d-fixtures", "auth-g7a-fixtures", "auth-g7b-fixtures",
}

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
