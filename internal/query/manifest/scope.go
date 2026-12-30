// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifest

import (
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// manifestRepositoryScope resolves one caller-supplied repository id to
// the (canonicalRepositoryID, scopeID) pair the manifest read needs.
// The store reads fact_records by exact ingestion scope_id, and the git
// collector names a repository's scope
// git-repository-scope:<canonical repository id>, so a canonical id
// (repository:r_...) or a bare hash id (r_...) must be expanded before
// the read or it matches no scope and the page is silently empty
// (#13600). A caller that already passes the scope id keeps it
// unchanged. Any other form (legacy name-form ids the historical read
// served as-is) passes through untouched.
func manifestRepositoryScope(repositoryID string) (string, string) {
	id := strings.TrimSpace(repositoryID)
	switch {
	case strings.HasPrefix(id, querycontract.GitRepositoryScopePrefix):
		if canonical := querycontract.CanonicalRepositoryIDForScopeID(id); canonical != "" {
			return canonical, id
		}
		return id, id
	case strings.HasPrefix(id, "repository:"):
		return id, querycontract.GitRepositoryScopePrefix + id
	case strings.HasPrefix(id, "r_") && !strings.Contains(id, ":"):
		canonical := "repository:" + id
		return canonical, querycontract.GitRepositoryScopePrefix + canonical
	default:
		return id, id
	}
}
