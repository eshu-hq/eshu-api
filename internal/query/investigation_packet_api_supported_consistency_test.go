// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// Cross-endpoint HTTP consistency for eshu-hq/eshu#13595 item 3:
// GET /api/v0/investigations/deployable-unit/packet and
// GET /api/v0/investigations/drift/packet must both set answer.supported=false
// whenever zero supporting evidence resolves (len(source_facts) == 0 and
// non-empty unsupported_reasons), and answer.supported=true when supporting
// evidence resolves.

func TestInvestigationPacketEndpointsEmptyEvidenceUnsupported(t *testing.T) {
	t.Parallel()

	evidenceHandler := &EvidenceHandler{
		AdmissionDecisions: &recordingAdmissionDecisionReadStore{},
		Profile:            ProfileProduction,
		PacketResponder:    NewDeployableUnitPacketResponder(),
	}
	driftHandler := &CloudRuntimeDriftHandler{
		Profile: ProfileProduction,
		Store:   fakeMultiCloudRuntimeDriftStore{},
	}

	mux := http.NewServeMux()
	evidenceHandler.Mount(mux)
	driftHandler.Mount(mux)

	cases := []struct {
		name   string
		target string
	}{
		{
			name:   "deployable-unit packet",
			target: "/api/v0/investigations/deployable-unit/packet?scope_id=git-repository-scope:team/api&generation_id=gen-empty",
		},
		{
			name:   "drift packet",
			target: "/api/v0/investigations/drift/packet?account_id=123456789012&provider=aws",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pkt := requestPacket(t, mux, http.MethodGet, tc.target, nil)
			if len(pkt.SourceFacts) != 0 {
				t.Fatalf("source_facts len = %d, want 0", len(pkt.SourceFacts))
			}
			if pkt.Answer.Supported {
				t.Errorf("%s answer.supported = true with zero source_facts, want false (reasons=%v)",
					tc.name, pkt.Answer.UnsupportedReasons)
			}
			if pkt.Answer.TruthClass != querycontract.AnswerTruthUnsupported {
				t.Errorf("%s answer.truth_class = %q, want unsupported", tc.name, pkt.Answer.TruthClass)
			}
			if len(pkt.Answer.UnsupportedReasons) == 0 {
				t.Errorf("%s answer.unsupported_reasons is empty, want explicit unsupported reason", tc.name)
			}
		})
	}
}

func TestInvestigationPacketEndpointsWithEvidenceSupported(t *testing.T) {
	t.Parallel()

	evidenceHandler := &EvidenceHandler{
		AdmissionDecisions: &recordingAdmissionDecisionReadStore{
			rows: []AdmissionDecisionReadRow{
				admissionDecisionReadRow("decision-1", "admitted"),
			},
		},
		Profile:         ProfileProduction,
		PacketResponder: NewDeployableUnitPacketResponder(),
	}
	driftHandler := &CloudRuntimeDriftHandler{
		Profile: ProfileProduction,
		Store:   fakeMultiCloudRuntimeDriftStore{rows: multiCloudRuntimeDriftFixtureRows()},
	}

	mux := http.NewServeMux()
	evidenceHandler.Mount(mux)
	driftHandler.Mount(mux)

	cases := []struct {
		name   string
		target string
	}{
		{
			name:   "deployable-unit packet",
			target: "/api/v0/investigations/deployable-unit/packet?scope_id=git-repository-scope:team/api&generation_id=gen-1",
		},
		{
			name:   "drift packet",
			target: "/api/v0/investigations/drift/packet?scope_id=cloud-scope:gcp:project-synthetic",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pkt := requestPacket(t, mux, http.MethodGet, tc.target, nil)
			if len(pkt.SourceFacts) == 0 {
				t.Fatalf("%s source_facts is empty, want resolved evidence", tc.name)
			}
			if !pkt.Answer.Supported {
				t.Errorf("%s answer.supported = false with resolved evidence, want true (reasons=%v)",
					tc.name, pkt.Answer.UnsupportedReasons)
			}
		})
	}
}
