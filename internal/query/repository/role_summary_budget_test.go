// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// barrierStore is a content-store presence port that signals arrival and then
// waits for release, so a test can prove the three role-summary legs are in
// flight at the same moment.
type barrierStore struct {
	presenceContentStore
	arrive  func()
	release <-chan struct{}
}

func (s *barrierStore) RepositoryEntityTypePresence(ctx context.Context, repoIDs, entityTypes []string) (map[string][]string, error) {
	s.arrive()
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.presenceContentStore.RepositoryEntityTypePresence(ctx, repoIDs, entityTypes)
}

func roleSummaryRepos() []map[string]any {
	return []map[string]any{{"id": "repository:svc"}, {"id": "repository:iac"}}
}

// TestRoleSummaryLegsRunConcurrently pins eshu-hq/eshu-api#930: the two graph
// traversals and the content-store read used to run back to back under one
// timer, so a page paid the sum of all three (13-30s observed). Each leg must
// be in flight at once, so the page pays only the slowest leg. The test fails
// by timing out on the rendezvous when any leg waits for another to finish.
func TestRoleSummaryLegsRunConcurrently(t *testing.T) {
	t.Parallel()

	var arrived sync.WaitGroup
	arrived.Add(3)
	release := make(chan struct{})
	arrive := func() { arrived.Done() }
	reader := graph.FakeRepoGraphReader{
		RunFn: func(ctx context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			arrive()
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if strings.Contains(cypher, "workload_count") {
				return []map[string]any{{"repo_id": "repository:svc", "workload_count": int64(2)}}, nil
			}
			return []map[string]any{{"repo_id": "repository:svc", "platform_type": "kubernetes"}}, nil
		},
	}
	store := &barrierStore{
		presenceContentStore: presenceContentStore{types: map[string][]string{"repository:iac": {"TerraformResource"}}},
		arrive:               arrive,
		release:              release,
	}

	done := make(chan repositoryRoleSummary, 1)
	go func() {
		done <- loadRepositoryRoleSummaryWithBudget(
			context.Background(), nil, reader, store, querycontract.RepositoryAccessFilter{}, roleSummaryRepos(), 5*time.Second,
		)
	}()
	rendezvous := make(chan struct{})
	go func() { arrived.Wait(); close(rendezvous) }()
	select {
	case <-rendezvous:
		close(release)
	case <-time.After(3 * time.Second):
		t.Fatal("role-summary legs did not all start before any finished: they run sequentially")
	}
	summary := <-done
	if summary.incomplete {
		t.Fatalf("summary.incomplete = true, want a complete read: %+v", summary)
	}
	if got := summary.workloadCounts["repository:svc"]; got != 2 {
		t.Errorf("workload count = %d, want 2", got)
	}
	if got := summary.platforms["repository:svc"]; len(got) != 1 || got[0] != "kubernetes" {
		t.Errorf("platforms = %v, want [kubernetes]", got)
	}
	if got := summary.entityTypes["repository:iac"]; len(got) != 1 {
		t.Errorf("entity types = %v, want one TerraformResource", got)
	}
}

// TestRoleSummarySlowLegDegradesAloneWithinBudget proves a stuck traversal is
// cut at its own budget: the page returns within about that budget instead of
// the leg's full runtime, the legs that finished keep their evidence, and the
// summary discloses itself as incomplete rather than reading as a negative.
func TestRoleSummarySlowLegDegradesAloneWithinBudget(t *testing.T) {
	t.Parallel()

	reader := graph.FakeRepoGraphReader{
		RunFn: func(ctx context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "platform_type") {
				<-ctx.Done() // a traversal that never answers on its own
				return nil, ctx.Err()
			}
			return []map[string]any{{"repo_id": "repository:svc", "workload_count": int64(3)}}, nil
		},
	}
	store := &presenceContentStore{types: map[string][]string{"repository:iac": {"TerraformResource"}}}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	started := time.Now()
	summary := loadRepositoryRoleSummaryWithBudget(
		context.Background(), logger, reader, store, querycontract.RepositoryAccessFilter{}, roleSummaryRepos(), 100*time.Millisecond,
	)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("role summary took %v, want it bounded near the 100ms leg budget", elapsed)
	}
	if !summary.incomplete {
		t.Error("summary.incomplete = false, want true after the platform leg timed out")
	}
	if got := summary.workloadCounts["repository:svc"]; got != 3 {
		t.Errorf("workload count = %d, want the finished workload leg kept (3)", got)
	}
	if got := summary.entityTypes["repository:iac"]; len(got) != 1 {
		t.Errorf("entity types = %v, want the finished infra leg kept", got)
	}
	if len(summary.platforms) != 0 {
		t.Errorf("platforms = %v, want none from the timed-out leg", summary.platforms)
	}
	out := logs.String()
	for _, want := range []string{
		`"stage":"role_summary_platforms"`,
		`"failure_class":"timeout"`,
		`"stage":"role_summary_workloads"`,
		`"stage":"role_summary_infra"`,
		`"stage":"role_summary"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logs missing %s:\n%s", want, out)
		}
	}
}

// TestRoleSummaryFailedWorkloadLegDoesNotSkipPlatforms proves the legs are
// independent: a failed workload-count read no longer skips the platform
// read, so one broken leg costs only its own evidence.
func TestRoleSummaryFailedWorkloadLegDoesNotSkipPlatforms(t *testing.T) {
	t.Parallel()

	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "workload_count") {
				return nil, errors.New("graph down")
			}
			return []map[string]any{{"repo_id": "repository:svc", "platform_type": "ecs"}}, nil
		},
	}
	summary := loadRepositoryRoleSummaryWithBudget(
		context.Background(), nil, reader, &presenceContentStore{}, querycontract.RepositoryAccessFilter{}, roleSummaryRepos(), time.Second,
	)
	if !summary.incomplete {
		t.Error("summary.incomplete = false, want true after the workload leg failed")
	}
	if got := summary.platforms["repository:svc"]; len(got) != 1 || got[0] != "ecs" {
		t.Errorf("platforms = %v, want the independent platform leg kept", got)
	}
}
