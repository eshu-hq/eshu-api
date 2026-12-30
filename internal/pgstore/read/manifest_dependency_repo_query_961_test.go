// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgread

import (
	"strings"
	"testing"
)

func TestRepositoryManifestDependencyQuerySelection961(t *testing.T) {
	t.Parallel()

	canon := repositoryManifestDependencyQuery("git-repository-scope:repository:r_example")
	if canon != listActiveRepositoryManifestDependencyFactsByRepoIDQuery {
		t.Fatalf("canonical scope did not select repo_id-anchored query")
	}
	if !strings.Contains(canon, "fact.payload->>'repo_id' = split_part(regexp_replace($1::text, '^git-repository-scope:', ''), '@', 1)") {
		t.Fatalf("canonical query missing leading payload->>'repo_id' predicate:\n%s", canon)
	}
	if got := manifestDependencyReadLabel(canon); got != manifestDependencyReadRepository {
		t.Fatalf("canonical query label = %q, want %q", got, manifestDependencyReadRepository)
	}
	base, err := deriveDeltaOverlayBaseQuery(canon, repositoryManifestDeltaOverlayScopeParam)
	if err != nil {
		t.Fatalf("deriveDeltaOverlayBaseQuery(canonical): %v", err)
	}
	if !strings.Contains(base, "fact.payload->>'repo_id' = split_part(regexp_replace($1::text, '^git-repository-scope:', ''), '@', 1)") {
		t.Fatalf("derived base query dropped payload->>'repo_id' predicate:\n%s", base)
	}

	legacy := repositoryManifestDependencyQuery("repo-manifest-full")
	if legacy != listActiveRepositoryManifestDependencyFactsQuery {
		t.Fatalf("legacy scope did not preserve scope-only query")
	}
}
