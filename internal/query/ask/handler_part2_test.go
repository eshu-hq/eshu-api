// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ask

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/evidence"
)

// TestBuildAskResponse_DerivedProseFallbackSurfacesCitationRef proves the
// derived fallback carries the packet's citation_ref as citation coverage when
// the packet has one, so derived prose is anchored to the citation packet that
// hydrates its evidence handles rather than published uncited (issue #3550).
func TestBuildAskResponse_DerivedProseFallbackSurfacesCitationRef(t *testing.T) {
	t.Parallel()

	const summary = "checkout-service owns refund processing"
	const citationRef = "eshu://citation/checkout-refunds"
	ans := AskAnswer{
		Prose:    "",
		Narrated: false,
		Packets: []AnswerPacket{{
			TruthClass:  AnswerTruthDeterministic,
			Supported:   true,
			Summary:     summary,
			CitationRef: citationRef,
		}},
	}

	resp := buildAskResponse(ans, "q", "")
	if resp.AnswerProse != summary {
		t.Fatalf("answer_prose = %q, want derived summary %q", resp.AnswerProse, summary)
	}
	if resp.CitationRef != citationRef {
		t.Fatalf("citation_ref = %q, want %q surfaced as coverage", resp.CitationRef, citationRef)
	}
}

// TestBuildAskResponse_DerivedProseFallbackKeepsEvidenceHandleCoverage proves
// the derived fallback leaves resolved evidence handles intact as citation
// coverage: when the supported packet carries handles, surfaced derived prose is
// covered by those handles and no redundant truth-provenance marker is added
// (issue #3550).
func TestBuildAskResponse_DerivedProseFallbackKeepsEvidenceHandleCoverage(t *testing.T) {
	t.Parallel()

	const summary = "checkout-service owns refund processing"
	ans := AskAnswer{
		Prose:    "",
		Narrated: false,
		Packets: []AnswerPacket{{
			TruthClass:      AnswerTruthDeterministic,
			Supported:       true,
			Summary:         summary,
			EvidenceHandles: []evidence.EvidenceCitationHandle{{Kind: "entity", EntityID: "service:checkout"}},
		}},
	}

	resp := buildAskResponse(ans, "q", "")
	if resp.AnswerProse != summary {
		t.Fatalf("answer_prose = %q, want derived summary %q", resp.AnswerProse, summary)
	}
	if len(resp.EvidenceHandles) != 1 {
		t.Fatalf("evidence_handles = %#v, want one handle preserved as coverage", resp.EvidenceHandles)
	}
	if hasLimitation(resp.Limitations, "truth provenance") {
		t.Fatalf("limitations = %#v, want no truth-provenance marker when handles cover the prose", resp.Limitations)
	}
}

// TestBuildAskResponse_DerivedProseFallbackSkipsUnsafeSummary proves the derived
// fallback still honors publish safety: an unsafe deterministic Summary is never
// surfaced as answer_prose even when narration is unavailable.
func TestBuildAskResponse_DerivedProseFallbackSkipsUnsafeSummary(t *testing.T) {
	t.Parallel()

	rawAddress := strings.Join([]string{"10", "0", "5", "9"}, ".")
	ans := AskAnswer{
		Prose:    "",
		Narrated: false,
		Packets: []AnswerPacket{{
			TruthClass: AnswerTruthDeterministic,
			Supported:  true,
			Summary:    "the private host is " + rawAddress,
		}},
	}

	resp := buildAskResponse(ans, "q", "")
	if resp.AnswerProse != "" {
		t.Fatalf("answer_prose = %q, want empty for unsafe derived summary", resp.AnswerProse)
	}
	b, _ := json.Marshal(resp)
	if strings.Contains(string(b), rawAddress) {
		t.Fatalf("unsafe derived summary leaked into response: %s", string(b))
	}
}

func hasLimitation(limitations []string, want string) bool {
	for _, limitation := range limitations {
		if strings.Contains(limitation, want) {
			return true
		}
	}
	return false
}
