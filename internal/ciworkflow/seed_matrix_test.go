// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// TestAPISeedMatrixTargetsInternalCIWorkflow pins scripts/api-seed-matrix.sh so
// every seeded ciworkflow file lives under internal/ciworkflow/ rather than the
// repository root.
func TestAPISeedMatrixTargetsInternalCIWorkflow(t *testing.T) {
	t.Parallel()

	path := repoPath("scripts", "api-seed-matrix.sh")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(raw)

	seedDirLine := regexp.MustCompile(`(?m)^SEED_DIR="internal/ciworkflow"$`)
	if !seedDirLine.MatchString(src) {
		t.Fatalf("%s must define SEED_DIR=\"internal/ciworkflow\"", path)
	}

	requiredSeeds := []string{
		"zz_seed_vet.go",
		"zz_seed_lint.go",
		"zz_seed_format.go",
		"zz_seed_race_test.go",
		"zz_seed_cap.go",
	}
	for _, seed := range requiredSeeds {
		prefixed := `"${SEED_DIR}/` + seed + `"`
		if !strings.Contains(src, prefixed) {
			t.Errorf("%s missing %s", path, prefixed)
		}
		if !strings.Contains(src, "rm -f "+prefixed) {
			t.Errorf("%s missing cleanup rm -f %s", path, prefixed)
		}
	}

	unprefixedSeed := regexp.MustCompile(`(^|[^/])zz_seed_[a-z_]+\.go`)
	for i, line := range strings.Split(src, "\n") {
		if !unprefixedSeed.MatchString(line) {
			continue
		}
		if strings.Contains(line, "SEED_DIR") || strings.Contains(line, "rg -q") {
			continue
		}
		t.Errorf("%s:%d references unprefixed root zz_seed_*.go path: %s", path, i+1, strings.TrimSpace(line))
	}

	testScript := repoPath("scripts", "test-api-seed-matrix.sh")
	if out, err := exec.Command("bash", testScript).CombinedOutput(); err != nil {
		t.Fatalf("bash %s failed: %v\n%s", testScript, err, out)
	}
}
