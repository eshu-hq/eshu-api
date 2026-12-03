// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// TestCodeScanImportsInvestigateProofRead is the P-READ proof for the
// imports lane: the shared-key ON success emits one (neo4j, read)
// span from the bounded list read and every leg has zero core-origin
// calls.
func TestCodeScanImportsInvestigateProofRead(t *testing.T) {
	t.Parallel()

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, _, _ := importsInvestigateLaneServer(t, handler, nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	chain := importsInvestigateLaneChain(srv, rec)

	RunProof(t, chain, counter, rec, []ProofCase{
		{
			Name: "imports local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeImportsInvestigatePath, Credential: "valid", Body: importsInvestigateCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "imports denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeImportsInvestigatePath, Credential: "missing", Body: importsInvestigateCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
