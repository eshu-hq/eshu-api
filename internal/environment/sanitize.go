// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package environment

import "strings"

var filenameExtensions = []string{
	".yaml",
	".yml",
	".json",
	".toml",
	".tf",
	".tfvars",
	".hcl",
	".tpl",
	".helm",
	".ini",
	".conf",
	".cfg",
	".xml",
	".properties",
}

// SanitizeName rejects filename- or path-shaped strings that cannot be valid
// deployment environment names (values containing path separators or ending in
// a manifest/config file extension) and returns the trimmed value otherwise.
func SanitizeName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.ContainsAny(trimmed, `/\`) {
		return ""
	}
	lower := strings.ToLower(trimmed)
	for _, ext := range filenameExtensions {
		if strings.HasSuffix(lower, ext) {
			return ""
		}
	}
	return trimmed
}
