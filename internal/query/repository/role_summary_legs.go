// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	log "github.com/eshu-hq/eshu-api/pkg/log"
)

// repositoryRoleSummaryLegBudget bounds each role-summary read: the workload
// count traversal, the platform traversal, and the infra-family content read.
// The legs run concurrently, so the whole summary costs at most one budget
// beyond the primary page read. A leg that overruns degrades the page to
// repository_role_summary_incomplete instead of holding the response for the
// leg's full runtime (eshu-hq/eshu-api#930 saw 13-30s for 323 repositories).
const repositoryRoleSummaryLegBudget = 3 * time.Second

// Stage names for the per-leg timers. The aggregate role_summary stage stays,
// so an existing dashboard keeps reading the whole summary; the leg stages
// name which read an operator should look at when it runs long.
const (
	roleSummaryStage          = "role_summary"
	roleSummaryWorkloadsStage = "role_summary_workloads"
	roleSummaryPlatformsStage = "role_summary_platforms"
	roleSummaryInfraStage     = "role_summary_infra"
)

// loadRepositoryRoleSummary reads the role signals for the page's repository
// ids: workload counts and platforms from the graph, infrastructure entity
// types from the content store. Each read degrades to incomplete instead of
// failing the page, which stays an otherwise-complete answer.
func loadRepositoryRoleSummary(
	ctx context.Context,
	logger *slog.Logger,
	graph querycontract.GraphQuery,
	content querycontract.ContentStore,
	access querycontract.RepositoryAccessFilter,
	repos []map[string]any,
) repositoryRoleSummary {
	return loadRepositoryRoleSummaryWithBudget(ctx, logger, graph, content, access, repos, repositoryRoleSummaryLegBudget)
}

// roleSummaryLegResult is what one leg read, kept local to the leg's goroutine
// until every leg has finished, so the legs never write the shared summary
// concurrently.
type roleSummaryLegResult struct {
	workloadCounts map[string]int
	platforms      map[string][]string
	entityTypes    map[string][]string
	incomplete     bool
	err            error
}

// loadRepositoryRoleSummaryWithBudget runs the three role-summary reads
// concurrently, each under its own budget and its own stage timer. A leg that
// fails, overruns its budget, or has no source marks the summary incomplete
// and leaves only its own evidence empty; the other legs keep theirs.
func loadRepositoryRoleSummaryWithBudget(
	ctx context.Context,
	logger *slog.Logger,
	graph querycontract.GraphQuery,
	content querycontract.ContentStore,
	access querycontract.RepositoryAccessFilter,
	repos []map[string]any,
	budget time.Duration,
) repositoryRoleSummary {
	summary := repositoryRoleSummary{
		workloadCounts: map[string]int{},
		platforms:      map[string][]string{},
		entityTypes:    map[string][]string{},
	}
	ids := make([]string, 0, len(repos))
	for _, repo := range repos {
		if id := querycontract.StringVal(repo, "id"); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return summary
	}
	timer := startRepositoryQueryStage(ctx, logger, "repository_list", "", roleSummaryStage)

	store, infraStoreAvailable := content.(RepositoryEntityTypePresenceStore)
	var workloads, platforms, infra roleSummaryLegResult
	var wg sync.WaitGroup
	if graph == nil {
		summary.incomplete = true
	} else {
		wg.Add(2)
		go func() {
			defer wg.Done()
			workloads = runRoleSummaryLeg(ctx, logger, roleSummaryWorkloadsStage, budget, len(ids), func(legCtx context.Context) (roleSummaryLegResult, int) {
				return queryRepositoryRoleWorkloadCounts(legCtx, graph, access, ids)
			})
		}()
		go func() {
			defer wg.Done()
			platforms = runRoleSummaryLeg(ctx, logger, roleSummaryPlatformsStage, budget, len(ids), func(legCtx context.Context) (roleSummaryLegResult, int) {
				return queryRepositoryRolePlatforms(legCtx, graph, access, ids)
			})
		}()
	}
	if infraStoreAvailable {
		wg.Add(1)
		go func() {
			defer wg.Done()
			infra = runRoleSummaryLeg(ctx, logger, roleSummaryInfraStage, budget, len(ids), func(legCtx context.Context) (roleSummaryLegResult, int) {
				types, err := store.RepositoryEntityTypePresence(legCtx, ids, InfrastructureEntityTypes)
				return roleSummaryLegResult{entityTypes: types, err: err}, len(types)
			})
		}()
	} else {
		summary.incomplete = true
	}
	wg.Wait()

	if workloads.workloadCounts != nil {
		summary.workloadCounts = workloads.workloadCounts
	}
	if platforms.platforms != nil {
		summary.platforms = platforms.platforms
	}
	if infra.entityTypes != nil {
		summary.entityTypes = infra.entityTypes
	}
	for _, leg := range []roleSummaryLegResult{workloads, platforms, infra} {
		if leg.err != nil || leg.incomplete {
			summary.incomplete = true
		}
	}
	timer.Done(ctx,
		slog.Int("repo_count", len(ids)),
		slog.Bool("graph_available", graph != nil),
		slog.Bool("graph_error", workloads.err != nil || platforms.err != nil),
		slog.Bool("infra_store_available", infraStoreAvailable),
		slog.Bool("infra_error", infra.err != nil),
		slog.Bool("incomplete", summary.incomplete),
		slog.Duration("leg_budget", budget),
	)
	return summary
}

// runRoleSummaryLeg runs one read under its own budget and stage timer and
// logs how it ended. A failed or overrun leg is logged at Warn with a bounded
// failure_class (timeout, canceled, error) so the cause is visible without
// reading the response: the page itself only carries the single
// repository_role_summary_incomplete reason.
func runRoleSummaryLeg(
	ctx context.Context,
	logger *slog.Logger,
	stage string,
	budget time.Duration,
	repoCount int,
	read func(context.Context) (roleSummaryLegResult, int),
) roleSummaryLegResult {
	legCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	timer := startRepositoryQueryStage(ctx, logger, "repository_list", "", stage)
	result, rows := read(legCtx)
	attrs := []slog.Attr{
		slog.Int("repo_count", repoCount),
		slog.Int("row_count", rows),
		slog.Bool("error", result.err != nil),
		slog.Bool("incomplete", result.incomplete),
	}
	if result.err != nil {
		class := roleSummaryFailureClass(ctx, legCtx, result.err)
		attrs = append(attrs, telemetry.FailureClassAttr(class))
		if logger != nil {
			logger.WarnContext(ctx, "repository list role summary read degraded; page marked incomplete",
				telemetry.EventAttr("repository_query.role_summary_degraded"),
				log.Operation("repository_list"),
				slog.String("stage", stage),
				telemetry.FailureClassAttr(class),
				slog.Duration("leg_budget", budget),
				slog.String("error", result.err.Error()),
			)
		}
	}
	timer.Done(ctx, attrs...)
	return result
}

// roleSummaryFailureClass names why a leg ended: timeout when its own budget
// expired, canceled when the request was canceled, error for anything else.
func roleSummaryFailureClass(parent, leg context.Context, err error) string {
	switch {
	case parent.Err() != nil:
		return "canceled"
	case errors.Is(leg.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "error"
	}
}

// queryRepositoryRoleWorkloadCounts reads each page repository's defined
// workload count, anchored on the page's Repository ids.
func queryRepositoryRoleWorkloadCounts(
	ctx context.Context,
	graph querycontract.GraphQuery,
	access querycontract.RepositoryAccessFilter,
	ids []string,
) (roleSummaryLegResult, int) {
	rows, err := graph.Run(ctx, repositoryRoleWorkloadCountCypher(access), access.GraphParams(map[string]any{"repo_ids": ids}))
	if err != nil {
		return roleSummaryLegResult{err: fmt.Errorf("repository role workload counts: %w", err)}, 0
	}
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		if id := querycontract.StringVal(row, "repo_id"); id != "" {
			counts[id] = querycontract.IntVal(row, "workload_count")
		}
	}
	return roleSummaryLegResult{workloadCounts: counts}, len(rows)
}

// queryRepositoryRolePlatforms reads the distinct runtime platform types of
// each page repository, bounded by repositoryRolePlatformsPerRepo per
// repository. A read past the bound is truncated and marks the leg
// incomplete.
func queryRepositoryRolePlatforms(
	ctx context.Context,
	graph querycontract.GraphQuery,
	access querycontract.RepositoryAccessFilter,
	ids []string,
) (roleSummaryLegResult, int) {
	limit := len(ids) * repositoryRolePlatformsPerRepo
	rows, err := graph.Run(ctx, repositoryRolePlatformCypher(access), access.GraphParams(map[string]any{"repo_ids": ids, "limit": limit + 1}))
	if err != nil {
		return roleSummaryLegResult{err: fmt.Errorf("repository role platforms: %w", err)}, 0
	}
	result := roleSummaryLegResult{platforms: map[string][]string{}}
	if len(rows) > limit {
		rows, result.incomplete = rows[:limit], true
	}
	for _, row := range rows {
		id, platform := querycontract.StringVal(row, "repo_id"), querycontract.StringVal(row, "platform_type")
		if id != "" && platform != "" {
			result.platforms[id] = append(result.platforms[id], platform)
		}
	}
	return result, len(rows)
}
