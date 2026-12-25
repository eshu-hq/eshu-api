// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
	"github.com/eshu-hq/eshu-api/internal/telemetry"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// TestSiblingRoutesLogFailedStageOnHandlerOwned500 is the #7549 regression
// proof: every sibling supply-chain query route answered a handler-owned HTTP
// 500 with no attributable log line (querycontract.WriteError never logs).
// Each branch below must now emit exactly one ERROR
// supply_chain_query.stage_failed record with its operation, stage, and
// bounded error, and record the error once on the handler span with the
// branch's fixed message as its Error description (#7674).
func TestSiblingRoutesLogFailedStageOnHandlerOwned500(t *testing.T) {
	ensureSiblingAdvisoryCapabilities()
	// Not parallel: swaps the package-global queryHandlerTracer.
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	previousTracer := queryHandlerTracer
	queryHandlerTracer = provider.Tracer("sibling-stage-failed-test")
	t.Cleanup(func() { queryHandlerTracer = previousTracer })

	boom := errors.New("store unavailable")
	branches := []struct {
		name      string
		target    string
		spanName  string
		operation string
		stage     string
		message   string
		build     func() *Handler
	}{
		{
			name:      "explain read",
			target:    "/api/v0/supply-chain/impact/explain?finding_id=finding-1",
			spanName:  telemetry.SpanQuerySupplyChainImpactExplanation,
			operation: supplyChainImpactExplanationOperation,
			stage:     "impact_explanation_query",
			message:   impactExplanationReadFailedMessage,
			build: func() *Handler {
				return &Handler{ImpactExplanations: errExplanationStore{err: boom}}
			},
		},
		{
			name:      "explain cloud runtime probe",
			target:    "/api/v0/supply-chain/impact/explain?finding_id=finding-1",
			spanName:  telemetry.SpanQuerySupplyChainImpactExplanation,
			operation: supplyChainImpactExplanationOperation,
			stage:     "cloud_runtime_evidence",
			message:   cloudRuntimeProbeFailedMessage,
			build: func() *Handler {
				digest := failedStageRow().SubjectDigest
				cloudGraph := &graph.FakeCloudRuntimeGraph{RowsByDigest: map[string][]map[string]any{
					digest: {cloudResourceGraphRow("uid-x", digest, "arn-x")},
				}}
				return &Handler{
					Neo4j:                  cloudGraph,
					ImpactExplanations:     errExplanationStore{row: siblingProbeExplanationRow()},
					CloudResourceInventory: &stubCloudInventory{err: boom, rowsByDigest: cloudGraph.RowsByDigest},
				}
			},
		},
		{
			name:      "explain kubernetes runtime probe",
			target:    "/api/v0/supply-chain/impact/explain?finding_id=finding-1",
			spanName:  telemetry.SpanQuerySupplyChainImpactExplanation,
			operation: supplyChainImpactExplanationOperation,
			stage:     "kubernetes_runtime_evidence",
			message:   kubernetesRuntimeProbeFailedMessage,
			build: func() *Handler {
				digest := failedStageRow().SubjectDigest
				return &Handler{
					Neo4j: &graph.FakeKubernetesRuntimeGraph{Rows: []map[string]any{{
						"matched_digest": digest, "workload_uid": "kw-1", "edge_scope_id": "scope-1", "edge_generation_id": "gen-1",
					}}},
					ImpactExplanations:          errExplanationStore{row: siblingProbeExplanationRow()},
					KubernetesWorkloadInventory: &stubKubernetesWorkloadInventory{err: boom},
				}
			},
		},
		{
			name:      "explain runtime context probe",
			target:    "/api/v0/supply-chain/impact/explain?finding_id=finding-1",
			spanName:  telemetry.SpanQuerySupplyChainImpactExplanation,
			operation: supplyChainImpactExplanationOperation,
			stage:     "runtime_context",
			message:   runtimeContextProbeFailedMessage,
			build: func() *Handler {
				return &Handler{
					ImpactExplanations: errExplanationStore{row: siblingProbeExplanationRow()},
					ImpactFindings: &graph.FakeRuntimeContextFindingStore{
						Rows: []impact.FindingRow{failedStageRow()},
						Err:  boom,
					},
				}
			},
		},
		{
			name:      "impact packet read",
			target:    "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1",
			spanName:  telemetry.SpanQuerySupplyChainImpactExplanation,
			operation: supplyChainImpactPacketOperation,
			stage:     "impact_explanation_query",
			message:   impactPacketReadFailedMessage,
			build: func() *Handler {
				return &Handler{ImpactExplanations: errExplanationStore{err: boom}, PacketResponder: stubImpactPacketResponder{}}
			},
		},
		{
			name:      "impact aggregate count",
			target:    "/api/v0/supply-chain/impact/findings/count",
			spanName:  telemetry.SpanQuerySupplyChainImpactAggregate,
			operation: supplyChainImpactAggregateOperation,
			stage:     "impact_aggregate_count",
			message:   impactCountReadFailedMessage,
			build: func() *Handler {
				return &Handler{ImpactAggregates: errImpactAggregateStore{countErr: boom}}
			},
		},
		{
			name:      "impact aggregate inventory",
			target:    "/api/v0/supply-chain/impact/inventory?group_by=impact_status&limit=10",
			spanName:  telemetry.SpanQuerySupplyChainImpactAggregate,
			operation: supplyChainImpactAggregateOperation,
			stage:     "impact_aggregate_inventory",
			message:   impactInventoryReadFailedMessage,
			build: func() *Handler {
				return &Handler{ImpactAggregates: errImpactAggregateStore{inventoryErr: boom}}
			},
		},
		{
			name:      "impact aggregate grouped inventory",
			target:    "/api/v0/supply-chain/impact/inventory?group_by=service_id&limit=10",
			spanName:  telemetry.SpanQuerySupplyChainImpactAggregate,
			operation: supplyChainImpactAggregateOperation,
			stage:     impactGroupedInventoryStage,
			message:   impactGroupedInventoryReadFailedMessage,
			build: func() *Handler {
				return &Handler{ImpactGroupedInventory: &fakeGroupedInventoryStore{err: boom}}
			},
		},
		{
			name:      "container image aggregate count",
			target:    "/api/v0/supply-chain/container-images/identities/count",
			spanName:  telemetry.SpanQueryContainerImageIdentityAggregate,
			operation: supplyChainContainerImageAggregateOperation,
			stage:     "container_image_aggregate_count",
			message:   containerImageCountReadFailedMessage,
			build: func() *Handler {
				return &Handler{ContainerImageAggregates: errContainerImageAggregateStore{countErr: boom}}
			},
		},
		{
			name:      "container image aggregate inventory",
			target:    "/api/v0/supply-chain/container-images/identities/inventory?group_by=outcome&limit=10",
			spanName:  telemetry.SpanQueryContainerImageIdentityAggregate,
			operation: supplyChainContainerImageAggregateOperation,
			stage:     "container_image_aggregate_inventory",
			message:   containerImageInventoryReadFailedMessage,
			build: func() *Handler {
				return &Handler{ContainerImageAggregates: errContainerImageAggregateStore{inventoryErr: boom}}
			},
		},
		{
			name:      "sbom attachment aggregate count",
			target:    "/api/v0/supply-chain/sbom-attestations/attachments/count",
			spanName:  telemetry.SpanQuerySBOMAttestationAttachmentAggregate,
			operation: supplyChainSBOMAttachmentAggregateOperation,
			stage:     "sbom_attachment_aggregate_count",
			message:   sbomAttachmentCountReadFailedMessage,
			build: func() *Handler {
				return &Handler{SBOMAttachmentAggregates: errSBOMAttachmentAggregateStore{countErr: boom}}
			},
		},
		{
			name:      "sbom attachment aggregate inventory",
			target:    "/api/v0/supply-chain/sbom-attestations/attachments/inventory?group_by=attachment_status&limit=10",
			spanName:  telemetry.SpanQuerySBOMAttestationAttachmentAggregate,
			operation: supplyChainSBOMAttachmentAggregateOperation,
			stage:     "sbom_attachment_aggregate_inventory",
			message:   sbomAttachmentInventoryReadFailedMessage,
			build: func() *Handler {
				return &Handler{SBOMAttachmentAggregates: errSBOMAttachmentAggregateStore{inventoryErr: boom}}
			},
		},
		{
			name:      "security alert aggregate count",
			target:    "/api/v0/supply-chain/security-alerts/reconciliations/count?cve_id=CVE-2026-0001",
			spanName:  telemetry.SpanQuerySecurityAlertReconciliationAggregate,
			operation: supplyChainSecurityAlertAggregateOperation,
			stage:     "security_alert_aggregate_count",
			message:   securityAlertCountReadFailedMessage,
			build: func() *Handler {
				return &Handler{SecurityAlertAggregates: errSecurityAlertAggregateStore{countErr: boom}}
			},
		},
		{
			name:      "security alert aggregate inventory",
			target:    "/api/v0/supply-chain/security-alerts/reconciliations/inventory?group_by=reconciliation_status&limit=10",
			spanName:  telemetry.SpanQuerySecurityAlertReconciliationAggregate,
			operation: supplyChainSecurityAlertAggregateOperation,
			stage:     "security_alert_aggregate_inventory",
			message:   securityAlertInventoryReadFailedMessage,
			build: func() *Handler {
				return &Handler{SecurityAlertAggregates: errSecurityAlertAggregateStore{inventoryErr: boom}}
			},
		},
		{
			name:      "advisory catalog list",
			target:    "/api/v0/supply-chain/advisories?limit=10",
			spanName:  telemetry.SpanQueryAdvisoryCatalog,
			operation: supplyChainAdvisoryCatalogOperation,
			stage:     "advisory_catalog_query",
			message:   advisoryCatalogReadFailedMessage,
			build: func() *Handler {
				return &Handler{AdvisoryCatalog: errAdvisoryCatalogStore{err: boom}}
			},
		},
		{
			name:      "advisory evidence list",
			target:    "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2026-0001",
			spanName:  telemetry.SpanQueryAdvisoryEvidence,
			operation: supplyChainAdvisoryEvidenceOperation,
			stage:     "advisory_evidence_query",
			message:   advisoryEvidenceReadFailedMessage,
			build: func() *Handler {
				return &Handler{AdvisoryEvidence: errAdvisoryEvidenceStore{err: boom}}
			},
		},
		{
			name:      "vulnerability detail",
			target:    "/api/v0/supply-chain/vulnerabilities/CVE-2026-0001",
			spanName:  telemetry.SpanQueryAdvisoryEvidence,
			operation: supplyChainVulnerabilityDetailOperation,
			stage:     "vulnerability_detail_query",
			message:   vulnerabilityDetailReadFailedMessage,
			build: func() *Handler {
				return &Handler{AdvisoryEvidence: errAdvisoryEvidenceStore{err: boom}}
			},
		},
		{
			name:      "container image identities list",
			target:    "/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:abc",
			spanName:  telemetry.SpanQueryContainerImageIdentities,
			operation: supplyChainContainerImageIdentityOperation,
			stage:     "container_image_identity_query",
			message:   containerImageIdentityReadFailedMessage,
			build: func() *Handler {
				return &Handler{ContainerImageIdentities: errContainerImageStore{err: boom}}
			},
		},
		{
			name:      "sbom attachments list",
			target:    "/api/v0/supply-chain/sbom-attestations/attachments?limit=10&subject_digest=sha256:abc",
			spanName:  telemetry.SpanQuerySBOMAttestationAttachments,
			operation: supplyChainSBOMAttachmentOperation,
			stage:     "sbom_attachment_query",
			message:   sbomAttachmentReadFailedMessage,
			build: func() *Handler {
				return &Handler{SBOMAttachments: errSBOMAttachmentStore{err: boom}}
			},
		},
		{
			name:      "security alert reconciliations list",
			target:    "/api/v0/supply-chain/security-alerts/reconciliations?limit=10&cve_id=CVE-2026-0001",
			spanName:  telemetry.SpanQuerySupplyChainSecurityAlerts,
			operation: supplyChainSecurityAlertReconciliationOperation,
			stage:     "security_alert_reconciliation_query",
			message:   securityAlertReadFailedMessage,
			build: func() *Handler {
				return &Handler{SecurityAlerts: errSecurityAlertStore{err: boom}}
			},
		},
	}
	for _, branch := range branches {
		t.Run(branch.name, func(t *testing.T) {
			spansBefore := len(recorder.Ended())
			var logBuf bytes.Buffer
			handler := branch.build()
			handler.Logger = slog.New(slog.NewJSONHandler(&logBuf, nil))

			rec := serveSiblingRoute(t, handler, branch.target)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body = %s", rec.Code, rec.Body.String())
			}
			failed := recordsWithEvent(decodeLogRecords(t, &logBuf), "supply_chain_query.stage_failed")
			if len(failed) != 1 {
				t.Fatalf("stage_failed records = %d, want 1; log=%s", len(failed), logBuf.String())
			}
			record := failed[0]
			if record["level"] != "ERROR" {
				t.Fatalf("stage_failed level = %v, want ERROR", record["level"])
			}
			if record["stage"] != branch.stage || record["operation"] != branch.operation {
				t.Fatalf("stage_failed identity = %#v, want stage=%q operation=%q",
					record, branch.stage, branch.operation)
			}
			if record["error_site"] != "other" || record["error_cause"] != "unknown" {
				t.Fatalf("stage_failed error_site/error_cause = %v/%v, want other/unknown",
					record["error_site"], record["error_cause"])
			}

			assertFaultSpan(t, supplyHandlerSpan(t, recorder.Ended()[spansBefore:], branch.spanName), branch.message)
		})
	}
}
