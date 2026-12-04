// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// pinnedFrom matches a FROM instruction whose image is pinned by digest.
var pinnedFrom = regexp.MustCompile(`^FROM (--platform=\S+ )?\S+@sha256:[0-9a-f]{64}( AS \S+)?$`)

// dockerInstructions returns the Dockerfile instructions in order, with
// comment lines dropped and backslash continuations joined.
func dockerInstructions(t *testing.T) []string {
	t.Helper()

	var (
		out     []string
		pending string
	)
	for _, line := range strings.Split(readFile(t, "Dockerfile"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if head, more := strings.CutSuffix(line, `\`); more {
			pending += head
			continue
		}
		out = append(out, pending+line)
		pending = ""
	}
	return out
}

// dockerRun returns the script of the only RUN instruction containing marker.
func dockerRun(t *testing.T, marker string) string {
	t.Helper()

	var found []string
	for _, in := range dockerInstructions(t) {
		if script, ok := strings.CutPrefix(in, "RUN "); ok && strings.Contains(script, marker) {
			found = append(found, script)
		}
	}
	if len(found) != 1 {
		t.Fatalf("Dockerfile has %d RUN instructions containing %q, want 1", len(found), marker)
	}
	return found[0]
}

// runStubbed runs a RUN script under sh with a PATH that holds only recording
// stubs, so nothing real is installed, removed, or compiled. It returns the
// stub call log and the exit error.
func runStubbed(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()

	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	for name, body := range map[string]string{
		"apt-get": `echo "apt-get $*" >> "$STUB_LOG"`,
		"rm":      `:`,
		"go":      `echo "go GOOS=$GOOS GOARCH=$GOARCH CC=$CC CGO_ENABLED=$CGO_ENABLED CGO_CFLAGS=$CGO_CFLAGS $*" >> "$STUB_LOG"`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + dir, "STUB_LOG=" + log}, env...)
	out, runErr := cmd.CombinedOutput()
	t.Logf("script output: %s", out)
	calls, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(calls), runErr
}

// TestDockerfileBuildStageRunsOnTheBuildPlatform pins the cross-compile
// shape: the build stage runs natively on the builder so no compile happens
// under emulation, while the runtime stage follows the target platform.
func TestDockerfileBuildStageRunsOnTheBuildPlatform(t *testing.T) {
	t.Parallel()

	var froms []string
	for _, in := range dockerInstructions(t) {
		if strings.HasPrefix(in, "FROM ") {
			froms = append(froms, in)
		}
	}
	if len(froms) != 2 {
		t.Fatalf("Dockerfile has %d FROM instructions, want build and runtime: %v", len(froms), froms)
	}
	for _, from := range froms {
		if !pinnedFrom.MatchString(from) {
			t.Errorf("base image is not pinned by digest: %s", from)
		}
	}
	if !strings.HasPrefix(froms[0], "FROM --platform=$BUILDPLATFORM golang:") {
		t.Errorf("build stage must run on $BUILDPLATFORM: %s", froms[0])
	}
	if strings.Contains(froms[1], "--platform") {
		t.Errorf("runtime stage must follow the target platform: %s", froms[1])
	}
}

// TestDockerfileInstallsCrossToolchainOnlyWhenCrossing runs the real install
// script: a native build touches no package manager, a cross build installs
// the matching compiler and target libc, and anything else is refused.
func TestDockerfileInstallsCrossToolchainOnlyWhenCrossing(t *testing.T) {
	t.Parallel()

	script := dockerRun(t, "apt-get install")
	for name, tc := range map[string]struct {
		build, target string
		packages      []string
		fails         bool
	}{
		"native amd64":       {build: "amd64", target: "amd64"},
		"native arm64":       {build: "arm64", target: "arm64"},
		"amd64 to arm64":     {build: "amd64", target: "arm64", packages: []string{"gcc-aarch64-linux-gnu", "libc6-dev-arm64-cross"}},
		"arm64 to amd64":     {build: "arm64", target: "amd64", packages: []string{"gcc-x86-64-linux-gnu", "libc6-dev-amd64-cross"}},
		"unsupported target": {build: "amd64", target: "riscv64", fails: true},
	} {
		calls, err := runStubbed(t, script, "BUILDARCH="+tc.build, "TARGETARCH="+tc.target)
		if failed := err != nil; failed != tc.fails {
			t.Errorf("%s: script error = %v, want failure %v", name, err, tc.fails)
		}
		if len(tc.packages) == 0 && calls != "" {
			t.Errorf("%s: want no package manager calls, got %q", name, calls)
		}
		for _, pkg := range tc.packages {
			if !strings.Contains(calls, "apt-get install") || !strings.Contains(calls, pkg) {
				t.Errorf("%s: want %s installed, got %q", name, pkg, calls)
			}
		}
	}
}

// TestDockerfileCompilesForTheTargetPlatform runs the real compile script and
// pins the target selection plus the flags the release binaries also carry.
func TestDockerfileCompilesForTheTargetPlatform(t *testing.T) {
	t.Parallel()

	script := dockerRun(t, "go build")
	for arch, cc := range map[string]string{
		"amd64": "x86_64-linux-gnu-gcc",
		"arm64": "aarch64-linux-gnu-gcc",
	} {
		calls, err := runStubbed(t, script, "TARGETOS=linux", "TARGETARCH="+arch)
		if err != nil {
			t.Fatalf("%s: compile script: %v", arch, err)
		}
		for _, want := range []string{
			"GOOS=linux GOARCH=" + arch + " CC=" + cc + " CGO_ENABLED=1 CGO_CFLAGS=-std=gnu17 build",
			"-trimpath -tags netgo osusergo -ldflags -extldflags \"-static\" -o /out/eshu-api ./cmd/eshu-api",
		} {
			if !strings.Contains(calls, want) {
				t.Errorf("%s: compile call lost %q: %q", arch, want, calls)
			}
		}
	}
	if _, err := runStubbed(t, script, "TARGETOS=linux", "TARGETARCH=riscv64"); err == nil {
		t.Error("compile script must refuse an unsupported target")
	}
}
