// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deployment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// typedRendezvousStore answers only the type-filtered entity read. Each read
// blocks until the configured number of reads are in flight at once, so a
// sequential loader trips the rendezvous timeout instead of passing.
type typedRendezvousStore struct {
	querycontract.ContentStore
	entities   map[string][]querycontract.EntityContent
	failRepo   string
	rendezvous bool
	want       int

	mu        sync.Mutex
	typeSets  [][]string
	untyped   int
	maxFlight int
	inFlight  int
	arrived   int
}

func (s *typedRendezvousStore) ListRepoEntities(context.Context, string, int) ([]querycontract.EntityContent, error) {
	s.mu.Lock()
	s.untyped++
	s.mu.Unlock()
	return nil, errors.New("unfiltered ListRepoEntities must not be used for provisioning chains")
}

func (s *typedRendezvousStore) ListRepoEntitiesByTypes(
	ctx context.Context,
	repoID string,
	entityTypes []string,
	_ int,
) ([]querycontract.EntityContent, error) {
	s.mu.Lock()
	s.typeSets = append(s.typeSets, append([]string(nil), entityTypes...))
	s.inFlight++
	s.arrived++
	if s.inFlight > s.maxFlight {
		s.maxFlight = s.inFlight
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inFlight--
		s.mu.Unlock()
	}()

	if s.rendezvous {
		deadline := time.After(2 * time.Second)
		for {
			s.mu.Lock()
			arrived := s.arrived
			s.mu.Unlock()
			if arrived >= s.want {
				break
			}
			select {
			case <-deadline:
				return nil, fmt.Errorf("reads never overlapped: only %d reads arrived", arrived)
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Millisecond):
			}
		}
	}
	if repoID == s.failRepo {
		return nil, errors.New("store down")
	}
	return s.entities[repoID], nil
}

func provisioningCandidates(count int) []ProvisioningRepositoryCandidate {
	candidates := make([]ProvisioningRepositoryCandidate, 0, count)
	for i := 0; i < count; i++ {
		candidates = append(candidates, ProvisioningRepositoryCandidate{
			RepoID:            fmt.Sprintf("repo-%02d", i),
			RepoName:          fmt.Sprintf("org/consumer-%02d", i),
			RelationshipTypes: []string{"USES_MODULE"},
		})
	}
	return candidates
}

// TestLoadProvisioningSourceChainsReadsOnlyInfraTypesConcurrently pins the
// #930 fix for the 3.1s provisioning_source_chains stage: the loader used to
// read up to 5000 unfiltered entities per candidate, one candidate at a time,
// then discard everything except the three Terraform/Terragrunt kinds.
func TestLoadProvisioningSourceChainsReadsOnlyInfraTypesConcurrently(t *testing.T) {
	t.Parallel()

	const candidates = 3
	store := &typedRendezvousStore{
		rendezvous: true,
		want:       candidates,
		entities: map[string][]querycontract.EntityContent{
			"repo-01": {terraformEntity("TerraformModule", "infra/main.tf", map[string]any{"source": "./modules/db"})},
		},
	}
	got, err := LoadProvisioningSourceChainsFromCandidates(t.Context(), store, provisioningCandidates(candidates))
	if err != nil {
		t.Fatalf("LoadProvisioningSourceChainsFromCandidates() error = %v, want reads to overlap", err)
	}
	if store.untyped != 0 {
		t.Fatalf("unfiltered ListRepoEntities calls = %d, want 0", store.untyped)
	}
	if len(store.typeSets) != candidates {
		t.Fatalf("type-filtered reads = %d, want one per candidate (%d)", len(store.typeSets), candidates)
	}
	for _, types := range store.typeSets {
		if len(types) != 3 || types[0] != "TerraformModule" || types[1] != "TerragruntConfig" || types[2] != "TerragruntDependency" {
			t.Fatalf("entity types = %v, want [TerraformModule TerragruntConfig TerragruntDependency]", types)
		}
	}
	if len(got) != candidates {
		t.Fatalf("chains = %d, want %d", len(got), candidates)
	}
	for i, chain := range got {
		if want := fmt.Sprintf("repo-%02d", i); chain["repo_id"] != want {
			t.Fatalf("chain[%d].repo_id = %v, want %s (deterministic sorted order)", i, chain["repo_id"], want)
		}
	}
	if modules, _ := got[1]["modules"].([]string); len(modules) != 1 || modules[0] != "modules/db" {
		t.Fatalf("chain[1].modules = %v, want the normalized module evidence", got[1]["modules"])
	}
}

// TestLoadProvisioningSourceChainsBoundsReadConcurrency proves the fan-out is
// capped so a wide candidate set cannot monopolize the read pool.
func TestLoadProvisioningSourceChainsBoundsReadConcurrency(t *testing.T) {
	t.Parallel()

	store := &typedRendezvousStore{}
	if _, err := LoadProvisioningSourceChainsFromCandidates(t.Context(), store, provisioningCandidates(40)); err != nil {
		t.Fatalf("error = %v, want nil", err)
	}
	if store.maxFlight > provisioningChainReadConcurrency {
		t.Fatalf("max in-flight reads = %d, want <= %d", store.maxFlight, provisioningChainReadConcurrency)
	}
}

// TestLoadProvisioningSourceChainsWrapsFirstReadFailure keeps the typed,
// wrapped failure contract: the failing repository is named and the cause
// stays reachable with errors.Is.
func TestLoadProvisioningSourceChainsWrapsFirstReadFailure(t *testing.T) {
	t.Parallel()

	store := &typedRendezvousStore{failRepo: "repo-01"}
	_, err := LoadProvisioningSourceChainsFromCandidates(t.Context(), store, provisioningCandidates(3))
	if err == nil {
		t.Fatal("error = nil, want the store failure")
	}
	if want := `list provisioning entities for "repo-01"`; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to name %q", err, want)
	}
}
