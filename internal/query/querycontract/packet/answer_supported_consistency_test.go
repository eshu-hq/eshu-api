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
