// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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

// glibcArtifacts are the glibc files a static cgo link can pull in. Each one
// must resolve to the target's multiarch libc6-dev, never to the unpatched
// libc6-dev-*-cross copy, which the cross compiler searches first.
var glibcArtifacts = []string{"crt1.o", "crti.o", "crtn.o", "libc.a", "libm.a", "libpthread.a", "libdl.a", "libresolv.a", "librt.a"}

// checkedGlibc returns the files a stub run asked dpkg to attribute.
func checkedGlibc(calls string) []string {
	var out []string
	for _, line := range strings.Split(calls, "\n") {
		if path, ok := strings.CutPrefix(line, "dpkg -S "); ok {
			out = append(out, filepath.Base(path))
		}
	}
	return out
}

// dockerfileStubDir holds the read-only recording stubs shared by every
// runStubbed call. It is built once in TestMain before any test goroutine
// starts, so no concurrent fork/exec can inherit an open O_WRONLY descriptor
// to a stub script and fail with ETXTBSY ("Text file busy", Go issue #22315).
var dockerfileStubDir string

func TestMain(m *testing.M) {
	dir, err := buildDockerfileStubDir()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "dockerfile_test: build stub dir: %v\n", err)
		os.Exit(1)
	}
	dockerfileStubDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func buildDockerfileStubDir() (string, error) {
	dir, err := os.MkdirTemp("", "eshu-dockerfile-stubs-*")
	if err != nil {
		return "", err
	}
	compiler := `echo "/usr/lib/stub/${1#-print-file-name=}"`
	for name, body := range map[string]string{
		"apt-get": `echo "apt-get $*" >> "$STUB_LOG"`,
		"rm":      `:`,
		"go":      `echo "go GOOS=$GOOS GOARCH=$GOARCH CC=$CC CGO_ENABLED=$CGO_ENABLED CGO_CFLAGS=$CGO_CFLAGS $*" >> "$STUB_LOG"`,
		"dpkg": `echo "dpkg $*" >> "$STUB_LOG"
[ "$1" = -S ] || exit 0
case "$2" in
  */"${STUB_FOREIGN:-none}") echo "libc6-dev-arm64-cross: $2" ;;
  */"${STUB_UNOWNED:-none}") echo "dpkg-query: no path found matching pattern $2" >&2; exit 1 ;;
  *) echo "$STUB_OWNER: $2" ;;
esac`,
		"dpkg-query":            `echo "2.36-9+deb12u14"`,
		"readlink":              `echo "$2"`,
		"x86_64-linux-gnu-gcc":  compiler,
		"aarch64-linux-gnu-gcc": compiler,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// runStubbed runs a RUN script under sh with a PATH that holds only recording
// stubs, so nothing real is installed, removed, or compiled. The compiler
// stubs resolve every file under /usr/lib/stub; dpkg attributes each path to
// $STUB_OWNER, except $STUB_FOREIGN (owned by the cross libc) and
// $STUB_UNOWNED (owned by nothing). It returns the stub call log and the exit
// error.
func runStubbed(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()

	if dockerfileStubDir == "" {
		t.Fatal("dockerfile stub directory not initialized")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + dockerfileStubDir, "STUB_LOG=" + log}, env...)
	out, runErr := cmd.CombinedOutput()
	t.Logf("script output: %s", out)
	calls, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(calls), runErr
}

// TestDockerfileBuildStageDeclaresThePlatformArgs pins the ARG
// declarations the RUN scripts read. BuildKit sets them only for a stage
// that declares them; without one the script sees an empty value, and the
// stub runs below would not notice because they inject it.
func TestDockerfileBuildStageDeclaresThePlatformArgs(t *testing.T) {
	t.Parallel()

	instructions := dockerInstructions(t)
	end := slices.IndexFunc(instructions[1:], func(in string) bool { return strings.HasPrefix(in, "FROM ") })
	if end < 0 {
		t.Fatal("Dockerfile has no second FROM")
	}
	stage := instructions[:end+1]
	for _, arg := range []string{"ARG BUILDARCH", "ARG TARGETOS", "ARG TARGETARCH"} {
		if !slices.Contains(stage, arg) {
			t.Errorf("build stage lacks %q", arg)
		}
	}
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
// script and pins its whole call sequence: a native build touches no package
// manager; a cross build registers the target architecture before refreshing
// the index (else the target libc has no candidate), then installs the
// matching compiler and the target's multiarch libc6-dev, without the
// recommended libc6-dev-*-cross; anything else is refused.
func TestDockerfileInstallsCrossToolchainOnlyWhenCrossing(t *testing.T) {
	t.Parallel()

	script := dockerRun(t, "apt-get install")
	cross := func(arch, gcc string) string {
		return "dpkg --add-architecture " + arch + "\n" +
			"apt-get update -qq\n" +
			"apt-get install -y -qq --no-install-recommends " + gcc + " libc6-dev:" + arch + "\n"
	}
	for name, tc := range map[string]struct {
		build, target string
		calls         string
		fails         bool
	}{
		"native amd64":       {build: "amd64", target: "amd64"},
		"native arm64":       {build: "arm64", target: "arm64"},
		"amd64 to arm64":     {build: "amd64", target: "arm64", calls: cross("arm64", "gcc-aarch64-linux-gnu")},
		"arm64 to amd64":     {build: "arm64", target: "amd64", calls: cross("amd64", "gcc-x86-64-linux-gnu")},
		"unsupported target": {build: "amd64", target: "riscv64", fails: true},
	} {
		calls, err := runStubbed(t, script, "BUILDARCH="+tc.build, "TARGETARCH="+tc.target)
		if failed := err != nil; failed != tc.fails {
			t.Errorf("%s: script error = %v, want failure %v", name, err, tc.fails)
		}
		if calls != tc.calls {
			t.Errorf("%s: package manager calls =\n%s\nwant\n%s", name, calls, tc.calls)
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
		calls, err := runStubbed(t, script, "TARGETOS=linux", "TARGETARCH="+arch, "STUB_OWNER=libc6-dev:"+arch)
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
	if _, err := runStubbed(t, script, "TARGETOS=linux", "TARGETARCH=riscv64", "STUB_OWNER=libc6-dev:riscv64"); err == nil {
		t.Error("compile script must refuse an unsupported target")
	}
}

// TestDockerfileLinksTheTargetsPatchedGlibc runs the real compile script
// against stub package ownership: every glibc file the static link can pull
// in must belong to libc6-dev:$TARGETARCH (the patched multiarch package, the
// same version the native build links), or the build stops before go build.
func TestDockerfileLinksTheTargetsPatchedGlibc(t *testing.T) {
	t.Parallel()

	script := dockerRun(t, "go build")
	for _, arch := range []string{"amd64", "arm64"} {
		base := []string{"TARGETOS=linux", "TARGETARCH=" + arch}
		calls, err := runStubbed(t, script, append(base, "STUB_OWNER=libc6-dev:"+arch)...)
		if err != nil {
			t.Fatalf("%s: multiarch glibc refused: %v", arch, err)
		}
		if got := checkedGlibc(calls); !slices.Equal(got, glibcArtifacts) {
			t.Errorf("%s: checked glibc files %v, want %v", arch, got, glibcArtifacts)
		}
		refused := map[string][]string{
			"another arch's libc6-dev": {"STUB_OWNER=libc6-dev:riscv64"},
			"an unowned libc.a":        {"STUB_OWNER=libc6-dev:" + arch, "STUB_UNOWNED=libc.a"},
		}
		for _, file := range glibcArtifacts {
			refused["cross-libc "+file] = []string{"STUB_OWNER=libc6-dev:" + arch, "STUB_FOREIGN=" + file}
		}
		for name, env := range refused {
			calls, err := runStubbed(t, script, append(base, env...)...)
			if err == nil {
				t.Errorf("%s: %s: compile script linked it, want refusal", arch, name)
			}
			if strings.Contains(calls, "go GOOS=") {
				t.Errorf("%s: %s: go build ran despite the refusal: %q", arch, name, calls)
			}
		}
	}
}
