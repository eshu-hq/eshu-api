// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAuthG5bNeverExposesReopenSetup proves eshu-api never calls ReopenSetup or
// mounts a reopen-setup HTTP route. Reopening a permanently sealed instance is
// strictly CLI-only (eshu admin reopen-setup --confirm); keeping HTTP routes
// clear of it is a binding arbiter condition on the G5b identity_write grant.
func TestAuthG5bNeverExposesReopenSetup(t *testing.T) {
	t.Parallel()

	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	forbidden := []string{"ReopenSetup", "reopen-setup"}
	err = filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		body := string(raw)
		rel, _ := filepath.Rel(repoRoot, path)
		for _, tok := range forbidden {
			if strings.Contains(body, tok) {
				t.Errorf("%s references forbidden CLI-only symbol/route %q", rel, tok)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}
