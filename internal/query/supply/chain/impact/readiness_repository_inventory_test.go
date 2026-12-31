// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"context"
	"strings"
	"testing"
	"time"

	storagepostgres "github.com/eshu-hq/eshu-api/internal/pgstore/sqlpredicates"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
)

func TestReadinessSQLIncludesRepositoryDependencyInventoryProbe(t *testing.T) {
	t.Parallel()

	for name, sqlText := range map[string]string{
		"ListReadinessQuery":               ListReadinessQuery,
		"listCurrentReadinessQuery":        listCurrentReadinessQuery,
		"package_consumption_registry_raw": readinessGroupPackageConsumptionRegistryRawSQL,
	} {
		stripped := stripSQLLineComments(sqlText)
		if !strings.Contains(stripped, "repository_dependency_inventory AS (") {
			t.Errorf("%s missing repository_dependency_inventory CTE", name)
		}
		if !strings.Contains(stripped, "'repository.dependency_inventory' AS family") {
			t.Errorf("%s missing repository.dependency_inventory family literal", name)
		}
		if !strings.Contains(stripped, "FROM repository_dependency_inventory") {
			t.Errorf("%s missing SELECT FROM repository_dependency_inventory", name)
		}
		if !strings.Contains(stripped, "WHERE $11 <> '' AND $20") {
			t.Errorf("%s missing $11/$20 short-circuit gate on repository_dependency_inventory", name)
		}
		if !strings.Contains(stripped, storagepostgres.NotCentralVersionDeclarationSQL) {
			t.Errorf("%s missing central version pin exclusion", name)
		}
	}
}

func TestPostgresReadinessStoreDecodesRepositoryDependencyInventory(t *testing.T) {
	t.Parallel()

	fresh := time.Now().UTC().Add(-time.Hour)
	for _, tc := range []struct {
		name              string
		inventoryCount    int
		wantPresent       bool
		wantEnvelopeState string
	}{
		{
			name:              "repository has dependency inventory while CVE package is absent",
			inventoryCount:    1,
			wantPresent:       true,
			wantEnvelopeState: packet.RepositoryDependencyInventoryPresent,
		},
		{
			name:              "repository has no dependency inventory read",
			inventoryCount:    0,
			wantPresent:       false,
			wantEnvelopeState: packet.RepositoryDependencyInventoryMissing,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tx := &cov8ImpactTx{queryFunc: func(sqlText string) cov8ImpactStep {
				switch {
				case strings.Contains(sqlText, "package_manifest_consumption_key_backfill_markers"):
					return cov8ImpactStep{rows: [][]any{{true}}}
				case strings.Contains(sqlText, "package_registry_identity_keys"):
					return cov8ImpactStep{rows: [][]any{{true}}}
				case strings.Contains(sqlText, "to_regclass"):
					return cov8AuthorityPresentStep()
				case strings.Contains(sqlText, "FROM vulnerability_advisory"):
					return cov8ImpactStep{rows: [][]any{
						cov8ReadinessRow(packet.EvidenceFamilyVulnerabilityAdvisory, 2, fresh, nil, nil, nil, nil, nil),
					}}
				case strings.Contains(sqlText, "package_manifest_dependency AS ("):
					return cov8ImpactStep{rows: [][]any{
						cov8ReadinessRow(packet.EvidenceFamilyPackageConsumption, 0, nil, nil, nil, nil, nil, nil),
						cov8ReadinessRow("repository.dependency_inventory", tc.inventoryCount, nil, nil, nil, nil, nil, nil),
					}}
				default:
					return cov8ImpactStep{}
				}
			}}
			store := NewPostgresReadinessStoreWithReadStore(&cov8ImpactReadStore{tx: tx})
			query := ReadinessQuery{
				CVEID:        "CVE-2026-9660",
				RepositoryID: "repository:payments-api",
			}
			snapshot, err := store.ReadSupplyChainImpactReadiness(context.Background(), query)
			if err != nil {
				t.Fatalf("ReadSupplyChainImpactReadiness() error = %v", err)
			}
			if snapshot.RepositoryDependencyInventoryPresent == nil {
				t.Fatal("snapshot.RepositoryDependencyInventoryPresent = nil, want non-nil bool")
			}
			if *snapshot.RepositoryDependencyInventoryPresent != tc.wantPresent {
				t.Fatalf("snapshot.RepositoryDependencyInventoryPresent = %t, want %t", *snapshot.RepositoryDependencyInventoryPresent, tc.wantPresent)
			}

			envelope := packet.BuildReadiness(packet.TargetScope{
				CVEID:        query.CVEID,
				RepositoryID: query.RepositoryID,
			}, nil, false, snapshot)
			if envelope.State != packet.ReadinessStateEvidenceIncomplete {
				t.Fatalf("readiness_state = %q, want %q", envelope.State, packet.ReadinessStateEvidenceIncomplete)
			}
			if !packet.ReadinessMissingContains(envelope.MissingEvidence, packet.MissingEvidenceOwnedPackages) {
				t.Fatalf("missing_evidence = %#v, want %q", envelope.MissingEvidence, packet.MissingEvidenceOwnedPackages)
			}
			if envelope.RepositoryDependencyInventory != tc.wantEnvelopeState {
				t.Fatalf("repository_dependency_inventory = %q, want %q", envelope.RepositoryDependencyInventory, tc.wantEnvelopeState)
			}
		})
	}
}
