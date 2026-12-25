// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"context"
	"errors"
	"testing"
)

func TestDiscoveryResolvesExplicitSeedsWhenGraphCold(t *testing.T) {
	t.Parallel()

	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{
			Seeds: []DiscoverySeed{
				{
					Kind:   BackendLocal,
					Path:   "/tmp/eshu/prod.tfstate",
					RepoID: "platform-infra",
				},
				{
					Kind:          BackendS3,
					TargetScopeID: "aws-prod",
					Bucket:        "app-tfstate-prod",
					Key:           "services/api/terraform.tfstate",
					Region:        "us-east-1",
					RepoID:        "platform-infra",
				},
			},
		},
		BackendFacts: &stubBackendFactReader{},
	}

	candidates, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got, want := len(candidates), 2; got != want {
		t.Fatalf("len(candidates) = %d, want %d", got, want)
	}
	if got, want := candidates[0].Source, DiscoveryCandidateSourceSeed; got != want {
		t.Fatalf("candidates[0].Source = %q, want %q", got, want)
	}
	if got, want := candidates[0].State.BackendKind, BackendLocal; got != want {
		t.Fatalf("candidates[0].State.BackendKind = %q, want %q", got, want)
	}
	if got, want := candidates[1].State.Locator, "s3://app-tfstate-prod/services/api/terraform.tfstate"; got != want {
		t.Fatalf("candidates[1].State.Locator = %q, want %q", got, want)
	}
	if got, want := candidates[1].TargetScopeID, "aws-prod"; got != want {
		t.Fatalf("candidates[1].TargetScopeID = %q, want %q", got, want)
	}
}

func TestDiscoveryWaitsForGitGenerationBeforeGraphDiscovery(t *testing.T) {
	t.Parallel()

	facts := &stubBackendFactReader{}
	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{
			Graph:      true,
			LocalRepos: []string{"platform-infra"},
		},
		GitReadiness: &stubGitReadiness{ready: map[string]bool{"platform-infra": false}},
		BackendFacts: facts,
	}

	candidates, err := resolver.Resolve(context.Background())
	if !IsWaitingOnGitGeneration(err) {
		t.Fatalf("Resolve() error = %v, want waiting_on_git_generation", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("len(candidates) = %d, want 0", len(candidates))
	}
	if facts.calls != 0 {
		t.Fatalf("backend fact reader calls = %d, want 0 while waiting on Git", facts.calls)
	}
	var waiting WaitingOnGitGenerationError
	if !errors.As(err, &waiting) {
		t.Fatalf("Resolve() error type = %T, want WaitingOnGitGenerationError", err)
	}
	if got, want := waiting.Status(), "waiting_on_git_generation"; got != want {
		t.Fatalf("Status() = %q, want %q", got, want)
	}
}

func TestDiscoveryReturnsSeedsWhenGraphWaitsForGitGeneration(t *testing.T) {
	t.Parallel()

	facts := &stubBackendFactReader{}
	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{
			Graph: true,
			Seeds: []DiscoverySeed{{
				Kind:   BackendS3,
				Bucket: "app-tfstate-prod",
				Key:    "services/api/terraform.tfstate",
				Region: "us-east-1",
				RepoID: "platform-infra",
			}},
			LocalRepos: []string{"platform-infra"},
		},
		GitReadiness: &stubGitReadiness{ready: map[string]bool{"platform-infra": false}},
		BackendFacts: facts,
	}

	candidates, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil for seed fallback", err)
	}
	if got, want := len(candidates), 1; got != want {
		t.Fatalf("len(candidates) = %d, want %d", got, want)
	}
	if got, want := candidates[0].Source, DiscoveryCandidateSourceSeed; got != want {
		t.Fatalf("candidates[0].Source = %q, want %q", got, want)
	}
	if facts.calls != 0 {
		t.Fatalf("backend fact reader calls = %d, want 0 while graph waits", facts.calls)
	}
}

func TestDiscoveryDoesNotReadGraphFactsWithoutRepoScope(t *testing.T) {
	t.Parallel()

	facts := &stubBackendFactReader{}
	resolver := DiscoveryResolver{
		Config:       DiscoveryConfig{Graph: true},
		BackendFacts: facts,
	}

	candidates, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("len(candidates) = %d, want 0", len(candidates))
	}
	if facts.calls != 0 {
		t.Fatalf("backend fact reader calls = %d, want 0 without repo scope", facts.calls)
	}
}

func TestDiscoveryReadsGraphFactsWithBackendFilterWithoutRepoScope(t *testing.T) {
	t.Parallel()

	facts := &stubBackendFactReader{
		candidates: []DiscoveryCandidate{{
			State: StateKey{
				BackendKind: BackendS3,
				Locator:     "s3://app-tfstate-prod/services/api/terraform.tfstate",
			},
			Source:        DiscoveryCandidateSourceGraph,
			TargetScopeID: "aws-prod",
			RepoID:        "platform-infra",
			Region:        "us-east-1",
		}},
	}
	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{
			Graph: true,
			BackendFilters: []DiscoveryBackendFilter{{
				TargetScopeID: "aws-prod",
				BackendKind:   BackendS3,
				Bucket:        "app-tfstate-prod",
				Region:        "us-east-1",
			}},
		},
		BackendFacts: facts,
	}

	candidates, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got, want := facts.calls, 1; got != want {
		t.Fatalf("backend fact reader calls = %d, want %d", got, want)
	}
	if got, want := facts.lastQuery.BackendFilters[0].Bucket, "app-tfstate-prod"; got != want {
		t.Fatalf("query backend filter bucket = %q, want %q", got, want)
	}
	if got, want := len(candidates), 1; got != want {
		t.Fatalf("len(candidates) = %d, want %d", got, want)
	}
	if got, want := candidates[0].TargetScopeID, "aws-prod"; got != want {
		t.Fatalf("candidate TargetScopeID = %q, want %q", got, want)
	}
}

func TestDiscoveryReadsGraphFactsAfterGitGenerationCommitted(t *testing.T) {
	t.Parallel()

	facts := &stubBackendFactReader{
		candidates: []DiscoveryCandidate{{
			State: StateKey{
				BackendKind: BackendS3,
				Locator:     "s3://app-tfstate-prod/services/api/terraform.tfstate",
			},
			Source: DiscoveryCandidateSourceGraph,
			RepoID: "platform-infra",
		}},
	}
	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{
			Graph:      true,
			LocalRepos: []string{"platform-infra"},
		},
		GitReadiness: &stubGitReadiness{ready: map[string]bool{"platform-infra": true}},
		BackendFacts: facts,
	}

	candidates, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got, want := facts.calls, 1; got != want {
		t.Fatalf("backend fact reader calls = %d, want %d", got, want)
	}
	if got, want := len(candidates), 1; got != want {
		t.Fatalf("len(candidates) = %d, want %d", got, want)
	}
	if got, want := candidates[0].Source, DiscoveryCandidateSourceGraph; got != want {
		t.Fatalf("candidates[0].Source = %q, want %q", got, want)
	}
}

func TestDiscoveryRejectsGraphLocalCandidate(t *testing.T) {
	t.Parallel()

	resolver := DiscoveryResolver{
		Config:       DiscoveryConfig{Graph: true, LocalRepos: []string{"platform-infra"}},
		GitReadiness: &stubGitReadiness{ready: map[string]bool{"platform-infra": true}},
		BackendFacts: &stubBackendFactReader{
			candidates: []DiscoveryCandidate{{
				State: StateKey{
					BackendKind: BackendLocal,
					Locator:     "/tmp/eshu/prod.tfstate",
				},
				Source: DiscoveryCandidateSourceGraph,
				RepoID: "platform-infra",
			}},
		},
	}

	if _, err := resolver.Resolve(context.Background()); err == nil {
		t.Fatal("Resolve() error = nil, want graph-local candidate rejection")
	}
}

func TestDiscoveryRejectsGraphCandidateOutsideRepoScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		repoID string
	}{
		{name: "blank", repoID: ""},
		{name: "out of scope", repoID: "other-infra"},
		{name: "untrimmed", repoID: " platform-infra "},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resolver := DiscoveryResolver{
				Config:       DiscoveryConfig{Graph: true, LocalRepos: []string{"platform-infra"}},
				GitReadiness: &stubGitReadiness{ready: map[string]bool{"platform-infra": true}},
				BackendFacts: &stubBackendFactReader{
					candidates: []DiscoveryCandidate{{
						State: StateKey{
							BackendKind: BackendS3,
							Locator:     "s3://app-tfstate-prod/services/api/terraform.tfstate",
						},
						Source: DiscoveryCandidateSourceGraph,
						RepoID: tt.repoID,
					}},
				},
			}

			if _, err := resolver.Resolve(context.Background()); err == nil {
				t.Fatal("Resolve() error = nil, want repo-scope rejection")
			}
		})
	}
}

func TestDiscoveryDeduplicatesSeedAndGraphCandidates(t *testing.T) {
	t.Parallel()

	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{
			Graph: true,
			Seeds: []DiscoverySeed{{
				Kind:   BackendS3,
				Bucket: "app-tfstate-prod",
				Key:    "services/api/terraform.tfstate",
				Region: "us-east-1",
				RepoID: "platform-infra",
			}},
			LocalRepos: []string{"platform-infra"},
		},
		GitReadiness: &stubGitReadiness{ready: map[string]bool{"platform-infra": true}},
		BackendFacts: &stubBackendFactReader{
			candidates: []DiscoveryCandidate{{
				State: StateKey{
					BackendKind: BackendS3,
					Locator:     "s3://app-tfstate-prod/services/api/terraform.tfstate",
				},
				Source: DiscoveryCandidateSourceGraph,
				RepoID: "platform-infra",
			}},
		},
	}

	candidates, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got, want := len(candidates), 1; got != want {
		t.Fatalf("len(candidates) = %d, want %d", got, want)
	}
	if got, want := candidates[0].Source, DiscoveryCandidateSourceSeed; got != want {
		t.Fatalf("candidates[0].Source = %q, want seed to win over graph duplicate", got)
	}
}

func TestDiscoveryRejectsPrefixGraphCandidate(t *testing.T) {
	t.Parallel()

	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{Graph: true, LocalRepos: []string{"platform-infra"}},
		GitReadiness: &stubGitReadiness{
			ready: map[string]bool{"platform-infra": true},
		},
		BackendFacts: &stubBackendFactReader{
			candidates: []DiscoveryCandidate{{
				State: StateKey{
					BackendKind: BackendS3,
					Locator:     "s3://app-tfstate-prod/services/api/",
				},
				Source: DiscoveryCandidateSourceGraph,
				RepoID: "platform-infra",
			}},
		},
	}

	if _, err := resolver.Resolve(context.Background()); err == nil {
		t.Fatal("Resolve() error = nil, want prefix candidate rejection")
	}
}

func TestDiscoveryRejectsTerragruntGraphCandidateUntilResolved(t *testing.T) {
	t.Parallel()

	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{Graph: true, LocalRepos: []string{"platform-infra"}},
		GitReadiness: &stubGitReadiness{
			ready: map[string]bool{"platform-infra": true},
		},
		BackendFacts: &stubBackendFactReader{
			candidates: []DiscoveryCandidate{{
				State: StateKey{
					BackendKind: BackendTerragrunt,
					Locator:     "terragrunt://platform-infra/live/prod",
				},
				Source: DiscoveryCandidateSourceGraph,
				RepoID: "platform-infra",
			}},
		},
	}

	if _, err := resolver.Resolve(context.Background()); err == nil {
		t.Fatal("Resolve() error = nil, want unresolved terragrunt rejection")
	}
}
