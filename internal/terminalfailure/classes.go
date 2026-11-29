// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terminalfailure

import (
	"regexp"
	"slices"
	"strings"
)

// The tables below mirror core
// go/internal/status/collector/terminal_failure_classes.go at eshu
// 826eb8b9d2; TestClassTablesMatchUpstream derives each one from the
// pinned copy. The core file documents the writer that persists every
// class; this mirror carries the values only.

// UnknownFailureToken is the bounded value a failure class or operation
// takes when the persisted token is empty, outside the allowlist, or not
// shaped like a bounded operation token.
const UnknownFailureToken = "unknown"

// ExtensionDefinedFailureToken is the one bounded class a collector kind
// that is not first-party (or an extension-hosted instance) reports for
// a failure class it defines itself.
const ExtensionDefinedFailureToken = "extension_defined"

// extensionFailureClassPattern is the shape the extension host enforces
// on a class an extension reports.
var extensionFailureClassPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,95}$`)

// commonFailureClasses is every class persisted on a terminal work item
// whatever the collector kind.
var commonFailureClasses = []string{
	"auth_denied", "not_found", "rate_limited", "terminal", "retryable",
	"attempt_budget_exhausted", "identity_mismatch", "collect_failure", "commit_failure",
	"expired_lease_budget_exhausted", "operator_retired_unclaimed",
	"run_age_bound_exceeded",
}

// registryFailureClasses are the bounded classes the registry
// satellites persist.
var registryFailureClasses = []string{
	"registry_auth_denied", "registry_not_found", "registry_rate_limited",
	"registry_retryable_failure", "registry_canceled", "registry_terminal_failure",
}

// kindFailureClasses holds, per first-party collector kind, the classes
// that kind's own writer persists beyond the common set. Keys are the
// core scope.Collector* values.
var kindFailureClasses = map[string][]string{
	"jira":             {"permission_hidden", "deleted", "archived"},
	"aws":              {"permission_denied", "unsupported_permission", "stale_fence"},
	"oci_registry":     registryFailureClasses,
	"sbom_attestation": registryFailureClasses,
	"package_registry": append(
		slices.Clone(registryFailureClasses), "registry_metadata_too_large"),
	"vulnerability_intelligence": {"non_retryable"},
	"scanner_worker": {
		"analyzer_failed", "cpu_limit_exceeded", "memory_limit_exceeded", "timeout",
		"input_limit_exceeded", "file_limit_exceeded", "fact_limit_exceeded",
		"target_unavailable", "unsupported_target", "source_unavailable", "commit_failed",
	},
	"terraform_state": {"waiting_on_git_generation"},
}

// extensionHostFailureClasses are the classes the extension host itself
// writes; every kind admits them.
var extensionHostFailureClasses = []string{
	"invalid_claim", "invalid_result", "launch_failure", "source_state_record",
	"status_record",
	"ghsa_window_no_progress", "ghsa_window_unarmed", "ghsa_window_held",
	"ghsa_covered_through_out_of_range", "ghsa_cache_replay",
	"nvd_baseline_window_writer_armed",
	"nvd_baseline_seed_rollback",
}

// collectorKinds mirrors core scope.AllCollectorKinds, in core order.
var collectorKinds = []string{
	"git", "aws", "azure", "gcp", "terraform_state", "webhook", "documentation",
	"oci_registry", "package_registry", "vulnerability_intelligence", "sbom_attestation",
	"security_alert", "ci_cd_run", "pagerduty", "jira", "scanner_worker",
	"semantic_extraction", "kubernetes_live", "vault_live", "prometheus_mimir",
	"tempo", "grafana", "loki",
}

// firstPartyKinds is every collector kind the platform ships, so a
// first-party kind is never mistaken for an extension.
var firstPartyKinds = func() map[string]struct{} {
	out := make(map[string]struct{}, len(collectorKinds))
	for _, kind := range collectorKinds {
		out[kind] = struct{}{}
	}
	return out
}()

// BoundedFailureClassForInstance returns class when the instance may
// report it and UnknownFailureToken otherwise. Every instance reports
// the common and extension-host classes as they are, and a first-party
// kind adds its own. An instance whose kind is not first-party, or
// whose extensionHosted signal is set, also collapses any other class
// matching the extension host's pattern to ExtensionDefinedFailureToken.
// Free text, an empty class, and a class only another kind owns read
// UnknownFailureToken, so no persisted text reaches a response.
// The body equals core (TestBoundingFunctionsMatchUpstream).
func BoundedFailureClassForInstance(collectorKind string, class string, extensionHosted bool) string {
	kind := strings.TrimSpace(collectorKind)
	class = strings.TrimSpace(class)
	if slices.Contains(commonFailureClasses, class) || slices.Contains(extensionHostFailureClasses, class) {
		return class
	}
	if _, ok := firstPartyKinds[kind]; ok {
		if slices.Contains(kindFailureClasses[kind], class) {
			return class
		}
		if !extensionHosted {
			return UnknownFailureToken
		}
	}
	if extensionFailureClassPattern.MatchString(class) {
		return ExtensionDefinedFailureToken
	}
	return UnknownFailureToken
}
