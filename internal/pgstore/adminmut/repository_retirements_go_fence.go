// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/gofence"
)

// GoEvidenceFencer retracts active go-reachability generations and reopens
// their supply-chain impact holders in one transaction (#10055, #11357).
// gofence.Store implements this interface via FenceStaleGoEvidence.
type GoEvidenceFencer interface {
	FenceStaleGoEvidence(
		ctx context.Context,
		fences []gofence.StaleEvidenceFence,
		observedAt time.Time,
	) (gofence.StaleEvidenceFenceResult, error)
}

const goReachabilityScopePrefix = gofence.GoReachabilityScopePrefix

// Fragments shared by every statement that resolves a repository's scope set,
// so the fence, capture, and preview cannot disagree on it.
const (
	retirementScopesOfReposSQL = `(s.partition_key = ANY($1) OR s.scope_id = ANY(ARRAY(
			SELECT '` + goReachabilityScopePrefix + `' || derived.repo_id FROM unnest($1::text[]) AS derived(repo_id))))`
	retirementScopesOfRepoSQL = `(s.partition_key = $1 OR s.scope_id = '` + goReachabilityScopePrefix + `' || $1::text)`
	retirementScopeRepoIDSQL  = `CASE WHEN starts_with(s.scope_id, '` + goReachabilityScopePrefix + `')
			THEN substr(s.scope_id, length('` + goReachabilityScopePrefix + `') + 1)
			ELSE s.partition_key END`
)

func canonicalGoScopeIDs(scopeIDs []string) []string {
	var goScopes []string
	for _, scopeID := range scopeIDs {
		if _, ok := gofence.ParseGoReachabilityScopeID(scopeID); ok {
			goScopes = append(goScopes, scopeID)
		}
	}
	return goScopes
}

func listActiveGoEvidenceFences(
	ctx context.Context,
	queryer db.Queryer,
	scopeIDs []string,
) ([]gofence.StaleEvidenceFence, error) {
	goScopes := canonicalGoScopeIDs(scopeIDs)
	if len(goScopes) == 0 {
		return nil, nil
	}
	rows, err := queryer.QueryContext(ctx, fenceActiveGoScopesForReposQuery, goScopes)
	if err != nil {
		return nil, fmt.Errorf("retirement fence read active go scopes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var fences []gofence.StaleEvidenceFence
	for rows.Next() {
		var scopeID, generationID string
		if err := rows.Scan(&scopeID, &generationID); err != nil {
			return nil, fmt.Errorf("retirement fence scan active go scope: %w", err)
		}
		fences = append(fences, gofence.StaleEvidenceFence{
			ScopeID:      scopeID,
			GenerationID: generationID,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("retirement fence iterate active go scopes: %w", err)
	}
	return fences, nil
}

func hasActiveGoEvidenceScopes(ctx context.Context, queryer db.Queryer, scopeIDs []string) (bool, error) {
	goScopes := canonicalGoScopeIDs(scopeIDs)
	if len(goScopes) == 0 {
		return false, nil
	}
	rows, err := queryer.QueryContext(ctx, fenceHasActiveGoScopesQuery, goScopes)
	if err != nil {
		return false, fmt.Errorf("retirement fence check active go scopes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var exists bool
	if rows.Next() {
		if err := rows.Scan(&exists); err != nil {
			return false, fmt.Errorf("retirement fence scan active go scopes: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("retirement fence iterate active go scopes check: %w", err)
	}
	return exists, nil
}

func (f RetirementFencer) fenceGoEvidenceBeforeAttempt(
	ctx context.Context,
	opts FenceOptions,
	repoIDs []string,
	scopeIDs []string,
) (gofence.StaleEvidenceFenceResult, bool, error) {
	fences, err := listActiveGoEvidenceFences(ctx, f.queryer, scopeIDs)
	if err != nil {
		return gofence.StaleEvidenceFenceResult{}, false, err
	}
	if len(fences) == 0 {
		return gofence.StaleEvidenceFenceResult{}, false, nil
	}
	if f.GoEvidenceFencer == nil {
		opts.Logger.WarnContext(ctx, "repository retirement skipping go evidence fence: fencer not wired",
			slog.Any("repo_ids", repoIDs),
			slog.Int("active_go_scopes", len(fences)),
		)
		return gofence.StaleEvidenceFenceResult{}, false, nil
	}
	result, err := f.GoEvidenceFencer.FenceStaleGoEvidence(ctx, fences, opts.Now().UTC())
	if err != nil {
		if isFenceRetryableLockError(err) {
			return result, true, nil
		}
		return result, false, fmt.Errorf("retirement fence go evidence: %w", err)
	}
	opts.Logger.InfoContext(ctx, "repository retirement fenced go evidence",
		slog.String("outcome", "fenced"),
		slog.Any("repo_ids", repoIDs),
		slog.Int("go_evidence_fenced", result.Fenced),
		slog.Int("go_holders_reopened", result.HoldersReopened),
	)
	return result, false, nil
}
