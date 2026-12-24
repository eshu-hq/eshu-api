// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package factmeta

import (
	"fmt"
	"maps"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

// schemaSemverPattern matches the MAJOR.MINOR.PATCH form every core fact family
// registers as its supported schema version.
var schemaSemverPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// Compatibility classifies a candidate fact schema version against the version
// a core consumer currently supports for a fact kind.
type Compatibility string

const (
	// CompatibilitySupported means the candidate version is the supported
	// version or an older same-major version a backward-compatible reader
	// accepts.
	CompatibilitySupported Compatibility = "supported"
	// CompatibilityUnsupportedMajor means the candidate version crosses a major
	// boundary, or cannot be parsed as a semantic version, and must be rejected.
	CompatibilityUnsupportedMajor Compatibility = "unsupported_major"
	// CompatibilityUnsupportedMinor means the candidate shares the supported
	// major but is ahead by minor or patch.
	CompatibilityUnsupportedMinor Compatibility = "unsupported_minor"
	// CompatibilityUnknownKind means the fact kind is not a core-owned kind with
	// a registered schema version.
	CompatibilityUnknownKind Compatibility = "unknown_kind"
)

var supportedSchemaVersions = buildSupportedSchemaVersions()

func buildSupportedSchemaVersions() map[string]string {
	out := make(map[string]string, len(factKindRegistryEntries))
	for _, entry := range factKindRegistryEntries {
		if entry.AdmissionExempt || strings.TrimSpace(entry.SchemaVersion) == "" {
			continue
		}
		out[entry.Kind] = entry.SchemaVersion
	}
	return out
}

// IsCanonicalSchemaVersion reports whether version is a canonical MAJOR.MINOR.PATCH
// fact schema version string.
func IsCanonicalSchemaVersion(version string) bool {
	if !schemaSemverPattern.MatchString(version) {
		return false
	}
	return semver.IsValid("v" + version)
}

// SchemaVersion returns the supported schema version for a registered fact kind.
func SchemaVersion(factKind string) (string, bool) {
	version, ok := supportedSchemaVersions[strings.TrimSpace(factKind)]
	return version, ok
}

// SupportedSchemaVersions returns a copy of all registered versioned fact kinds
// mapped to their supported schema versions.
func SupportedSchemaVersions() map[string]string {
	return maps.Clone(supportedSchemaVersions)
}

// ClassifySchemaVersion classifies candidate against the supported schema
// version for factKind.
func ClassifySchemaVersion(factKind, candidate string) Compatibility {
	supported, ok := SchemaVersion(factKind)
	if !ok {
		return CompatibilityUnknownKind
	}
	trimmed := strings.TrimSpace(candidate)
	if trimmed == supported {
		return CompatibilitySupported
	}
	if !schemaSemverPattern.MatchString(trimmed) {
		return CompatibilityUnsupportedMajor
	}
	wantSemver := "v" + supported
	gotSemver := "v" + trimmed
	if semver.Major(gotSemver) != semver.Major(wantSemver) {
		return CompatibilityUnsupportedMajor
	}
	if semver.Compare(gotSemver, wantSemver) > 0 {
		return CompatibilityUnsupportedMinor
	}
	return CompatibilitySupported
}

// ValidateSchemaVersion returns an error when a registered fact kind carries an
// unsupported schema version.
func ValidateSchemaVersion(factKind, candidate string) error {
	switch ClassifySchemaVersion(factKind, candidate) {
	case CompatibilitySupported, CompatibilityUnknownKind:
		return nil
	default:
		supported, _ := SchemaVersion(factKind)
		return fmt.Errorf(
			"fact kind %q schema_version %q is unsupported; core supports %q",
			factKind,
			strings.TrimSpace(candidate),
			supported,
		)
	}
}
