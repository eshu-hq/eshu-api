// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/advisory"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

// ensureSiblingAdvisoryCapabilities registers the advisory leaf capabilities
// this file's catalog/evidence/detail branches drive. The hub TestMain owns
// only the ten hub capabilities; production registers these two with the same
// AuthoritativeExactSupport shape in go/internal/query/contract/supply_chain.go,
// so this mirrors that row instead of copying its fields.
var ensureSiblingAdvisoryCapabilities = sync.OnceFunc(func() {
	querycontract.RegisterCapabilities(
		querycontract.CapabilityRegistration{
			Capability: advisory.CatalogCapability,
			Support:    AuthoritativeExactSupport(),
		},
		querycontract.CapabilityRegistration{
			Capability: advisory.EvidenceCapability,
			Support:    AuthoritativeExactSupport(),
		},
	)
})

// Sibling-route doubles. Each is a twin of a staying root-suite double (kept
// behavior-identical to it): it fails the one store read its branch
// exercises so the test proves a handler-owned 500 emits the attributable
// signal. They carry no other behavior.

type errExplanationStore struct {
	row impact.ExplanationRow
	err error
}

func (s errExplanationStore) ExplainSupplyChainImpact(
	context.Context,
	packet.ExplanationFilter,
) (impact.ExplanationRow, error) {
	if s.err != nil {
		return impact.ExplanationRow{}, s.err
	}
	return s.row, nil
}

type errImpactAggregateStore struct {
	countErr     error
	inventoryErr error
}

func (s errImpactAggregateStore) CountSupplyChainImpactFindings(
	context.Context,
	impact.AggregateFilter,
) (impact.AggregateCount, error) {
	if s.countErr != nil {
		return impact.AggregateCount{}, s.countErr
	}
	return impact.AggregateCount{}, nil
}

func (s errImpactAggregateStore) SupplyChainImpactInventory(
	context.Context,
	impact.AggregateFilter,
	impact.InventoryDimension,
	int,
	int,
) (impact.AggregateInventoryPage, error) {
	if s.inventoryErr != nil {
		return impact.AggregateInventoryPage{}, s.inventoryErr
	}
	return impact.AggregateInventoryPage{}, nil
}

type errContainerImageStore struct{ err error }

func (s errContainerImageStore) ListContainerImageIdentities(
	context.Context,
	ContainerImageIdentityFilter,
) ([]ContainerImageIdentityRow, error) {
	return nil, s.err
}

type errContainerImageAggregateStore struct {
	countErr     error
	inventoryErr error
}

func (s errContainerImageAggregateStore) CountContainerImageIdentities(
	context.Context,
	ContainerImageIdentityAggregateFilter,
) (ContainerImageIdentityAggregateCount, error) {
	if s.countErr != nil {
		return ContainerImageIdentityAggregateCount{}, s.countErr
	}
	return ContainerImageIdentityAggregateCount{}, nil
}

func (s errContainerImageAggregateStore) ContainerImageIdentityInventory(
	context.Context,
	ContainerImageIdentityAggregateFilter,
	ContainerImageIdentityInventoryDimension,
	int,
	int,
) ([]ContainerImageIdentityInventoryRow, error) {
	if s.inventoryErr != nil {
		return nil, s.inventoryErr
	}
	return nil, nil
}

type errSBOMAttachmentStore struct{ err error }

func (s errSBOMAttachmentStore) ListSBOMAttestationAttachments(
	context.Context,
	SBOMAttestationAttachmentFilter,
) (SBOMAttestationAttachmentPage, error) {
	return SBOMAttestationAttachmentPage{}, s.err
}

type errSBOMAttachmentAggregateStore struct {
	countErr     error
	inventoryErr error
}

func (s errSBOMAttachmentAggregateStore) CountSBOMAttestationAttachments(
	context.Context,
	SBOMAttestationAttachmentAggregateFilter,
) (SBOMAttestationAttachmentAggregateCount, error) {
	if s.countErr != nil {
		return SBOMAttestationAttachmentAggregateCount{}, s.countErr
	}
	return SBOMAttestationAttachmentAggregateCount{}, nil
}

func (s errSBOMAttachmentAggregateStore) SBOMAttestationAttachmentInventory(
	context.Context,
	SBOMAttestationAttachmentAggregateFilter,
	SBOMAttestationAttachmentInventoryDimension,
	int,
	int,
) ([]SBOMAttestationAttachmentInventoryRow, error) {
	if s.inventoryErr != nil {
		return nil, s.inventoryErr
	}
	return nil, nil
}

type errSecurityAlertStore struct{ err error }

func (s errSecurityAlertStore) ListSecurityAlertReconciliations(
	context.Context,
	SecurityAlertReconciliationFilter,
) ([]SecurityAlertReconciliationRow, error) {
	return nil, s.err
}

type errSecurityAlertAggregateStore struct {
	countErr     error
	inventoryErr error
}

func (s errSecurityAlertAggregateStore) CountSecurityAlertReconciliations(
	context.Context,
	SecurityAlertReconciliationAggregateFilter,
) (SecurityAlertReconciliationAggregateCount, error) {
	if s.countErr != nil {
		return SecurityAlertReconciliationAggregateCount{}, s.countErr
	}
	return SecurityAlertReconciliationAggregateCount{}, nil
}

func (s errSecurityAlertAggregateStore) SecurityAlertReconciliationInventory(
	context.Context,
	SecurityAlertReconciliationAggregateFilter,
	SecurityAlertReconciliationInventoryDimension,
	int,
	int,
) ([]SecurityAlertReconciliationInventoryRow, error) {
	if s.inventoryErr != nil {
		return nil, s.inventoryErr
	}
	return nil, nil
}

type errAdvisoryEvidenceStore struct{ err error }

func (s errAdvisoryEvidenceStore) ListAdvisoryEvidence(
	context.Context,
	advisory.EvidenceFilter,
) ([]advisory.EvidenceRow, error) {
	return nil, s.err
}

type errAdvisoryCatalogStore struct{ err error }

func (s errAdvisoryCatalogStore) ListAdvisoryCatalog(
	context.Context,
	advisory.CatalogFilter,
) (advisory.CatalogPage, error) {
	return advisory.CatalogPage{}, s.err
}

// stubImpactPacketResponder is a no-op ImpactPacketResponder so the packet
// branches reach the explanation store read instead of the nil-responder
// 503 guard. The error paths under test return before touching it.
type stubImpactPacketResponder struct{}

func (stubImpactPacketResponder) RespondSupplyChainImpactPacket(
	http.ResponseWriter,
	*http.Request,
	packet.ExplanationResult,
	*querycontract.TruthEnvelope,
) {
}

func (stubImpactPacketResponder) RespondSupplyChainImpactScopeRefusal(
	http.ResponseWriter,
	*http.Request,
) {
}

// siblingProbeExplanationRow is a successful explanation read carrying the
// shared failing-stage digest and repository, so the explain probe branches
// exercise the same probe inputs as the findings route.
func siblingProbeExplanationRow() impact.ExplanationRow {
	return impact.ExplanationRow{Finding: failedStageRow()}
}

func serveSiblingRoute(t *testing.T, handler *Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}
