// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// TestCollectorFailuresProofRead is the P-READ proof: the shared-key ON
// success emits internal/failureread's two postgresql/read spans (the
// primary check and core's read) from the production store path (the
// scripted database emits none), the credential-less denial stays
// span-silent, and every leg has zero core-origin calls.
func TestCollectorFailuresProofRead(t *testing.T) {
	t.Parallel()

	store, _ := readerProofStore(t, "permission_hidden")
	srv := NewServer("http://core.invalid", skeletonTestKey).WithCollectorFailuresCompute(true).WithCollectorFailureStore(store)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "collector-failures local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "valid", Body: collectorFailuresBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name: "collector-failures denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "missing", Body: collectorFailuresBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCollectorFailuresProofFlow is the P-FLOW proof: an ordered
// shared-key flow (field 400, success, v1-alias success) with zero core
// calls and the four store spans of the two reads, plus the denial case.
func TestCollectorFailuresProofFlow(t *testing.T) {
	t.Parallel()

	store, _ := readerProofStore(t, "permission_hidden")
	srv := NewServer("http://core.invalid", skeletonTestKey).WithCollectorFailuresCompute(true).WithCollectorFailureStore(store)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "collector-failures ordered flow", Kind: ProofFlow,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "valid", Body: `{}`},
				{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "valid", Body: collectorFailuresBody},
				{Method: http.MethodPost, Path: "/api/v1/admin/collector-failures/query", Credential: "valid", Body: collectorFailuresBody},
			},
			WantStatuses: []int{http.StatusBadRequest, http.StatusOK, http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 4, Max: 4}},
		},
		{
			Name: "collector-failures flow denial", Kind: ProofFlow,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath + "/", Credential: "missing", Body: collectorFailuresBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
