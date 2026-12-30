// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

type fakeSummaryHTTPStore struct {
	summary CloudResourceSummary
	called  bool
}

func (s *fakeSummaryHTTPStore) ListCloudResourceIdentities(context.Context, CloudResourceListPageFilter) ([]CloudResourceListIdentity, error) {
	return nil, nil
}

func (s *fakeSummaryHTTPStore) SummarizeCloudResources(context.Context, CloudResourceSummaryFilter) (CloudResourceSummary, error) {
	s.called = true
	return s.summary, nil
}

// TestBuildStampedLiveOriginStampsCTEUsesIngestionScopesDirectly guards #13588:
// live_origin_stamps must resolve active (scope_id, active_generation_id) pairs
// from ingestion_scopes + scope_generations (excluding vulnerability_intelligence
// scopes) instead of running a full-table DISTINCT scan over
// cloud_resource_origin_inputs (635 MB heap in production).
func TestBuildStampedLiveOriginStampsCTEUsesIngestionScopesDirectly(t *testing.T) {
	t.Parallel()

	for _, allScopes := range []bool{true, false} {
		repoArg, scopeArg := "", ""
		if !allScopes {
			repoArg, scopeArg = "$1", "$2"
		}
		cte := buildStampedLiveOriginStampsCTE(allScopes, repoArg, scopeArg)
		if strings.Contains(cte, "FROM cloud_resource_origin_inputs") {
			t.Fatalf("allScopes=%v: live_origin_stamps must not full-scan cloud_resource_origin_inputs:\n%s", allScopes, cte)
		}
		if !strings.Contains(cte, "FROM ingestion_scopes AS scope") {
			t.Fatalf("allScopes=%v: live_origin_stamps must start from ingestion_scopes:\n%s", allScopes, cte)
		}
		if !strings.Contains(cte, "scope.collector_kind IS DISTINCT FROM 'vulnerability_intelligence'") {
			t.Fatalf("allScopes=%v: live_origin_stamps must exclude vulnerability_intelligence scopes:\n%s", allScopes, cte)
		}
		if !strings.Contains(cte, "scope.active_generation_id") {
			t.Fatalf("allScopes=%v: live_origin_stamps must join on scope.active_generation_id:\n%s", allScopes, cte)
		}
	}
}

// TestCloudResourceSummaryPostgresExplainsActiveGenerationDenominator guards #13588:
// when GET /api/v0/cloud/resources/summary answers from the Postgres owner ledger
// (for example group_by=management_origin), truth.reason states that
// active-generation liveness filtering excludes unstamped or superseded owner
// rows vs unscoped Neo4j graph summaries, while empty-grant short-circuits use
// their own non-query reason without misusing truth.omissions.
func TestCloudResourceSummaryPostgresExplainsActiveGenerationDenominator(t *testing.T) {
	t.Parallel()

	store := &fakeSummaryHTTPStore{
		summary: CloudResourceSummary{
			Total: 39092,
			Groups: []CloudResourceSummaryGroup{
				{Key: "observed", Count: 23408},
				{Key: "unknown", Count: 8459},
			},
			HasTotalGroups: true,
			TotalGroups:    2,
		},
	}
	handler := &InfraHandler{
		CloudResources: store,
		Profile:        querycontract.ProfileLocalAuthoritative,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/cloud/resources/summary?provider=aws&group_by=management_origin", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	if !store.called {
		t.Fatal("expected SummarizeCloudResources to run on Postgres owner ledger")
	}
	var env struct {
		Truth struct {
			Reason    string                        `json:"reason"`
			Omissions []querycontract.TruthOmission `json:"omissions"`
		} `json:"truth"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !strings.Contains(env.Truth.Reason, "superseded") || !strings.Contains(env.Truth.Reason, "Neo4j") {
		t.Fatalf("truth.reason must explain active-generation denominator delta vs Neo4j:\n%s", env.Truth.Reason)
	}
	if len(env.Truth.Omissions) != 0 {
		t.Fatalf("truth.omissions = %+v, want empty (TruthOmission is reserved for withheld sections)", env.Truth.Omissions)
	}

	// Empty-grant and disallowed owning_repo_id short-circuits must not claim
	// the owner ledger was queried.
	for name, tc := range map[string]struct {
		target string
		auth   auth.AuthContext
	}{
		"empty_grant": {
			target: "/api/v0/cloud/resources/summary?provider=aws&group_by=management_origin",
			auth:   auth.AuthContext{Mode: auth.AuthModeScoped},
		},
		"disallowed_owning_repo": {
			target: "/api/v0/cloud/resources/summary?provider=aws&group_by=management_origin&owning_repo_id=repo-b",
			auth:   auth.AuthContext{Mode: auth.AuthModeScoped, AllowedRepositoryIDs: []string{"repo-a"}},
		},
	} {
		store.called = false
		scopedReq := httptest.NewRequest(http.MethodGet, tc.target, nil)
		scopedReq.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		scopedReq = scopedReq.WithContext(auth.ContextWithAuthContext(scopedReq.Context(), tc.auth))
		sw := httptest.NewRecorder()
		mux.ServeHTTP(sw, scopedReq)
		if sw.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200; body = %s", name, sw.Code, sw.Body.String())
		}
		if store.called {
			t.Fatalf("%s request must not query SummarizeCloudResources", name)
		}
		var scopedEnv struct {
			Truth struct {
				Reason string `json:"reason"`
			} `json:"truth"`
		}
		if err := json.Unmarshal(sw.Body.Bytes(), &scopedEnv); err != nil {
			t.Fatalf("%s json.Unmarshal: %v", name, err)
		}
		if scopedEnv.Truth.Reason != cloudResourceSummaryEmptyGrantReason {
			t.Fatalf("%s truth.reason = %q, want %q", name, scopedEnv.Truth.Reason, cloudResourceSummaryEmptyGrantReason)
		}
	}
}
