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
// resolve identically to the bare repository name. The fake behaves like
// the real graph anchors: name queries match only when the target is a
// substring of the repository name, id queries only when repo_ids carry
// the canonical id.
func TestFindBlastRadiusRepositoryCanonicalIDMatchesBareName(t *testing.T) {
	t.Parallel()

	affectedRows := []map[string]any{
		{"repo": "web", "repo_id": "repository:r_web", "hops": int64(1)},
		{"repo": "worker", "repo_id": "repository:r_worker", "hops": int64(2)},
	}
	handler := &Handler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "CONTAINS]-(tier:Tier)"):
					return nil, nil
				case strings.Contains(cypher, "s.id IN $repo_ids"):
					ids, _ := params["repo_ids"].([]string)
					if slices.Contains(ids, "repository:r_payments") {
						return affectedRows, nil
					}
					return nil, nil
				case strings.Contains(cypher, "s.id = $target_id"):
					return nil, nil
				case strings.Contains(cypher, "s.name CONTAINS $target_name"):
					if params["target_name"] == "payments-core" {
						return affectedRows, nil
					}
					return nil, nil
				case strings.Contains(cypher, "SATISFIED_BY"):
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

	countFor := func(target string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/impact/blast-radius",
			bytes.NewBufferString(`{"target":"`+target+`","target_type":"repository"}`))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("target %q status = %d body = %s", target, w.Code, w.Body.String())
		}
		var resp struct {
			AffectedCount int `json:"affected_count"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v (body %s)", err, w.Body.String())
		}
		return resp.AffectedCount
	}

	if got, want := countFor("payments-core"), 2; got != want {
		t.Fatalf("bare name affected_count = %d, want %d", got, want)
	}
	if got, want := countFor("repository:r_payments"), 2; got != want {
		t.Fatalf("canonical id affected_count = %d, want %d (same as bare name)", got, want)
	}
}
