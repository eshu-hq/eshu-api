// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packet

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildReadinessReportsRepositoryDependencyInventoryForZeroMatchCVECheck(t *testing.T) {
	t.Parallel()

	boolPtr := func(v bool) *bool { return &v }
	scope := TargetScope{
		CVEID:        "CVE-2026-9660",
		RepositoryID: "repository:payments-api",
	}
	advisoryOnly := []EvidenceFamily{
		{
			Family:           EvidenceFamilyVulnerabilityAdvisory,
			FactCount:        2,
			LatestObservedAt: "2026-10-27T00:00:00Z",
			Freshness:        FreshnessLabelFresh,
		},
	}

	t.Run("repository has dependency inventory but CVE package is not present", func(t *testing.T) {
		t.Parallel()
		envelope := BuildReadiness(scope, nil, false, ReadinessSnapshot{
			EvidenceSources:                      advisoryOnly,
			RepositoryDependencyInventoryPresent: boolPtr(true),
		})
		if envelope.State != ReadinessStateEvidenceIncomplete {
			t.Fatalf("readiness_state = %q, want %q", envelope.State, ReadinessStateEvidenceIncomplete)
		}
		if !ReadinessMissingContains(envelope.MissingEvidence, MissingEvidenceOwnedPackages) {
			t.Fatalf("missing_evidence = %#v, want %q", envelope.MissingEvidence, MissingEvidenceOwnedPackages)
		}
		if envelope.RepositoryDependencyInventory != RepositoryDependencyInventoryPresent {
			t.Fatalf("repository_dependency_inventory = %q, want %q", envelope.RepositoryDependencyInventory, RepositoryDependencyInventoryPresent)
		}
		encoded, err := json.Marshal(envelope)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		if !strings.Contains(string(encoded), `"repository_dependency_inventory":"present"`) {
			t.Fatalf("encoded envelope = %s, want repository_dependency_inventory=present", encoded)
		}
	})

	t.Run("repository has no dependency inventory read", func(t *testing.T) {
		t.Parallel()
		envelope := BuildReadiness(scope, nil, false, ReadinessSnapshot{
			EvidenceSources:                      advisoryOnly,
			RepositoryDependencyInventoryPresent: boolPtr(false),
		})
		if envelope.State != ReadinessStateEvidenceIncomplete {
			t.Fatalf("readiness_state = %q, want %q", envelope.State, ReadinessStateEvidenceIncomplete)
		}
		if !ReadinessMissingContains(envelope.MissingEvidence, MissingEvidenceOwnedPackages) {
			t.Fatalf("missing_evidence = %#v, want %q", envelope.MissingEvidence, MissingEvidenceOwnedPackages)
		}
		if envelope.RepositoryDependencyInventory != RepositoryDependencyInventoryMissing {
			t.Fatalf("repository_dependency_inventory = %q, want %q", envelope.RepositoryDependencyInventory, RepositoryDependencyInventoryMissing)
		}
		encoded, err := json.Marshal(envelope)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		if !strings.Contains(string(encoded), `"repository_dependency_inventory":"missing"`) {
			t.Fatalf("encoded envelope = %s, want repository_dependency_inventory=missing", encoded)
		}
	})

	t.Run("omitted when scope has no repository anchor", func(t *testing.T) {
		t.Parallel()
		envelope := BuildReadiness(TargetScope{CVEID: "CVE-2026-9660"}, nil, false, ReadinessSnapshot{
			EvidenceSources:                      advisoryOnly,
			RepositoryDependencyInventoryPresent: boolPtr(true),
		})
		if envelope.RepositoryDependencyInventory != "" {
			t.Fatalf("repository_dependency_inventory = %q, want empty without repository scope", envelope.RepositoryDependencyInventory)
		}
		encoded, err := json.Marshal(envelope)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		if strings.Contains(string(encoded), "repository_dependency_inventory") {
			t.Fatalf("encoded envelope = %s, must omit repository_dependency_inventory without repository scope", encoded)
		}
	})
}
