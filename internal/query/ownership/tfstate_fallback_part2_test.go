// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ownership

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/relationships/tfstatebackend"
)

// TestResolveTerraformStateARNFallbackMalformedScopeClaimsNothing proves a
// match whose StateScopeID is not a canonical state_snapshot:<backend>:<hash>
// id contributes no ownership claim: an unscoped caller sees
// no_repository_owner with the anchor-recorded resource rather than a claim
// resolved through a misparsed backend key.
func TestResolveTerraformStateARNFallbackMalformedScopeClaimsNothing(t *testing.T) {
	t.Parallel()

	malformed := tfstateFallbackMatch()
	malformed.StateScopeID = "bogus-scope-id"
	h := &Handler{
		Neo4j:              &fakeOwnershipGraph{},
		Content:            &fakeOwnershipContent{},
		Correlations:       &fakeBatchCatalogStore{},
		TerraformStateARNs: &fakeTerraformStateARNLookup{matches: []ActiveStateARNMatch{malformed}},
		TerraformStateBackends: tfstatebackend.NewResolver(&fakeTerraformBackendQuery{
			rows: map[tfstatebackend.BackendLocatorKey][]tfstatebackend.TerraformBackendRow{
				{BackendKind: "s3", LocatorHash: "locator-orders"}: {tfstateFallbackBackendRow(tfstateFallbackRepo)},
			},
		}),
	}

	rec := invokeResolve(t, h, `{"resources":["`+tfstateFallbackAlarmARN+`"]}`, context.Background(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	res := resolveSingleResult(t, rec.Body.Bytes())
	if res.Status != StatusUnresolved || res.Reason != ReasonNoRepositoryOwner {
		t.Fatalf("result = %+v, want unresolved no_repository_owner", res)
	}
	if res.Resource == nil || res.Resource.ARN != tfstateFallbackAlarmARN {
		t.Fatalf("resource = %+v, want tfstate anchor carrying the alarm ARN", res.Resource)
	}
}

// TestResolveTerraformStateARNFallbackSkipsAnchoredAndNonARNSelectors proves
// the fallback only consults Postgres for unanchored ARN selectors: graph
// anchors and repository selectors never trigger the lookup.
func TestResolveTerraformStateARNFallbackSkipsAnchoredAndNonARNSelectors(t *testing.T) {
	t.Parallel()

	arns := &fakeTerraformStateARNLookup{}
	h := &Handler{
		Neo4j: &fakeOwnershipGraph{
			anchorRows: []map[string]any{
				{"matched_selector": "arn:anchored", "node_label": "CloudResource", "uid": "cr:anchored", "resource_type": "aws_lambda_function", "name": "anchored", "arn": "arn:anchored"},
			},
		},
		Content: &fakeOwnershipContent{
			entries: []querycontract.RepositoryCatalogEntry{
				{ID: "repository:acme", Name: "acme-web", RepoSlug: "acme/web"},
			},
		},
		Correlations:           &fakeBatchCatalogStore{},
		TerraformStateARNs:     arns,
		TerraformStateBackends: tfstatebackend.NewResolver(&fakeTerraformBackendQuery{}),
	}

	rec := invokeResolve(t, h, `{"resources":["arn:anchored","acme/web"]}`, context.Background(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if arns.calls != 0 {
		t.Fatalf("ARN lookup calls = %d, want 0 (anchored ARN + repo selector skip the fallback)", arns.calls)
	}
}

// TestResolveTerraformStateARNFallbackDisabledWithoutWiring proves existing
// behavior is preserved when the fallback stores are unwired: a state-only
// ARN resolves not_found without consulting Postgres.
func TestResolveTerraformStateARNFallbackDisabledWithoutWiring(t *testing.T) {
	t.Parallel()

	h := &Handler{
		Neo4j:        &fakeOwnershipGraph{},
		Content:      &fakeOwnershipContent{},
		Correlations: &fakeBatchCatalogStore{},
	}

	rec := invokeResolve(t, h, `{"resources":["`+tfstateFallbackAlarmARN+`"]}`, context.Background(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	res := resolveSingleResult(t, rec.Body.Bytes())
	if res.Status != StatusUnresolved || res.Reason != ReasonNotFound {
		t.Fatalf("result = %+v, want unresolved not_found", res)
	}
}

// TestResolveTerraformStateARNFallbackStorageErrorsFailClosed pins the error
// contract for both fallback storage dependencies: ARN-index and backend-query
// failures fail the ownership request closed (HTTP 500) rather than silently
// downgrading to not_found.
func TestResolveTerraformStateARNFallbackStorageErrorsFailClosed(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("postgres unavailable")
	cases := []struct {
		name    string
		arns    *fakeTerraformStateARNLookup
		backend *fakeTerraformBackendQuery
	}{
		{
			name:    "arn_index_error",
			arns:    &fakeTerraformStateARNLookup{err: sentinel},
			backend: &fakeTerraformBackendQuery{},
		},
		{
			name:    "backend_resolver_error",
			arns:    &fakeTerraformStateARNLookup{matches: []ActiveStateARNMatch{tfstateFallbackMatch()}},
			backend: &fakeTerraformBackendQuery{err: sentinel},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := &Handler{
				Neo4j:                  &fakeOwnershipGraph{},
				Content:                &fakeOwnershipContent{},
				Correlations:           &fakeBatchCatalogStore{},
				TerraformStateARNs:     tc.arns,
				TerraformStateBackends: tfstatebackend.NewResolver(tc.backend),
			}
			rec := invokeResolve(t, h, `{"resources":["`+tfstateFallbackAlarmARN+`"]}`, context.Background(), false)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
