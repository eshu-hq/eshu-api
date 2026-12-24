// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"os"
	"strings"
)

// envPresent reports whether any of keys is set to a non-blank value in
// getenv. Lanes call this before LoadConfig, query-profile, embedder,
// or graph validation so unrelated env litter (such as a stray
// *_MAX_CONNS variable without its DSN) never refuses boot for an
// unconfigured lane.
func envPresent(getenv func(string) string, keys ...string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, k := range keys {
		if strings.TrimSpace(getenv(k)) != "" {
			return true
		}
	}
	return false
}
