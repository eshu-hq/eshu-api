// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http/httptest"
	"testing"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// TestCodeQualityInspectBuilderMountsOverGraphFake pins the lane
// builder's mount leg (satellite eshu-hq/eshu-api#389): a non-nil
// graph mounts the real coreserve quality-inspect mount, and the
// handler answers the canonical page byte-identical to the directly
// mounted reference with exactly one bounded read. The nil leg lives
// in TestCodeQualityInspectNilReaderRefusesLocal503; the mount-error
// leg is unreachable (the builder never passes a nil mux, the
// mount's only failure).
func TestCodeQualityInspectBuilderMountsOverGraphFake(t *testing.T) {
	t.Parallel()

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := buildCodeQualityInspectHandler(codequery.CodeGraphScanDeps{Neo4j: graph})
	if handler == nil {
		t.Fatal("builder over a live graph = nil, want the mounted lane handler")
	}
	want := qualityInspectReferenceAnswer(t, qualityInspectCanonicalBody, "", nil)
	if want.Code != 200 {
		t.Fatalf("reference answer = %d %q, want a 200 truncated page", want.Code, want.Body.String())
	}
	req := qualityInspectRequest(codeQualityInspectPath, qualityInspectCanonicalBody, "")
	req = req.WithContext(localquery.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("builder = %d %q, want the reference %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if got := graph.calls.Load(); got != 1 {
		t.Errorf("bounded reads = %d, want 1", got)
	}
}
