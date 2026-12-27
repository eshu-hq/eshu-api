// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode

import (
	"context"
	"slices"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/code"
)

func (a *Analyzer) certifyDeadCodeExactness(
	ctx context.Context,
	in deadCodeExactnessCertInput,
) (deadCodeExactnessCertification, error) {
	repoID := strings.TrimSpace(in.RepoID)
	blockerSet := make(map[string]struct{})
	addBlocker := func(blockerCode string) {
		if blockerCode = strings.TrimSpace(blockerCode); blockerCode != "" {
			blockerSet[blockerCode] = struct{}{}
		}
	}

	// Condition 1: explicit single-repository scope.
	if repoID == "" {
		addBlocker("unscoped_query")
	}

	// Condition 2: full candidate scan without truncation and zero missing-source fallback.
	if in.CandidateScanTruncated || in.DisplayTruncated {
		addBlocker("candidate_scan_truncated")
	}
	if in.PolicyStats.RootsSkippedMissingSource > 0 || in.Observations.HasMissingEntityOrSource {
		addBlocker("missing_source_fallback")
	}
	if in.CrossRepoOffset > 0 {
		addBlocker("cross_repo_offset_hides_consumers")
	}

	// Condition 3: DeadCodeScopeExactnessStore available and total_code_files > 0.
	var scope DeadCodeScopeExactness
	exactnessStore, hasExactnessStore := a.deps.Content.(DeadCodeScopeExactnessStore)
	if repoID != "" {
		if !hasExactnessStore {
			addBlocker("exactness_unavailable")
		} else {
			var err error
			scope, err = exactnessStore.DeadCodeScopeExactness(ctx, repoID, in.RequestLanguage)
			if err != nil {
				return deadCodeExactnessCertification{}, err
			}
			if !scope.Available {
				addBlocker("exactness_unavailable")
			} else if scope.TotalCodeFiles <= 0 {
				addBlocker("no_analyzed_code_files")
			}
		}
	}

	// Condition 4: every in-scope code file has language == "go".
	if reqLang := normalizeDeadCodeLanguage(in.RequestLanguage); reqLang != "" && reqLang != "go" {
		addBlocker("unexact_language:" + reqLang)
	}
	if scope.Available {
		if scope.TotalCodeFiles > 0 && len(scope.Languages) == 0 {
			addBlocker("unexact_language:unknown")
		}
		for _, lang := range scope.Languages {
			norm := normalizeDeadCodeLanguage(lang)
			if norm == "" {
				norm = "unknown"
			}
			if norm != "go" {
				addBlocker("unexact_language:" + norm)
			}
		}
	}
	for lang := range in.Observations.ObservedLanguages {
		if lang != "go" {
			addBlocker("unexact_language:" + lang)
		}
	}

	// Condition 5: 100% file-level compiler/SCIP coverage across ALL in-scope .go files,
	// backed by at least one recognized compiler/SCIP exact source.
	if scope.Available && scope.TotalCodeFiles > 0 {
		if scope.ExactCoveredFiles != scope.TotalCodeFiles || !hasValidExactResolutionSources(scope.ExactSources) {
			addBlocker("incomplete_exact_file_coverage")
		}
	}

	// Condition 6: zero scope-wide exactness blockers, zero observed entity blockers,
	// and zero unmodeled frameworks across ALL entities in the scope.
	for _, b := range scope.ScopeBlockers {
		if b = strings.TrimSpace(b); b != "" {
			addBlocker("scope_exactness_blocker:" + b)
		}
	}
	for b := range in.Observations.ObservedBlockers {
		addBlocker("scope_exactness_blocker:" + b)
	}
	for _, fw := range scope.Frameworks {
		fw = strings.ToLower(strings.TrimSpace(fw))
		if fw != "" && !codemodel.DeadCodeFrameworkModeled("go", fw) {
			addBlocker("unmodeled_framework:" + fw)
		}
	}
	for fw := range in.Observations.ObservedFrameworks {
		if fw != "" && !codemodel.DeadCodeFrameworkModeled("go", fw) {
			addBlocker("unmodeled_framework:" + fw)
		}
	}
	if unmodeled, ok := in.Analysis["frameworks_without_root_model"].(map[string][]string); ok {
		for _, frameworks := range unmodeled {
			for _, fw := range frameworks {
				if fw = strings.ToLower(strings.TrimSpace(fw)); fw != "" {
					addBlocker("unmodeled_framework:" + fw)
				}
			}
		}
	}

	// Condition 7: zero weak or permission-hidden incoming edges across full
	// unpaginated candidates, and caller grant does not hide consumer repos.
	if in.Observations.HasWeakOrHiddenIncoming || in.ExtraWeakOrHidden {
		addBlocker("weak_or_hidden_incoming_edge")
	}
	access := a.deps.GrantFilter(ctx)
	if access.Scoped() {
		addBlocker("scoped_grant_hides_consumers")
	}

	// Condition 8: complete cross-repo consumer coverage, zero pending reducer work
	// beside good watermarks, zero truncated consumer evidence, zero boundary-fallback
	// consumers, and no narrow consumer_repo_ids partial filter.
	if len(in.ConsumerRepoIDs) > 0 {
		addBlocker("partial_consumer_filter")
	}
	consumerCovAvailable, consumerCovComplete, err := a.resolveExactnessConsumerCoverage(
		ctx,
		repoID,
		hasExactnessStore,
		scope,
		access,
		in,
	)
	if err != nil {
		return deadCodeExactnessCertification{}, err
	}
	if !consumerCovAvailable || !consumerCovComplete || in.TruncatedConsumerEv || in.UsedBoundaryFallback {
		addBlocker("consumer_coverage_incomplete")
	}
	if scope.Available && scope.PendingReducerWork {
		addBlocker("pending_reducer_work")
	}

	// Condition 9: producer active generation is non-delta full generation with
	// both reducer work items succeeded and zero pending intents.
	if scope.Available && scope.TotalCodeFiles > 0 && !scope.ProducerGenerationComplete {
		addBlocker("producer_generation_incomplete_or_delta")
	}

	blockers := make([]string, 0, len(blockerSet))
	for b := range blockerSet {
		blockers = append(blockers, b)
	}
	slices.Sort(blockers)

	sources := make([]string, 0, len(scope.ExactSources))
	for _, s := range scope.ExactSources {
		if s = strings.TrimSpace(s); s != "" {
			sources = append(sources, s)
		}
	}
	slices.Sort(sources)
	sources = slices.Compact(sources)

	consumerComplete := scope.Available &&
		scope.TotalCodeFiles > 0 &&
		consumerCovAvailable &&
		consumerCovComplete &&
		!scope.PendingReducerWork &&
		!in.TruncatedConsumerEv &&
		!in.UsedBoundaryFallback &&
		len(in.ConsumerRepoIDs) == 0 &&
		!access.Scoped()

	return deadCodeExactnessCertification{
		Certified:                  len(blockers) == 0,
		ScopeRepoID:                repoID,
		ExactSources:               sources,
		CoveredFiles:               scope.ExactCoveredFiles,
		TotalFiles:                 scope.TotalCodeFiles,
		ConsumerCoverageComplete:   consumerComplete,
		ProducerGenerationComplete: scope.Available && scope.ProducerGenerationComplete,
		Blockers:                   blockers,
	}, nil
}

func (a *Analyzer) resolveExactnessConsumerCoverage(
	ctx context.Context,
	repoID string,
	hasExactnessStore bool,
	scope DeadCodeScopeExactness,
	access RepositoryAccessFilter,
	in deadCodeExactnessCertInput,
) (available bool, complete bool, err error) {
	if in.HasCrossRepoCoverage && in.CrossRepoCoverage.Checked {
		if in.CrossRepoCoverage.Unavailable {
			return false, false, nil
		}
		return true, in.CrossRepoCoverage.Complete(), nil
	}
	if repoID == "" || !hasExactnessStore || !scope.Available || scope.TotalCodeFiles <= 0 || access.Scoped() || len(in.ConsumerRepoIDs) > 0 {
		return false, false, nil
	}
	covStore, ok := a.deps.Content.(crossRepoDeadCodeCoverageStore)
	if !ok {
		return false, false, nil
	}
	cov, err := covStore.CrossRepoDeadCodeConsumerCoverage(ctx, code.CrossRepoDeadCodeCoverageRequest{
		AllRepositories: true,
	})
	if err != nil {
		return false, false, err
	}
	return true, cov.Complete(), nil
}

func hasValidExactResolutionSources(sources []string) bool {
	if len(sources) == 0 {
		return false
	}
	for _, raw := range sources {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "go_types", "scip", "scip+go_types":
		default:
			return false
		}
	}
	return true
}
