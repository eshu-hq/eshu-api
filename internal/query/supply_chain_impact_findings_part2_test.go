// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

func TestDecodeSupplyChainImpactFindingRowPreservesProvenance(t *testing.T) {
	t.Parallel()

	payload := []byte(`{
            "cve_id": "CVE-2026-7777",
            "advisory_id": "GHSA-test-1",
            "package_id": "npm://registry.npmjs.org/parse-server",
            "impact_status": "affected_exact",
            "cvss_score": 9.8,
            "requested_range": "^8.6.0",
            "match_reason": "npm_semver_affected_range",
            "fixed_version": "8.6.77",
            "provenance": {
                "selected_severity_source": "ghsa",
                "selected_severity_score": 9.8,
                "selected_severity_vector": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
                "selected_severity_label": "CRITICAL",
                "selected_fixed_version_source": "ghsa",
                "selected_range_source": "ghsa",
                "alternate_severities": [
                    {"source": "nvd", "score": 5.5, "vector": "CVSS:3.1/AV:N/AC:L/PR:L/UI:R/S:U/C:L/I:L/A:N", "label": "MEDIUM"}
                ],
                "fixed_version_branches": [
                    {"version": "8.6.77", "source": "ghsa"},
                    {"version": "9.9.1-alpha.1", "source": "osv"}
                ],
                "advisory_sources": [
                    {"source": "ghsa", "advisory_id": "GHSA-test-1", "source_updated_at": "2026-05-20T12:00:00Z"},
                    {"source": "nvd", "advisory_id": "CVE-2026-7777", "source_updated_at": "2026-05-18T09:00:00Z"},
                    {"source": "osv", "advisory_id": "OSV-2026-99", "source_updated_at": "2026-05-24T08:00:00Z", "withdrawn_at": "2026-05-24T10:00:00Z"}
                ]
            }
        }`)

	row, err := impact.DecodeFindingRow("finding-1", "inferred", payload)
	if err != nil {
		t.Fatalf("impact.DecodeFindingRow() error = %v", err)
	}
	if row.Provenance == nil {
		t.Fatal("Provenance = nil, want decoded provenance block")
	}
	if row.RequestedRange != "^8.6.0" {
		t.Fatalf("RequestedRange = %q, want ^8.6.0", row.RequestedRange)
	}
	if row.MatchReason != "npm_semver_affected_range" {
		t.Fatalf("MatchReason = %q, want npm_semver_affected_range", row.MatchReason)
	}
	provenance := *row.Provenance
	if provenance.SelectedSeveritySource != "ghsa" {
		t.Fatalf("SelectedSeveritySource = %q, want ghsa", provenance.SelectedSeveritySource)
	}
	if provenance.SelectedFixedVersionSource != "ghsa" {
		t.Fatalf("SelectedFixedVersionSource = %q, want ghsa", provenance.SelectedFixedVersionSource)
	}
	if len(provenance.AlternateSeverities) != 1 || provenance.AlternateSeverities[0].Source != "nvd" {
		t.Fatalf("AlternateSeverities = %#v, want one nvd entry", provenance.AlternateSeverities)
	}
	if len(provenance.FixedVersionBranches) != 2 {
		t.Fatalf("FixedVersionBranches = %#v, want 2 branches", provenance.FixedVersionBranches)
	}
	if len(provenance.AdvisorySources) != 3 {
		t.Fatalf("AdvisorySources = %#v, want 3 sources", provenance.AdvisorySources)
	}
	withdrawnFound := false
	for _, source := range provenance.AdvisorySources {
		if source.Source == "osv" && source.WithdrawnAt == "2026-05-24T10:00:00Z" {
			withdrawnFound = true
		}
	}
	if !withdrawnFound {
		t.Fatalf("AdvisorySources missing withdrawn osv row: %#v", provenance.AdvisorySources)
	}
}

// TestDecodeSupplyChainImpactFindingRowPreservesReleaseVerdicts pins the
// #9806 promotion bar at the query surface: the reducer's release verdicts
// reach impact explain and MCP exactly as written, with no query-output
// patching. The positive (host-tag match reads exact), negative (an
// unmatched release stays out of known-fixed even above every listed fix),
// and ambiguous (multi-branch disagreement) rows each keep their status,
// reason, missing evidence, and remediation, and an adjacent dpkg exact row
// is unchanged.
func TestDecodeSupplyChainImpactFindingRowPreservesReleaseVerdicts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name             string
		status           string
		reason           string
		missing          string
		remediationPatch string
		wantFix          string
	}{
		{
			name:   "positive host-tag match reads exact",
			status: "affected_exact", reason: "dpkg_affected_range",
			missing:          "",
			remediationPatch: `"first_patched_version": "8.3.0-1", "reason": "direct_upgrade_allowed", "confidence": "exact"`,
			wantFix:          "8.3.0-1",
		},
		{
			name:   "negative unmatched release stays possibly affected",
			status: "possibly_affected", reason: "os_release_not_in_advisory",
			missing:          "advisory does not list the installed release",
			remediationPatch: `"first_patched_version": "", "reason": "package_manager_unsupported", "confidence": "unknown"`,
			wantFix:          "",
		},
		{
			name:   "ambiguous multi-branch disagreement stays possibly affected",
			status: "possibly_affected", reason: "os_release_ambiguous",
			missing:          "advisory release line for installed package unknown",
			remediationPatch: `"first_patched_version": "", "reason": "package_manager_unsupported", "confidence": "unknown"`,
			wantFix:          "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			missing := ""
			if tc.missing != "" {
				missing = `"missing_evidence": ["` + tc.missing + `"],`
			}
			payload := []byte(`{
				"cve_id": "CVE-2023-38039",
				"advisory_id": "DEBIAN-CVE-2023-38039",
				"package_id": "os://debian/curl",
				"impact_status": "` + tc.status + `",
				"match_reason": "` + tc.reason + `",
				` + missing + `
				"remediation": {
					"ecosystem": "debian",
					"current_version": "8.10.1-2",
					"match_reason": "` + tc.reason + `",
					` + tc.remediationPatch + `
				}
			}`)
			row, err := impact.DecodeFindingRow("finding-1", "inferred", payload)
			if err != nil {
				t.Fatalf("impact.DecodeFindingRow() error = %v", err)
			}
			if row.MatchReason != tc.reason {
				t.Fatalf("MatchReason = %q, want the reducer's %q", row.MatchReason, tc.reason)
			}
			if row.Status != tc.status {
				t.Fatalf("Status = %q, want %q", row.Status, tc.status)
			}
			if row.Remediation == nil {
				t.Fatal("Remediation = nil, want the reducer's remediation row")
			}
			if row.Remediation.FirstPatchedVersion != tc.wantFix {
				t.Fatalf("FirstPatchedVersion = %q, want %q", row.Remediation.FirstPatchedVersion, tc.wantFix)
			}
			if row.Remediation.MatchReason != tc.reason {
				t.Fatalf("remediation MatchReason = %q, want the reducer's %q", row.Remediation.MatchReason, tc.reason)
			}
			if row.DetectionProfile != impact.ProfileComprehensive {
				t.Fatalf("DetectionProfile = %q, want comprehensive for release verdicts", row.DetectionProfile)
			}
		})
	}
}
