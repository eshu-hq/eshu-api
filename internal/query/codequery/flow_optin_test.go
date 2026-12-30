// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
)

// TestCodeFlowEmptyEvidenceNamesOptInPrerequisite pins #13600: when no
// active code-flow facts match, the coverage block says
// machine-readably that code-flow emission is opt-in on git ingestion,
// instead of leaving the caller to guess why the scope is empty. The
// historical reason text, bounds, and ambiguity fields stay in place.
func TestCodeFlowEmptyEvidenceNamesOptInPrerequisite(t *testing.T) {
	t.Parallel()

	store := &fakeCodeFlowStore{model: codemodel.CodeFlowReadModel{Freshness: FreshnessFresh}}
	rec := callCodeFlowEndpoint(t, &CodeHandler{
		CodeFlow: store,
		Profile:  ProfileLocalAuthoritative,
	}, "/api/v0/code/flow/cfg-summary", `{"repo_id":"repo-1","language":"go","limit":5}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	data := decodeCodeFlowEnvelope(t, rec).Data.(map[string]any)
	coverage := data["coverage"].(map[string]any)
	if got, want := coverage["state"], "partial"; got != want {
		t.Fatalf("coverage.state = %#v, want %#v", got, want)
	}
	if got, want := coverage["reason"], "no active code-flow evidence matched the requested scope"; got != want {
		t.Fatalf("coverage.reason = %#v, want %#v", got, want)
	}
	if got, want := coverage["reason_code"], "code_flow_evidence_not_emitted"; got != want {
		t.Fatalf("coverage.reason_code = %#v, want %#v", got, want)
	}
	omissions, ok := coverage["omissions"].([]any)
	if !ok || len(omissions) != 1 {
		t.Fatalf("coverage.omissions = %#v, want one entry", coverage["omissions"])
	}
	first, _ := omissions[0].(map[string]any)
	if first["code"] != "code_flow_evidence_not_emitted" {
		t.Fatalf("omissions[0].code = %#v, want code_flow_evidence_not_emitted", first["code"])
	}
	detail, _ := first["detail"].(string)
	if !strings.Contains(detail, "ESHU_EMIT_DATAFLOW=true") {
		t.Fatalf("omissions[0].detail = %q, want it to name the opt-in", detail)
	}
	if got, want := data["reason"], "code_flow_evidence_not_emitted"; got != want {
		t.Fatalf("data.reason = %#v, want %#v", got, want)
	}
	topOmissions, ok := data["omissions"].([]any)
	if !ok || len(topOmissions) != 1 {
		t.Fatalf("data.omissions = %#v, want one entry", data["omissions"])
	}
	if _, ok := data["bounds"].(map[string]any); !ok {
		t.Fatalf("bounds = %#v, want the bounds block preserved", data["bounds"])
	}
	if _, ok := data["ambiguity"].(map[string]any); !ok {
		t.Fatalf("ambiguity = %#v, want the ambiguity block preserved", data["ambiguity"])
	}
}
