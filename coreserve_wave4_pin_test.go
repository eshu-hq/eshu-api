// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"testing"

	"github.com/eshu-hq/eshu/go/coreserve"
)

// TestWave4CoreservePin keeps github.com/eshu-hq/eshu/go/coreserve v0.9.29
// anchored in go.mod until Wave 4 removes coreserveconsumer/, tools/corebootstrap/,
// and the root coreserve require together. Active runtime packages under
// ./cmd/..., ./api/..., and ./internal/... carry zero coreserve imports.
func TestWave4CoreservePin(t *testing.T) {
	t.Parallel()
	if coreserve.GraphBackendNeo4j == "" {
		t.Fatal("expected non-empty GraphBackendNeo4j constant")
	}
}
