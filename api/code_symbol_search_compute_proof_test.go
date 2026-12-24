// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// TestCodeSymbolSearchProofRead is the P-READ proof for the
// symbol-search lane: the shared-key ON success emits one
// postgresql/read span (the single symbol-aware leg) and every leg
// has zero core-origin calls. The spans come from the shared test
// connector wrapper; the production content-pool connector lands
// with the shared code-stores base and emits the same (system,
// operation) pair.
func TestCodeSymbolSearchProofRead(t *testing.T) {
	t.Parallel()

	d := &codeSymbolSearchDB{}
	db := sql.OpenDB(pgpools.WrapReadSpanConnector(d, "code-flow read"))
	t.Cleanup(func() { _ = db.Close() })
	handler, err := buildCodeSymbolSearchHandler(db, nil)
	if err != nil {
		t.Fatalf("buildCodeSymbolSearchHandler: %v", err)
	}
	if handler == nil {
		t.Fatal("buildCodeSymbolSearchHandler returned nil without error")
	}

	srv := NewServer(skeletonTestKey).
		WithCodeSymbolSearchHandler(handler)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, rec, []ProofCase{
		{
			Name: "symbol search local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeSymbolSearchPath, Credential: "valid", Body: codeSymbolSearchCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "symbol search denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeSymbolSearchPath, Credential: "missing", Body: codeSymbolSearchCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeSymbolSearchBuilderThreadsDeps pins the production
// builder contract the boot will call: MountCodeSymbolSearch over
// NewCodeContentReader on the already-open pool, nil Neo4j, the
// threaded ranker, and the defaulted production profile —
// byte-identical to a direct mount of the same deps. The symbol
// route never consults the ranker, so the stub-ranker leg serves
// the same bytes as the nil leg.
func TestCodeSymbolSearchBuilderThreadsDeps(t *testing.T) {
	t.Parallel()

	for _, ranker := range []codeSymbolSearchRanker{nil, stubSymbolRanker{}} {
		d := &codeSymbolSearchDB{}
		db := sql.OpenDB(d)
		t.Cleanup(func() { _ = db.Close() })
		got, err := buildCodeSymbolSearchHandler(db, ranker)
		if err != nil {
			t.Fatalf("buildCodeSymbolSearchHandler: %v", err)
		}
		if got == nil {
			t.Fatal("buildCodeSymbolSearchHandler returned nil without error")
		}

		direct := http.NewServeMux()
		deps := codequery.CodeSearchDeps{
			Content:      localquery.NewCodeContentReader(db, nil),
			HybridRanker: ranker,
		}
		if err := codequery.MountCodeSymbolSearch(direct, deps); err != nil {
			t.Fatalf("MountCodeSymbolSearch: %v", err)
		}

		for _, accept := range []string{"", EnvelopeMIME} {
			wantReq := codeSearchAuthedPost(codeSymbolSearchPath, codeSymbolSearchCanonicalBody, accept)
			wantReq = wantReq.WithContext(localquery.ContextWithSharedAuthContext(wantReq.Context()))
			want := httptest.NewRecorder()
			direct.ServeHTTP(want, wantReq)

			gotReq := codeSearchAuthedPost(codeSymbolSearchPath, codeSymbolSearchCanonicalBody, accept)
			gotReq = gotReq.WithContext(localquery.ContextWithSharedAuthContext(gotReq.Context()))
			rec := httptest.NewRecorder()
			got.ServeHTTP(rec, gotReq)

			if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
				t.Errorf("Accept %q: builder %d %q, want direct %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
			}
		}
	}
}
