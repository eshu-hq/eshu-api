// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"reflect"
	"sort"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
)

func TestBuildSupplyChainImpactReadinessClassifiesNotConfigured(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{},
	)
	if envelope.State != packet.ReadinessStateNotConfigured {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateNotConfigured)
	}
	wantMissing := []string{packet.MissingEvidenceAdvisorySources, packet.MissingEvidenceOwnedPackages}
	sort.Strings(wantMissing)
	if !reflect.DeepEqual(envelope.MissingEvidence, wantMissing) {
		t.Fatalf("missing_evidence = %#v, want %#v", envelope.MissingEvidence, wantMissing)
	}
	if envelope.Freshness != packet.FreshnessLabelUnknown {
		t.Fatalf("freshness = %q, want %q", envelope.Freshness, packet.FreshnessLabelUnknown)
	}
	if envelope.Counts.FindingsReturned != 0 || envelope.Counts.FindingsTruncated {
		t.Fatalf("counts = %#v, want zero/false", envelope.Counts)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesEvidenceIncomplete(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 12, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.State != packet.ReadinessStateEvidenceIncomplete {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateEvidenceIncomplete)
	}
	if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceOwnedPackages) {
		t.Fatalf("missing_evidence = %#v, want owned_packages", envelope.MissingEvidence)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesReadyZeroFindings(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 12, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageConsumption, FactCount: 3, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageRegistry, FactCount: 3, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.State != packet.ReadinessStateReadyZeroFindings {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateReadyZeroFindings)
	}
	if envelope.Freshness != packet.FreshnessLabelFresh {
		t.Fatalf("freshness = %q, want %q", envelope.Freshness, packet.FreshnessLabelFresh)
	}
	if len(envelope.MissingEvidence) != 0 {
		t.Fatalf("missing_evidence = %#v, want empty", envelope.MissingEvidence)
	}
	if envelope.Counts.EvidenceFactsTotal != 18 {
		t.Fatalf("evidence_facts_total = %d, want 18", envelope.Counts.EvidenceFactsTotal)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesStaleAdvisoryAsIncomplete(t *testing.T) {
	t.Parallel()

	// Stale advisory evidence is missing evidence for the current scanner
	// answer, even when owned package and package-registry joins are fresh.
	// API and MCP callers must not receive ready_zero_findings for a
	// zero-finding page backed by stale advisory metadata.
	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 12, Freshness: packet.FreshnessLabelStale},
				{Family: packet.EvidenceFamilyPackageConsumption, FactCount: 3, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageRegistry, FactCount: 3, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.State != packet.ReadinessStateEvidenceIncomplete {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateEvidenceIncomplete)
	}
	if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceAdvisorySources) {
		t.Fatalf("missing_evidence = %#v, want advisory_sources for stale advisory metadata", envelope.MissingEvidence)
	}
	if envelope.Freshness != packet.FreshnessLabelStale {
		t.Fatalf("freshness = %q, want %q", envelope.Freshness, packet.FreshnessLabelStale)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesReadyWithFindings(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadiness(
		packet.TargetScope{CVEID: "CVE-2026-0001"},
		[]packet.FindingResult{
			{FindingID: "finding-1", Status: "affected_exact"},
			{FindingID: "finding-2", Status: "possibly_affected"},
		},
		true,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 4, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.State != packet.ReadinessStateReadyWithFindings {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateReadyWithFindings)
	}
	if !envelope.Counts.FindingsTruncated {
		t.Fatal("findings_truncated = false, want true")
	}
	if got, want := envelope.Counts.FindingsByStatus["affected_exact"], 1; got != want {
		t.Fatalf("findings_by_status[affected_exact] = %d, want %d", got, want)
	}
	if got, want := envelope.Counts.FindingsByStatus["possibly_affected"], 1; got != want {
		t.Fatalf("findings_by_status[possibly_affected] = %d, want %d", got, want)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesTargetIncomplete(t *testing.T) {
	t.Parallel()

	// target_incomplete only fires when scope-relevant advisory evidence is
	// still missing; an in-flight snapshot for any source can flip the state
	// only when the scope has no advisory facts yet.
	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			TargetIncomplete:  true,
			IncompleteReasons: []string{"nvd_paging_in_progress"},
		},
	)
	if envelope.State != packet.ReadinessStateTargetIncomplete {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateTargetIncomplete)
	}
	if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceTargetCollection) {
		t.Fatalf("missing_evidence = %#v, want target_collection_incomplete", envelope.MissingEvidence)
	}
	if got, want := envelope.IncompleteReasons, []string{"nvd_paging_in_progress"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("incomplete_reasons = %#v, want %#v", got, want)
	}
}

func TestBuildSupplyChainImpactReadinessScopeGuardsTargetIncomplete(t *testing.T) {
	t.Parallel()

	// An in-flight snapshot for an unrelated source must NOT downgrade a
	// scope whose advisory evidence is already collected. Otherwise normal
	// staggered ingestion makes ready_zero_findings unreachable.
	envelope := packet.BuildReadiness(
		packet.TargetScope{CVEID: "CVE-2026-0001"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 4, Freshness: packet.FreshnessLabelFresh},
			},
			TargetIncomplete:  true,
			IncompleteReasons: []string{"epss_refresh_in_progress"},
		},
	)
	if envelope.State != packet.ReadinessStateReadyZeroFindings {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateReadyZeroFindings)
	}
	if len(envelope.MissingEvidence) != 0 {
		t.Fatalf("missing_evidence = %#v, want empty for ready scope", envelope.MissingEvidence)
	}
	if len(envelope.IncompleteReasons) != 0 {
		t.Fatalf("incomplete_reasons = %#v, want empty for ready scope", envelope.IncompleteReasons)
	}
}

func TestBuildSupplyChainImpactReadinessClearsMissingOnReadyWithFindings(t *testing.T) {
	t.Parallel()

	// findings + missing-evidence reasons must not coexist in the envelope:
	// once the reducer admitted a finding, missing_evidence becomes
	// internally contradictory and is dropped.
	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		[]packet.FindingResult{
			{FindingID: "finding-1", Status: "affected_exact"},
		},
		false,
		packet.ReadinessSnapshot{},
	)
	if envelope.State != packet.ReadinessStateReadyWithFindings {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateReadyWithFindings)
	}
	if len(envelope.MissingEvidence) != 0 {
		t.Fatalf("missing_evidence = %#v, want empty for ready_with_findings", envelope.MissingEvidence)
	}
}

func TestBuildSupplyChainImpactReadinessUnavailable(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadinessUnavailable(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		[]packet.FindingResult{{FindingID: "finding-1", Status: "affected_exact"}},
		true,
	)
	if envelope.State != packet.ReadinessStateReadinessUnavailable {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateReadinessUnavailable)
	}
	if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceReadinessUnavailable) {
		t.Fatalf("missing_evidence = %#v, want readiness_unavailable", envelope.MissingEvidence)
	}
	if envelope.Counts.FindingsReturned != 1 {
		t.Fatalf("counts.findings_returned = %d, want 1 (findings page must survive)", envelope.Counts.FindingsReturned)
	}
	if !envelope.Counts.FindingsTruncated {
		t.Fatal("counts.findings_truncated = false, want true (carries the original page truncation)")
	}
}

func TestBuildSupplyChainImpactReadinessRejectsRepoOnlyRegistryAsOwnedPackages(t *testing.T) {
	t.Parallel()

	// package.registry data without a package_id anchor is global metadata,
	// not proof that the requested repository consumes packages. A
	// repository-anchored request with only registry evidence must still
	// surface packet.MissingEvidenceOwnedPackages so the reviewer-flagged
	// "registry count suppresses missing owned packages" path stays closed.
	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 4, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageRegistry, FactCount: 12, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.State != packet.ReadinessStateEvidenceIncomplete {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateEvidenceIncomplete)
	}
	if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceOwnedPackages) {
		t.Fatalf("missing_evidence = %#v, want owned_packages (registry alone cannot prove repo consumption)", envelope.MissingEvidence)
	}
}

func TestBuildSupplyChainImpactReadinessAcceptsRegistryForPackageAnchor(t *testing.T) {
	t.Parallel()

	// When the caller anchors on a specific package_id, registry evidence
	// for that package IS owned-package proof; the reviewer fix must not
	// over-correct away the normal package-anchor flow.
	envelope := packet.BuildReadiness(
		packet.TargetScope{PackageID: "pkg:npm/example"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 4, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageRegistry, FactCount: 1, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.State != packet.ReadinessStateReadyZeroFindings {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateReadyZeroFindings)
	}
	if packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceOwnedPackages) {
		t.Fatalf("missing_evidence = %#v, must not include owned_packages for package-anchored scope", envelope.MissingEvidence)
	}
}

func TestBuildSupplyChainImpactReadinessAggregatesFreshness(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadiness(
		packet.TargetScope{CVEID: "CVE-2026-0001"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 3, Freshness: packet.FreshnessLabelStale},
				{Family: packet.EvidenceFamilyVulnerabilityExploitability, FactCount: 1, Freshness: packet.FreshnessLabelFresh},
			},
		},
	)
	if envelope.Freshness != packet.FreshnessLabelStale {
		t.Fatalf("freshness = %q, want %q", envelope.Freshness, packet.FreshnessLabelStale)
	}
}

func TestBuildSupplyChainImpactReadinessNormalizesEvidenceSources(t *testing.T) {
	t.Parallel()

	envelope := packet.BuildReadiness(
		packet.TargetScope{CVEID: "CVE-2026-0001"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyPackageRegistry, FactCount: 1},
				{Family: " "},
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 7},
			},
		},
	)
	want := []string{packet.EvidenceFamilyPackageRegistry, packet.EvidenceFamilyVulnerabilityAdvisory}
	got := make([]string, 0, len(envelope.EvidenceSources))
	for _, source := range envelope.EvidenceSources {
		got = append(got, source.Family)
	}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("evidence_sources = %#v, want %#v", got, want)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesUnsupportedEcosystem(t *testing.T) {
	t.Parallel()

	// Eshu observed an owned dependency in an ecosystem the matcher cannot
	// resolve (no advisory matched and no finding emitted). Readiness must
	// surface this as unsupported, not as ready_zero_findings, so callers
	// cannot mistake "we cannot match this" for "clean".
	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 4, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageConsumption, FactCount: 3, Freshness: packet.FreshnessLabelFresh},
			},
			UnsupportedTargets: []packet.UnsupportedTarget{
				{TargetKind: packet.UnsupportedTargetKindEcosystem, Reason: "unsupported_ecosystem", Ecosystem: "pypi", Count: 3},
			},
		},
	)
	if envelope.State != packet.ReadinessStateUnsupported {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateUnsupported)
	}
	if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceUnsupportedTargets) {
		t.Fatalf("missing_evidence = %#v, want unsupported_targets", envelope.MissingEvidence)
	}
	if len(envelope.UnsupportedTargets) != 1 ||
		envelope.UnsupportedTargets[0].TargetKind != packet.UnsupportedTargetKindEcosystem ||
		envelope.UnsupportedTargets[0].Count != 3 {
		t.Fatalf("unsupported_targets = %#v, want one ecosystem entry with count=3", envelope.UnsupportedTargets)
	}
}

func TestBuildSupplyChainImpactReadinessClassifiesUnsupportedPackageManagerFile(t *testing.T) {
	t.Parallel()

	// Eshu parsed a package-manager file but recorded an unsupported lockfile
	// feature; readiness must surface the observation as unsupported instead
	// of admitting clean evidence.
	envelope := packet.BuildReadiness(
		packet.TargetScope{RepositoryID: "repo://example/api"},
		nil,
		false,
		packet.ReadinessSnapshot{
			EvidenceSources: []packet.EvidenceFamily{
				{Family: packet.EvidenceFamilyVulnerabilityAdvisory, FactCount: 2, Freshness: packet.FreshnessLabelFresh},
				{Family: packet.EvidenceFamilyPackageConsumption, FactCount: 1, Freshness: packet.FreshnessLabelFresh},
			},
			UnsupportedTargets: []packet.UnsupportedTarget{
				{
					TargetKind:     packet.UnsupportedTargetKindPackageManagerFile,
					Reason:         "lockfile_unsupported_feature",
					LockfileFlavor: "yarn",
					FeatureToken:   "patch",
					Count:          1,
				},
			},
		},
	)
	if envelope.State != packet.ReadinessStateUnsupported {
		t.Fatalf("state = %q, want %q", envelope.State, packet.ReadinessStateUnsupported)
	}
	if len(envelope.UnsupportedTargets) != 1 ||
		envelope.UnsupportedTargets[0].TargetKind != packet.UnsupportedTargetKindPackageManagerFile ||
		envelope.UnsupportedTargets[0].FeatureToken != "patch" {
		t.Fatalf("unsupported_targets = %#v, want one package_manager_file entry with feature=patch", envelope.UnsupportedTargets)
	}
}
