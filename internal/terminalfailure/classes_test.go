// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terminalfailure

import (
	"math"
	"strings"
	"testing"
	"time"
)

// TestBoundedFailureClassForInstanceMatrix pins the bounding rules the
// collector-failures list applies to every raw class: common and
// extension-host classes pass for every kind, a first-party kind adds
// only its own classes, an extension-hosted instance or a non
// first-party kind collapses a pattern-shaped class to
// extension_defined, and free text, empty, or another kind's class
// reads unknown.
func TestBoundedFailureClassForInstanceMatrix(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		kind, class string
		hosted      bool
		want        string
	}{
		{"git", "auth_denied", false, "auth_denied"},
		{" git ", " rate_limited ", false, "rate_limited"},
		{"jira", "launch_failure", false, "launch_failure"},
		{"jira", "permission_hidden", false, "permission_hidden"},
		{"aws", "permission_hidden", false, UnknownFailureToken},
		{"package_registry", "registry_metadata_too_large", false, "registry_metadata_too_large"},
		{"oci_registry", "registry_metadata_too_large", false, UnknownFailureToken},
		{"scanner_worker", "timeout", false, "timeout"},
		{"jira", "my.custom-class", false, UnknownFailureToken},
		{"jira", "my.custom-class", true, ExtensionDefinedFailureToken},
		{"jira", "permission_hidden", true, "permission_hidden"},
		{"acme_extension", "my.custom-class", false, ExtensionDefinedFailureToken},
		{"acme_extension", "permission_hidden", false, ExtensionDefinedFailureToken},
		{"acme_extension", "Free Text: 403 from https://x", false, UnknownFailureToken},
		{"acme_extension", "", true, UnknownFailureToken},
		{"git", "", false, UnknownFailureToken},
		{"acme_extension", strings.Repeat("a", 97), false, UnknownFailureToken},
		{"acme_extension", strings.Repeat("a", 96), false, ExtensionDefinedFailureToken},
	} {
		if got := BoundedFailureClassForInstance(tc.kind, tc.class, tc.hosted); got != tc.want {
			t.Errorf("BoundedFailureClassForInstance(%q, %q, %v) = %q, want %q", tc.kind, tc.class, tc.hosted, got, tc.want)
		}
	}
}

// TestBoundedFailureOperationMatrix pins the operation bound: a short
// lowercase snake_case token passes trimmed, anything else reads
// unknown.
func TestBoundedFailureOperationMatrix(t *testing.T) {
	t.Parallel()

	for operation, want := range map[string]string{
		"fetch_page":              "fetch_page",
		"  commit_2 ":             "commit_2",
		"":                        UnknownFailureToken,
		"Fetch":                   UnknownFailureToken,
		"GET https://x/y":         UnknownFailureToken,
		"a-b":                     UnknownFailureToken,
		strings.Repeat("a", 48):   strings.Repeat("a", 48),
		strings.Repeat("a", 49):   UnknownFailureToken,
		"stage\nAuthorization: x": UnknownFailureToken,
	} {
		if got := BoundedFailureOperation(operation); got != want {
			t.Errorf("BoundedFailureOperation(%q) = %q, want %q", operation, got, want)
		}
	}
}

// TestCutoffWindow pins the window: 3 x scan interval with a 30 minute
// floor, a non-positive interval falling back to the reconcile default
// (which the floor covers), and an interval whose triple overflows
// saturating instead of wrapping.
func TestCutoffWindow(t *testing.T) {
	t.Parallel()

	asOf := time.Date(2026, 11, 29, 12, 0, 0, 0, time.FixedZone("x", 3600))
	for _, tc := range []struct {
		name     string
		interval time.Duration
		want     time.Time
	}{
		{"zero uses the floor", 0, asOf.UTC().Add(-30 * time.Minute)},
		{"negative uses the floor", -time.Hour, asOf.UTC().Add(-30 * time.Minute)},
		{"short interval uses the floor", time.Minute, asOf.UTC().Add(-30 * time.Minute)},
		{"long interval triples", time.Hour, asOf.UTC().Add(-3 * time.Hour)},
		{"overflow saturates", time.Duration(math.MaxInt64), asOf.UTC().Add(-time.Duration(math.MaxInt64))},
	} {
		got := Cutoff(asOf, tc.interval)
		if !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("%s: Cutoff = %v, want %v in UTC", tc.name, got, tc.want)
		}
	}
	if DefaultReconcileInterval != 30*time.Second {
		t.Errorf("DefaultReconcileInterval = %v", DefaultReconcileInterval)
	}
}
