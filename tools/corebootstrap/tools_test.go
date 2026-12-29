// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package corebootstrap

import (
	"os"
	"strings"
	"testing"
)

// TestToolsBuildTagAndCoreModulePin pins that tools.go keeps the
// github.com/eshu-hq/eshu/go module requirement behind a //go:build tools
// constraint so normal builds never compile the core telemetry tree.
func TestToolsBuildTagAndCoreModulePin(t *testing.T) {
	t.Parallel()

	toolsSrc, err := os.ReadFile("tools.go")
	if err != nil {
		t.Fatalf("read tools.go: %v", err)
	}
	if !strings.Contains(string(toolsSrc), "//go:build tools") {
		t.Fatalf("tools.go must carry //go:build tools constraint")
	}
	if !strings.Contains(string(toolsSrc), `"github.com/eshu-hq/eshu/go/pkg/log"`) {
		t.Fatalf("tools.go must import github.com/eshu-hq/eshu/go/pkg/log to retain the pinned module")
	}

	goMod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if !strings.Contains(string(goMod), "github.com/eshu-hq/eshu/go ") {
		t.Fatalf("go.mod must require github.com/eshu-hq/eshu/go")
	}
	if strings.Contains(string(goMod), "coreserve") {
		t.Fatalf("go.mod must not require retired coreserve module")
	}
}
