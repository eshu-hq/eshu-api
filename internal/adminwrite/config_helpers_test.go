// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

// envMap returns a getenv backed by a fixed map.
func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}
