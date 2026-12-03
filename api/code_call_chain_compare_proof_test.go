// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// TestCodeCallChainCompareProofRead is the P-READ proof: the ON
// success emits one Neo4j read span; every leg has zero core calls.
func TestCodeCallChainCompareProofRead(t *testing.T) {
	t.Parallel()

	graph := callChainCompareSingleHop()
	srv, lane, _, _ := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, lane)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "compare local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeCallChainComparePath, Credential: "valid", Body: codeCallChainCompareCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "compare denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeCallChainComparePath, Credential: "missing", Body: codeCallChainCompareCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
