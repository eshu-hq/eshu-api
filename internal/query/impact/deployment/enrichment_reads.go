// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deployment

import (
	"context"
	"fmt"
	"sync"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// provisioningChainReadConcurrency caps how many candidate repositories are
// read at once. The API read pool is small (ESHU_API_READ_MAX_CONNS), so the
// fan-out stays well below it and leaves room for sibling story sections.
const provisioningChainReadConcurrency = 4

// provisioningChainEntityTypes are the only entity kinds
// collectProvisioningChainEvidence keeps. Asking the store for just these
// keeps the read from paging thousands of unrelated entities (and their
// source_cache bodies) per candidate repository.
var provisioningChainEntityTypes = []string{
	"TerraformModule",
	"TerragruntConfig",
	"TerragruntDependency",
}

// readProvisioningChainEntities loads the infrastructure entities of every
// candidate with bounded concurrency. Results are index-aligned with
// candidates, so the caller's output order does not depend on which read
// finishes first. The first failure cancels the remaining reads and is
// returned wrapped with the repository it came from.
func readProvisioningChainEntities(
	ctx context.Context,
	content querycontract.ContentStore,
	candidates []ProvisioningRepositoryCandidate,
) ([][]querycontract.EntityContent, error) {
	results := make([][]querycontract.EntityContent, len(candidates))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		slots    = make(chan struct{}, provisioningChainReadConcurrency)
	)
	for i := range candidates {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-slots }()
			repoID := candidates[i].RepoID
			entities, err := content.ListRepoEntitiesByTypes(
				ctx, repoID, provisioningChainEntityTypes, querycontract.RepositorySemanticEntityLimit,
			)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("list provisioning entities for %q: %w", repoID, err)
					cancel()
				}
				mu.Unlock()
				return
			}
			results[i] = entities
		}(i)
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("list provisioning entities: %w", err)
	}
	return results, nil
}
