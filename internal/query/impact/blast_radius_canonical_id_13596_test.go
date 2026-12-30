// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// TestFindBlastRadiusRepositoryCanonicalIDMatchesBareName pins #13596
// item 2: target "repository:r_<id>" with target_type "repository" must
// resolve identically to the bare repository name across all three
// repository blast-radius legs (incoming, outgoing, and Crossplane) while
// excluding self-loop rows matching the anchor repository. The fake behaves
// like the real graph anchors: name queries match only when the target is a
// substring of the repository name, and id queries match only on the
// canonical id.
func TestFindBlastRadiusRepositoryCanonicalIDMatchesBareName(t *testing.T) {
	t.Parallel()

	incomingRows := []map[string]any{
		{"repo": "web", "repo_id": "repository:r_web", "hops": int64(1)},
		{"repo": "payments-core", "repo_id": "repository:r_payments", "hops": int64(2)},
	}
	outgoingRows := []map[string]any{
		{"repo": "worker", "repo_id": "repository:r_worker", "hops": int64(2)},
	}
	crossplaneRows := []map[string]any{
		{"repo": "tenant-claims", "repo_id": "repository:r_tenant_claims", "hops": int64(1), "claim": "payments-db-claim"},
	}

	var (
		incomingByIDCalls   int
		outgoingByIDCalls   int
		crossplaneByIDCalls int
	)
	handler := &Handler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "CONTAINS]-(tier:Tier)"):
					return nil, nil
				case strings.Contains(cypher, "<-[:DEPENDS_ON|USES_MODULE") && strings.Contains(cypher, "s.id IN $repo_ids"):
					incomingByIDCalls++
					ids, _ := params["repo_ids"].([]string)
					if slices.Contains(ids, "repository:r_payments") {
						return incomingRows, nil
					}
					return nil, nil
				case strings.Contains(cypher, "-[:DEPLOYS_FROM|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR") &&
					strings.Contains(cypher, "]->(a:Repository)") &&
					strings.Contains(cypher, "s.id IN $repo_ids"):
					outgoingByIDCalls++
					ids, _ := params["repo_ids"].([]string)
					if slices.Contains(ids, "repository:r_payments") {
						return outgoingRows, nil
					}
					return nil, nil
				case strings.Contains(cypher, "SATISFIED_BY") && strings.Contains(cypher, "s.id = $target_id"):
					crossplaneByIDCalls++
					if got, want := params["target_id"], "repository:r_payments"; got != want {
						t.Fatalf("crossplane target_id = %#v, want %#v", got, want)
					}
					return crossplaneRows, nil
				case strings.Contains(cypher, "<-[:DEPENDS_ON|USES_MODULE") && strings.Contains(cypher, "s.name CONTAINS $target_name"):
					if params["target_name"] == "payments-core" {
						return incomingRows, nil
					}
					return nil, nil
				case strings.Contains(cypher, "-[:DEPLOYS_FROM|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR") &&
					strings.Contains(cypher, "]->(a:Repository)") &&
					strings.Contains(cypher, "s.name CONTAINS $target_name"):
					if params["target_name"] == "payments-core" {
						return outgoingRows, nil
					}
					return nil, nil
				case strings.Contains(cypher, "SATISFIED_BY") && strings.Contains(cypher, "s.name CONTAINS $target_name"):
					if params["target_name"] == "payments-core" {
						return crossplaneRows, nil
					}
					return nil, nil
				default:
					t.Fatalf("unexpected cypher: %s", cypher)
					return nil, nil
				}
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	type affectedEntry struct {
		Repo   string `json:"repo"`
		RepoID string `json:"repo_id"`
		Hops   int    `json:"hops"`
		Claim  string `json:"claim"`
	}
	type blastRadiusResponse struct {
		AffectedCount int             `json:"affected_count"`
		Affected      []affectedEntry `json:"affected"`
	}

	queryBlastRadius := func(target string) blastRadiusResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/impact/blast-radius",
			bytes.NewBufferString(`{"target":"`+target+`","target_type":"repository"}`))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("target %q status = %d body = %s", target, w.Code, w.Body.String())
		}
		var resp blastRadiusResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v (body %s)", err, w.Body.String())
		}
		return resp
	}

	wantAffected := []affectedEntry{
		{Repo: "tenant-claims", RepoID: "repository:r_tenant_claims", Hops: 1, Claim: "payments-db-claim"},
		{Repo: "web", RepoID: "repository:r_web", Hops: 1},
		{Repo: "worker", RepoID: "repository:r_worker", Hops: 2},
	}
	assertResponse := func(label string, got blastRadiusResponse) {
		t.Helper()
		if got.AffectedCount != len(wantAffected) {
			t.Fatalf("%s affected_count = %d, want %d (affected=%+v)", label, got.AffectedCount, len(wantAffected), got.Affected)
		}
		for _, entry := range got.Affected {
			if entry.RepoID == "repository:r_payments" {
				t.Fatalf("%s leaked self-loop repo_id %q in affected: %+v", label, entry.RepoID, got.Affected)
			}
		}
		if !slices.Equal(got.Affected, wantAffected) {
			t.Fatalf("%s affected = %+v, want %+v", label, got.Affected, wantAffected)
		}
	}

	assertResponse("bare name", queryBlastRadius("payments-core"))
	assertResponse("canonical id", queryBlastRadius("repository:r_payments"))

	if incomingByIDCalls != 1 || outgoingByIDCalls != 1 || crossplaneByIDCalls != 1 {
		t.Fatalf("by-id calls = (incoming:%d, outgoing:%d, crossplane:%d), want (1, 1, 1)",
			incomingByIDCalls, outgoingByIDCalls, crossplaneByIDCalls)
	}
}
