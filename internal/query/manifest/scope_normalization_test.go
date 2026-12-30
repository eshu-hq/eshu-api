// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifest

import (
	"context"
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

// TestListManifestDependenciesNormalizesRepositoryScope pins #13600: the
// store reads fact_records by exact ingestion scope_id, so a canonical
// repository id (repository:r_... or bare r_...) must reach the store as
// git-repository-scope:<canonical>, while the response keeps naming the
// canonical repository id. A caller that already passes the scope id is
// left unchanged, and legacy name-form ids keep their historical read.
func TestListManifestDependenciesNormalizesRepositoryScope(t *testing.T) {
	cases := []struct {
		name      string
		requestID string
		wantScope string
		wantBody  string
	}{
		{"canonical prefixed", "repository:r_abc123", "git-repository-scope:repository:r_abc123", "repository:r_abc123"},
		{"bare hash id", "r_abc123", "git-repository-scope:repository:r_abc123", "repository:r_abc123"},
		{"already a scope id", "git-repository-scope:repository:r_abc123", "git-repository-scope:repository:r_abc123", "repository:r_abc123"},
		{"legacy name form unchanged", "repo-1", "repo-1", "repo-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeManifestDependencyStore{page: manifestFreshPage()}
			h := &Handler{Store: store}
			recorder := manifestServeRequest(t, h,
				"/api/v0/repository/manifest-dependencies?repository_id="+tc.requestID, nil)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
			}
			if store.last.scopeID != tc.wantScope {
				t.Fatalf("store scopeID = %q, want %q", store.last.scopeID, tc.wantScope)
			}
			body := manifestDecodeBody(t, recorder)
			if body["repository_id"] != tc.wantBody {
				t.Fatalf("repository_id = %v, want %q", body["repository_id"], tc.wantBody)
			}
		})
	}
}

// TestLoadContextSectionNormalizesRepositoryScope pins the same
// normalization on the repository-context section read, whose caller
// passes the graph repository id.
func TestLoadContextSectionNormalizesRepositoryScope(t *testing.T) {
	store := &fakeManifestDependencyStore{page: manifestFreshPage()}
	section, refused, err := LoadContextSection(context.Background(), store, "r_abc123", false)
	if err != nil || refused {
		t.Fatalf("LoadContextSection: refused=%v err=%v, want clean", refused, err)
	}
	if store.last.scopeID != "git-repository-scope:repository:r_abc123" {
		t.Fatalf("store scopeID = %q, want the git repository scope", store.last.scopeID)
	}
	want := "/api/v0/repository/manifest-dependencies?repository_id=repository%3Ar_abc123"
	if section.FullList != want {
		t.Fatalf("FullList = %q, want %q", section.FullList, want)
	}
}

// TestListManifestDependenciesScopedGrantNormalization pins tenant isolation
// under scope normalization: a caller granted either the canonical repository
// id or the git ingestion scope id reads the normalized scope, while an
// out-of-grant repository or a ref-pinned scope fails closed with zero store
// reads.
func TestListManifestDependenciesScopedGrantNormalization(t *testing.T) {
	repoGrant := manifestScopedGrant("repository:r_abc123")
	scopeGrant := &auth.AuthContext{
		Mode:            auth.AuthModeScoped,
		TenantID:        "tenant-a",
		WorkspaceID:     "workspace-a",
		AllowedScopeIDs: []string{"git-repository-scope:repository:r_abc123"},
	}
	otherGrant := manifestScopedGrant("repository:r_other")

	for _, tc := range []struct {
		name      string
		requestID string
		grant     *auth.AuthContext
		wantCalls int
		wantScope string
	}{
		{"repo grant reads canonical id", "repository:r_abc123", repoGrant, 1, "git-repository-scope:repository:r_abc123"},
		{"repo grant reads bare hash id", "r_abc123", repoGrant, 1, "git-repository-scope:repository:r_abc123"},
		{"repo grant reads full scope id", "git-repository-scope:repository:r_abc123", repoGrant, 1, "git-repository-scope:repository:r_abc123"},
		{"scope grant reads canonical id", "repository:r_abc123", scopeGrant, 1, "git-repository-scope:repository:r_abc123"},
		{"other repo grant denied on canonical id", "repository:r_abc123", otherGrant, 0, ""},
		{"other repo grant denied on scope id", "git-repository-scope:repository:r_abc123", otherGrant, 0, ""},
		{"repo grant denied on ref scope", "git-repository-scope:repository:r_abc123@main", repoGrant, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeManifestDependencyStore{page: manifestFreshPage()}
			h := &Handler{Store: store}
			recorder := manifestServeRequest(t, h,
				"/api/v0/repository/manifest-dependencies?repository_id="+tc.requestID, tc.grant)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
			}
			if store.calls != tc.wantCalls {
				t.Fatalf("store calls = %d, want %d", store.calls, tc.wantCalls)
			}
			if tc.wantCalls > 0 && store.last.scopeID != tc.wantScope {
				t.Fatalf("store scopeID = %q, want %q", store.last.scopeID, tc.wantScope)
			}
		})
	}
}
