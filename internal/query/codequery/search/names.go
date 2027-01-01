// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package search

import (
	"context"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/taxonomy"

	"github.com/eshu-hq/eshu-api/internal/query/entitysemantics"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/entity"
)

// SearchGlobalEntityNames runs a global entity-name lookup over the
// content store: substring or exact match across every repository for an
// unscoped caller, or bounded to the granted repositories for a scoped
// one. A grantless caller resolves to no rows.
func SearchGlobalEntityNames(
	ctx context.Context,
	store querycontract.ContentStore,
	name, language string,
	limit int,
	exact bool,
) ([]map[string]any, error) {
	results, _, err := SearchGlobalEntityNamesWithFreshness(ctx, store, name, language, limit, exact)
	return results, err
}

// SearchGlobalEntityNamesWithFreshness runs SearchGlobalEntityNames and also
// returns the indexed_at timestamps keyed by entity_id so handlers can stamp
// truth.freshness.observed_at on the returned page (#946).
func SearchGlobalEntityNamesWithFreshness(
	ctx context.Context,
	store querycontract.ContentStore,
	name, language string,
	limit int,
	exact bool,
) ([]map[string]any, map[string]time.Time, error) {
	access := querycontract.RepositoryAccessFilterFromContext(ctx)
	if access.Empty() {
		return []map[string]any{}, nil, nil
	}
	searcher, ok := store.(entity.EntityNameSearcher)
	if !ok {
		return nil, nil, entity.ErrEntityNameSearchUnavailable
	}
	search := entity.EntityNameSearch{Name: name, Match: entity.EntityNameMatchSubstring, Scope: entity.EntityNameScopeAll, Limit: limit}
	if exact {
		search.Match = entity.EntityNameMatchExact
	}
	if access.Scoped() {
		search.Scope = entity.EntityNameScopeRepositories
		search.RepositoryIDs = access.RepositorySearchIDs()
	}
	if strings.TrimSpace(language) != "" {
		search.Languages = taxonomy.NormalizedLanguageVariants(language)
	}
	rows, err := searcher.SearchEntityNames(ctx, search)
	if err != nil {
		return nil, nil, err
	}
	results := make([]map[string]any, 0, len(rows))
	var indexedAtByID map[string]time.Time
	for _, entity := range rows {
		result := map[string]any{
			"entity_id": entity.EntityID, "entity_name": entity.EntityName, "entity_type": entity.EntityType,
			"name": entity.EntityName, "labels": []string{entity.EntityType}, "repo_name": entity.RepoName,
			"file_path": entity.RelativePath, "start_line": entity.StartLine, "end_line": entity.EndLine,
			"language": entity.Language, "metadata": entity.Metadata, "repo_id": entity.RepoID,
		}
		entitysemantics.AttachSemanticSummary(result)
		results = append(results, result)
		if !entity.IndexedAt.IsZero() && entity.EntityID != "" {
			if indexedAtByID == nil {
				indexedAtByID = make(map[string]time.Time, len(rows))
			}
			if entity.IndexedAt.After(indexedAtByID[entity.EntityID]) {
				indexedAtByID[entity.EntityID] = entity.IndexedAt
			}
		}
	}
	return results, indexedAtByID, nil
}
