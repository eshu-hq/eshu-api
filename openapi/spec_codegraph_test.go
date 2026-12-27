// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import "testing"

func TestSpec_ServesCodeGraphHostedEndpoints(t *testing.T) {
	assertServedPaths(t, map[string]map[string]string{
		"/api/v0/code/detect-changes": {"post": "detectCodeChanges"},
		"/api/v0/code/repo-map":       {"post": "getCodeRepoMap"},
	})
}
