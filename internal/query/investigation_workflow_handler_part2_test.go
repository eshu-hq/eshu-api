// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func resolveWorkflowViaHTTP(t *testing.T, request investigationWorkflowResolveRequest) ResolvedInvestigationWorkflow {
	t.Helper()

	mux := http.NewServeMux()
	router := &APIRouter{
		InvestigationWorkflows: &InvestigationWorkflowHandler{Profile: ProfileProduction},
	}
	router.Mount(mux)

	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("json.Marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/investigation-workflows/resolve", bytes.NewReader(payload))
	req.Header.Set("Accept", EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body=%s", got, want, rec.Body.String())
	}

	var envelope struct {
		Data struct {
			Resolved ResolvedInvestigationWorkflow `json:"resolved"`
		} `json:"data"`
		Truth *TruthEnvelope `json:"truth"`
		Error *ErrorEnvelope `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if envelope.Error != nil {
		t.Fatalf("envelope error = %+v, want nil", envelope.Error)
	}
	if envelope.Truth == nil || envelope.Truth.Capability != CapabilityInvestigationWorkflows {
		t.Fatalf("truth = %+v, want investigation workflow capability", envelope.Truth)
	}
	return envelope.Data.Resolved
}

func requireResolvedCallIDs(t *testing.T, calls []ResolvedWorkflowCall, want []string) {
	t.Helper()

	if len(calls) != len(want) {
		t.Fatalf("recommended calls = %#v, want IDs %#v", calls, want)
	}
	got := map[string]struct{}{}
	for _, call := range calls {
		got[call.ID] = struct{}{}
		if call.ExpectedEvidence == "" {
			t.Fatalf("call %#v missing expected evidence", call)
		}
	}
	for _, id := range want {
		if _, ok := got[id]; !ok {
			t.Fatalf("recommended calls missing %q in %#v", id, calls)
		}
	}
}

func requireBlockedCallIDs(t *testing.T, calls []BlockedWorkflowCall, want []string) {
	t.Helper()

	if len(calls) != len(want) {
		t.Fatalf("blocked calls = %#v, want IDs %#v", calls, want)
	}
	got := map[string]struct{}{}
	for _, call := range calls {
		got[call.ID] = struct{}{}
		if len(call.RequiredInputsAny) == 0 {
			t.Fatalf("blocked call %#v missing required inputs", call)
		}
	}
	for _, id := range want {
		if _, ok := got[id]; !ok {
			t.Fatalf("blocked calls missing %q in %#v", id, calls)
		}
	}
}

func workflowStringSlicesEqual(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
