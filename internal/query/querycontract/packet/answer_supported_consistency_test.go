// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packet

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// Cross-endpoint consistency for eshu-hq/eshu#13595 item 3: the drift and
// deployable-unit investigation packets answered answer.supported=true
// alongside empty source_facts and an explicit "no supporting evidence"
// reason. A supported answer must always be backed by resolved evidence.

func answerSupportedTestTruth() *querycontract.TruthEnvelope {
	return &querycontract.TruthEnvelope{
		Level:     querycontract.TruthLevelExact,
		Basis:     querycontract.TruthBasisAuthoritativeGraph,
		Profile:   querycontract.ProfileLocalAuthoritative,
		Backend:   querycontract.GraphBackendNornicDB,
		Freshness: querycontract.TruthFreshness{State: querycontract.FreshnessFresh},
	}
}

func TestEmptyDriftPacketAnswerIsUnsupported(t *testing.T) {
	pkt, err := BuildDriftPacket(
		nil,
		map[string]string{"scope_id": "aws:123456789012:us-east-1"},
		answerSupportedTestTruth(),
		nil,
	)
	if err != nil {
		t.Fatalf("build empty drift packet: %v", err)
	}
	if len(pkt.SourceFacts) != 0 {
		t.Fatalf("source facts = %d, want 0", len(pkt.SourceFacts))
	}
	if pkt.Answer.Supported {
		t.Error("answer.supported = true with zero source facts, want false")
	}
	if pkt.Answer.TruthClass != querycontract.AnswerTruthUnsupported {
		t.Errorf("answer.truth_class = %q, want unsupported", pkt.Answer.TruthClass)
	}
	if len(pkt.Answer.UnsupportedReasons) == 0 {
		t.Error("expected an unsupported reason for a zero-evidence answer")
	}
}

func TestEmptyDeployableUnitPacketAnswerIsUnsupported(t *testing.T) {
	pkt, err := BuildDeployableUnitPacket(
		nil,
		map[string]string{"scope_id": "scope-1"},
		answerSupportedTestTruth(),
		nil,
	)
	if err != nil {
		t.Fatalf("build empty deployable-unit packet: %v", err)
	}
	if len(pkt.SourceFacts) != 0 {
		t.Fatalf("source facts = %d, want 0", len(pkt.SourceFacts))
	}
	if pkt.Answer.Supported {
		t.Error("answer.supported = true with zero source facts, want false")
	}
	if pkt.Answer.TruthClass != querycontract.AnswerTruthUnsupported {
		t.Errorf("answer.truth_class = %q, want unsupported", pkt.Answer.TruthClass)
	}
	if len(pkt.Answer.UnsupportedReasons) == 0 {
		t.Error("expected an unsupported reason for a zero-evidence answer")
	}
}

func TestDriftPacketAnswerSupportedWithEvidence(t *testing.T) {
	pkt, err := BuildDriftPacket(
		[]CloudRuntimeDriftFindingView{{
			FactID:           "fact-1",
			Provider:         "aws",
			ScopeID:          "aws:123456789012:us-east-1",
			GenerationID:     "gen-1",
			CloudResourceUID: "uid-1",
			FindingKind:      "orphaned_cloud_resource",
			ManagementStatus: "cloud_only",
		}},
		map[string]string{"scope_id": "aws:123456789012:us-east-1"},
		answerSupportedTestTruth(),
		nil,
	)
	if err != nil {
		t.Fatalf("build drift packet: %v", err)
	}
	if !pkt.Answer.Supported {
		t.Errorf("answer.supported = false with resolved evidence, want true (reasons=%q)",
			strings.Join(pkt.Answer.UnsupportedReasons, "; "))
	}
}

func TestPagedSupplyChainPacketPastEvidenceOffsetStaysSupported(t *testing.T) {
	result := ExplanationResult{
		Outcome: "finding_explained",
		Input:   ExplanationFilter{FindingID: "finding-1", AdvisoryID: "GHSA-1"},
		Finding: &FindingResult{FindingID: "finding-1", AdvisoryID: "GHSA-1", PackageName: "pkg-a", Status: "affected"},
		Evidence: []EvidenceFactSummary{
			{FactID: "fact-1", FactKind: "vulnerability_advisory", SourceSystem: "osv"},
			{FactID: "fact-2", FactKind: "sbom_component", SourceSystem: "sbom"},
		},
		Readiness: ReadinessEnvelope{State: ReadinessStateReadyWithFindings},
		Freshness: ExplanationFreshness{State: "fresh"},
	}
	pkt, err := BuildSupplyChainImpactPacket(result, answerSupportedTestTruth(), &PacketBounds{
		MaxSourceFacts:    1,
		SourceFactsOffset: 10,
	})
	if err != nil {
		t.Fatalf("build past-end paged packet: %v", err)
	}
	if len(pkt.SourceFacts) != 0 {
		t.Fatalf("source_facts = %d, want 0 past end", len(pkt.SourceFacts))
	}
	if !pkt.Bounds.Truncated {
		t.Error("bounds.truncated = false, want true")
	}
	if !pkt.Answer.Supported {
		t.Errorf("answer.supported = false on past-end page with upstream evidence, want true (reasons=%v)", pkt.Answer.UnsupportedReasons)
	}
	if pkt.Answer.TruthClass != querycontract.AnswerTruthDeterministic {
		t.Errorf("answer.truth_class = %q, want deterministic", pkt.Answer.TruthClass)
	}
	if !pkt.Answer.Partial {
		t.Error("answer.partial = false on truncated page, want true")
	}
	for _, reason := range pkt.Answer.UnsupportedReasons {
		if strings.Contains(reason, "no supporting evidence") {
			t.Errorf("unexpected no-evidence reason on paged packet: %v", pkt.Answer.UnsupportedReasons)
		}
	}
}

func TestDecisionOnlyPacketsAreUnsupportedAndValid(t *testing.T) {
	driftPkt, err := BuildDriftPacket(
		[]CloudRuntimeDriftFindingView{{
			FactID:           "",
			Provider:         "aws",
			ScopeID:          "aws:123456789012:us-east-1",
			CloudResourceUID: "uid-1",
			FindingKind:      "orphaned_cloud_resource",
			ManagementStatus: "terraform_state_only",
		}},
		map[string]string{"scope_id": "aws:123456789012:us-east-1"},
		answerSupportedTestTruth(),
		nil,
	)
	if err != nil {
		t.Fatalf("build decision-only drift packet: %v", err)
	}
	deployPkt, err := BuildDeployableUnitPacket(
		[]AdmissionDecisionResult{{
			DecisionID:    "dec-stale",
			Domain:        "deployable_unit",
			State:         "stale",
			ScopeID:       "scope-1",
			CandidateKind: "workload",
		}},
		map[string]string{"scope_id": "scope-1"},
		answerSupportedTestTruth(),
		nil,
	)
	if err != nil {
		t.Fatalf("build decision-only deployable-unit packet: %v", err)
	}

	for name, pkt := range map[string]InvestigationEvidencePacket{
		"drift":           driftPkt,
		"deployable_unit": deployPkt,
	} {
		if pkt.Validation.Status != "passed" {
			t.Errorf("%s validation = %q, want passed", name, pkt.Validation.Status)
		}
		if len(pkt.ReducerDecisions) != 1 {
			t.Errorf("%s reducer_decisions = %d, want 1", name, len(pkt.ReducerDecisions))
		}
		if pkt.Answer.Supported {
			t.Errorf("%s decision-only packet answer.supported = true, want false", name)
		}
		if pkt.Answer.TruthClass != querycontract.AnswerTruthUnsupported {
			t.Errorf("%s decision-only packet truth_class = %q, want unsupported", name, pkt.Answer.TruthClass)
		}
		if pkt.Answer.Summary != "" {
			t.Errorf("%s decision-only packet kept summary %q, want empty", name, pkt.Answer.Summary)
		}
	}
}
