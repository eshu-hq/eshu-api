// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	terraformcatalog "github.com/eshu-hq/eshu-api/internal/pgstore/terraform/catalog"
)

const defaultProviderRegistryHost = "registry.terraform.io"

var (
	registryModulePattern  = regexp.MustCompile(`^[a-z0-9._-]+/[a-z0-9._-]+/[a-z0-9._-]+(?://.*)?$`)
	privateRegistryPattern = regexp.MustCompile(`^[a-z0-9.-]+\.[a-z]{2,}/[a-z0-9._-]+/[a-z0-9._-]+/[a-z0-9._-]+(?://.*)?$`)
	stateProviderAddrRe    = regexp.MustCompile(`provider\["([^"]+)"\]`)
)

// normalizeProviderSource canonicalizes a Terraform provider source address to
// lowercase <hostname>/<namespace>/<type>, defaulting missing hostname to
// registry.terraform.io and bare provider names to hashicorp/<name>.
func normalizeProviderSource(raw, fallbackName string) string {
	s := strings.TrimSpace(raw)
	if m := stateProviderAddrRe.FindStringSubmatch(s); len(m) == 2 {
		s = strings.TrimSpace(m[1])
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		s = strings.TrimSpace(fallbackName)
	}
	if s == "" {
		return ""
	}
	s = strings.ToLower(strings.Trim(s, "/"))
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 1:
		return defaultProviderRegistryHost + "/hashicorp/" + parts[0]
	case 2:
		return defaultProviderRegistryHost + "/" + parts[0] + "/" + parts[1]
	default:
		return strings.Join(parts, "/")
	}
}

// classifyModuleSource classifies a Terraform/Terragrunt module source into
// registry, git, or local, returns its canonical normalized_source, and
// extracts any ?ref=<value> pin on git URLs or ?version=<value> pin on
// registry / Terragrunt tfr:/// sources.
func classifyModuleSource(raw string) (normalized string, sourceKind string, versionRef string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", ""
	}
	if isLocalModuleSource(trimmed) {
		return normalizeLocalModuleSource(trimmed), terraformcatalog.ModuleSourceKindLocal, ""
	}
	if isGitModuleSource(trimmed) {
		norm, ref := normalizeGitModuleSource(trimmed)
		return norm, terraformcatalog.ModuleSourceKindGit, ref
	}
	if isRegistryModuleSource(trimmed) {
		norm, ver := normalizeRegistryModuleSource(trimmed)
		return norm, terraformcatalog.ModuleSourceKindRegistry, ver
	}
	return trimmed, terraformcatalog.ModuleSourceKindLocal, ""
}

func isLocalModuleSource(s string) bool {
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "/") {
		return true
	}
	for _, helper := range []string{
		"${path.module}",
		"${path.root}",
		"${get_repo_root()}",
		"${get_parent_terragrunt_dir()}",
		"${get_terragrunt_dir()}",
		"${path_relative_to_include()}",
	} {
		if strings.HasPrefix(s, helper) {
			return true
		}
	}
	return false
}

func normalizeLocalModuleSource(s string) string {
	cleaned := strings.TrimRight(strings.TrimSpace(s), "/")
	if cleaned == "" {
		return "."
	}
	if strings.HasPrefix(cleaned, "./") {
		rest := path.Clean(strings.TrimPrefix(cleaned, "./"))
		if rest == "." {
			return "./"
		}
		return "./" + rest
	}
	if strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return path.Clean(cleaned)
	}
	return cleaned
}

func isGitModuleSource(s string) bool {
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "git::") ||
		strings.HasPrefix(lower, "git@") ||
		strings.HasPrefix(lower, "ssh://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "hg::") ||
		strings.HasPrefix(lower, "github.com/") ||
		strings.HasPrefix(lower, "gitlab.com/") ||
		strings.HasPrefix(lower, "bitbucket.org/") {
		return true
	}
	base, _, _ := strings.Cut(lower, "?")
	base, _, _ = strings.Cut(base, "//")
	return strings.HasSuffix(base, ".git")
}

func normalizeGitModuleSource(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	lowerPrefix := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lowerPrefix, "git::"):
		s = s[len("git::"):]
	case strings.HasPrefix(lowerPrefix, "hg::"):
		s = s[len("hg::"):]
	}

	var ref string
	if beforeQ, query, hasQ := strings.Cut(s, "?"); hasQ {
		s = beforeQ
		if vals, err := url.ParseQuery(query); err == nil {
			ref = strings.TrimSpace(vals.Get("ref"))
		}
	}

	var subdir string
	if idx := findTerraformSubdirIndex(s); idx >= 0 {
		subdir = strings.Trim(s[idx+2:], "/")
		s = s[:idx]
	}

	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "https://"):
		s = s[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		s = s[len("http://"):]
	case strings.HasPrefix(lower, "ssh://"):
		s = s[len("ssh://"):]
	}
	if strings.HasPrefix(strings.ToLower(s), "git@") {
		s = s[len("git@"):]
		if host, repoPath, ok := strings.Cut(s, ":"); ok {
			s = host + "/" + strings.TrimLeft(repoPath, "/")
		}
	}
	if atIdx := strings.Index(s, "@"); atIdx >= 0 {
		if slashIdx := strings.Index(s, "/"); slashIdx < 0 || atIdx < slashIdx {
			s = s[atIdx+1:]
		}
	}

	s = strings.TrimRight(s, "/")
	if strings.HasSuffix(strings.ToLower(s), ".git") {
		s = s[:len(s)-4]
	}
	s = strings.ToLower(s)
	if subdir != "" {
		return s + "//" + subdir, ref
	}
	return s, ref
}

func findTerraformSubdirIndex(s string) int {
	start := 0
	if schemeIdx := strings.Index(s, "://"); schemeIdx >= 0 {
		start = schemeIdx + 3
	}
	if idx := strings.Index(s[start:], "//"); idx >= 0 {
		return start + idx
	}
	return -1
}

func isRegistryModuleSource(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(lower, "tfr:///") {
		return true
	}
	base, _, _ := strings.Cut(lower, "?")
	return registryModulePattern.MatchString(base) || privateRegistryPattern.MatchString(base)
}

func normalizeRegistryModuleSource(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	var version string
	if beforeQ, query, hasQ := strings.Cut(s, "?"); hasQ {
		s = beforeQ
		if vals, err := url.ParseQuery(query); err == nil {
			version = strings.TrimSpace(vals.Get("version"))
		}
	}
	lower := strings.ToLower(s)
	lower = strings.TrimPrefix(lower, "tfr:///")
	lower = strings.TrimPrefix(lower, defaultProviderRegistryHost+"/")
	return strings.TrimRight(lower, "/"), version
}
