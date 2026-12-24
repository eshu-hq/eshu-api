// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// deltaUnionBaseQuery is the one definition of the #7797 base rule, batched
// over (scope, union-base commit) pairs: for each pair, the newest projected
// full generation at that commit, non-delta, activated (activated_at set, the
// established projected predicate), of a terminal-or-active status. Active
// and completed generations sort before superseded ones: retention only ever
// prunes superseded generations, so an active or completed base is intact by
// construction, while a superseded base needs the retention-event probe
// below. Same-commit generations observe the same tree, so intactness
// outranks recency. A pair with no such generation returns no row. The
// projector and the successor guard bind one pair; a reader binds every
// delta-active scope it reached. Each pair runs the per-scope plan it ran
// before #10003 batched it: a bitmap scan on the scope_id prefix
// (scope_generations_scope_generation_idx on PostgreSQL 18.6) with the other
// predicates as a filter, under a nested loop over the pairs. It carries no
// dedicated index dependency. Performance Evidence:
// (#10003).
const deltaUnionBaseQuery = `
SELECT target.scope_id, base.generation_id, base.status
FROM unnest($1::text[], $2::text[]) AS target(scope_id, union_base_commit_sha)
CROSS JOIN LATERAL (
    SELECT generation_id, status
    FROM scope_generations
    WHERE scope_id = target.scope_id
      AND is_delta = false
      AND activated_at IS NOT NULL
      AND status IN ('active', 'completed', 'superseded')
      AND source_commit_sha = target.union_base_commit_sha
    ORDER BY (status IN ('active', 'completed')) DESC, ingested_at DESC, generation_id DESC
    LIMIT 1
) AS base
`

// deltaUnionBasePrunedQuery probes whether retention ever pruned each
// superseded base generation, by the same hashed identities the retention
// events carry (retentionHashID, computed in Go). It returns the scope hash
// of every pruned pair and is served by
// generation_retention_events_generation_idx. A probe failure is a refusal
// (#8181): the probe cannot confirm a superseded base survived retention
// intact, and overlaying the surviving rows would project a complete-looking
// tree from a possibly half-pruned base. The read fails closed with the
// existing refused outcome, which routes through the reindex watermark path
// so the next selection forces the full re-parse that restores the base. The
// empty-base check in listFactsUnion still catches a fully pruned base when
// the probe is down.
const deltaUnionBasePrunedQuery = `
SELECT target.scope_id_hash
FROM unnest($1::text[], $2::text[]) AS target(scope_id_hash, generation_id_hash)
WHERE EXISTS (
    SELECT 1
    FROM generation_retention_events AS event
    WHERE event.scope_id_hash = target.scope_id_hash
      AND event.generation_id_hash = target.generation_id_hash
)
`

// deltaUnionBaseRow is one base lookup row: the trimmed generation id and its
// status.
type deltaUnionBaseRow struct {
	id     string
	status string
}

func readDeltaUnionBasesWithQueryer(ctx context.Context, queryer db.Queryer, scopeIDs, commitSHAs []string) (map[string]deltaUnionBaseRow, error) {
	rows, err := queryer.QueryContext(ctx, deltaUnionBaseQuery, scopeIDs, commitSHAs)
	if err != nil {
		return nil, fmt.Errorf("resolve delta union base: %w", err)
	}
	defer func() { _ = rows.Close() }()
	bases := make(map[string]deltaUnionBaseRow, len(scopeIDs))
	for rows.Next() {
		var scopeID, baseID, status string
		if scanErr := rows.Scan(&scopeID, &baseID, &status); scanErr != nil {
			return nil, fmt.Errorf("resolve delta union base scan: %w", scanErr)
		}
		bases[scopeID] = deltaUnionBaseRow{id: strings.TrimSpace(baseID), status: status}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("resolve delta union base: %w", err)
	}
	return bases, nil
}

func readDeltaUnionBasesPrunedWithQueryer(
	ctx context.Context,
	queryer db.Queryer,
	scopeHashes, generationHashes []string,
	scopeByHash map[string]string,
) (map[string]bool, error) {
	rows, err := queryer.QueryContext(ctx, deltaUnionBasePrunedQuery, scopeHashes, generationHashes)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	pruned := make(map[string]bool, len(scopeHashes))
	for rows.Next() {
		var scopeHash string
		if err := rows.Scan(&scopeHash); err != nil {
			return nil, err
		}
		if scopeID, ok := scopeByHash[scopeHash]; ok {
			pruned[scopeID] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return pruned, nil
}

const (
	deltaReadReasonNoBaseline      = "no_baseline"
	deltaReadReasonBaseMissing     = "base_missing"
	deltaReadReasonBasePruned      = "base_pruned"
	deltaReadReasonBaseProbeFailed = "base_prune_probe_failed"
	deltaReadReasonScopeMismatch   = "scope_mismatch"
	deltaReadReasonBaseEmpty       = "base_empty"
	deltaReadRepositoryFactQuery   = `SELECT fact_kind, payload FROM fact_records WHERE scope_id = $1 AND generation_id = $2 AND domain_family = 'code' AND fact_kind IN ('repository', 'repositoryFact')`
	deltaReadBaseHasFactsQuery     = `SELECT EXISTS (SELECT 1 FROM fact_records WHERE scope_id = $1 AND generation_id = $2)`
)

// deltaReadBaseResolution captures the single-scope #7797/#8780 base full
// resolution outcome for read surfaces (search documents and changed-since).
type deltaReadBaseResolution struct {
	baseGenerationID string
	baseCommit       string
	reason           string
	touchedPaths     []string
	resolved         bool
}

// resolveDeltaBaseForRead loads one delta generation's baseline/union-base
// commits from scope_generations and resolves its non-pruned base full
// generation plus touched/deleted paths from the delta repository fact.
func resolveDeltaBaseForRead(
	ctx context.Context,
	queryer db.Queryer,
	scopeID, generationID string,
	requireNonEmptyBase bool,
) (deltaReadBaseResolution, error) {
	rows, err := queryer.QueryContext(ctx, deltaUnionTargetQuery, scopeID, generationID)
	if err != nil {
		return deltaReadBaseResolution{}, fmt.Errorf("resolve delta union target: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var isDelta bool
	var baseline, unionBase string
	if rows.Next() {
		if scanErr := rows.Scan(&isDelta, &baseline, &unionBase); scanErr != nil {
			return deltaReadBaseResolution{}, fmt.Errorf("resolve delta union target scan: %w", scanErr)
		}
	}
	if err := rows.Err(); err != nil {
		return deltaReadBaseResolution{}, fmt.Errorf("resolve delta union target: %w", err)
	}
	if !isDelta {
		return deltaReadBaseResolution{}, nil
	}
	return resolveDeltaBaseFromCommits(ctx, queryer, scopeID, generationID, deltaUnionCommitsFor(baseline, unionBase), requireNonEmptyBase)
}

// resolveDeltaBaseFromCommits resolves one delta generation's base full
// generation using the #7797/#8780 base rule, retention-prune probe, delta
// repository fact scope check, and optional non-empty base check.
func resolveDeltaBaseFromCommits(
	ctx context.Context,
	queryer db.Queryer,
	scopeID, generationID string,
	commits deltaUnionCommits,
	requireNonEmptyBase bool,
) (deltaReadBaseResolution, error) {
	if commits.Baseline == "" {
		return deltaReadBaseResolution{reason: deltaReadReasonNoBaseline}, nil
	}
	bases, err := readDeltaUnionBasesWithQueryer(ctx, queryer, []string{scopeID}, []string{commits.UnionBase})
	if err != nil {
		return deltaReadBaseResolution{}, err
	}
	base := bases[scopeID]
	if base.id == "" {
		return deltaReadBaseResolution{baseCommit: commits.UnionBase, reason: deltaReadReasonBaseMissing}, nil
	}
	if base.status == "superseded" {
		scopeHash := retentionHashID("scope", scopeID)
		pruned, probeErr := readDeltaUnionBasesPrunedWithQueryer(
			ctx, queryer, []string{scopeHash}, []string{retentionHashID("generation", base.id)}, map[string]string{scopeHash: scopeID},
		)
		if probeErr != nil {
			return deltaReadBaseResolution{baseGenerationID: base.id, baseCommit: commits.UnionBase, reason: deltaReadReasonBaseProbeFailed}, nil
		}
		if pruned[scopeID] {
			return deltaReadBaseResolution{baseGenerationID: base.id, baseCommit: commits.UnionBase, reason: deltaReadReasonBasePruned}, nil
		}
	}
	deltaScope, err := readDeltaRepositoryScopeForRead(ctx, queryer, scopeID, generationID)
	if err != nil {
		return deltaReadBaseResolution{}, err
	}
	if !deltaScope.IsDelta {
		return deltaReadBaseResolution{baseGenerationID: base.id, baseCommit: commits.UnionBase, reason: deltaReadReasonScopeMismatch}, nil
	}
	if requireNonEmptyBase {
		hasFacts, err := deltaBaseHasFactsForRead(ctx, queryer, scopeID, base.id)
		if err != nil {
			return deltaReadBaseResolution{}, err
		}
		if !hasFacts {
			return deltaReadBaseResolution{baseGenerationID: base.id, baseCommit: commits.UnionBase, reason: deltaReadReasonBaseEmpty}, nil
		}
	}
	return deltaReadBaseResolution{
		baseGenerationID: base.id,
		baseCommit:       commits.UnionBase,
		touchedPaths:     deltaScopeTouchedPaths(deltaScope),
		resolved:         true,
	}, nil
}

func readDeltaRepositoryScopeForRead(ctx context.Context, queryer db.Queryer, scopeID, generationID string) (factmeta.DeltaScope, error) {
	rows, err := queryer.QueryContext(ctx, deltaReadRepositoryFactQuery, scopeID, generationID)
	if err != nil {
		return factmeta.DeltaScope{}, fmt.Errorf("read delta repository fact: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var envelopes []factmeta.Envelope
	for rows.Next() {
		var kind string
		var rawPayload []byte
		if err := rows.Scan(&kind, &rawPayload); err != nil {
			return factmeta.DeltaScope{}, fmt.Errorf("scan delta repository fact: %w", err)
		}
		var payload map[string]any
		if len(rawPayload) > 0 {
			if err := json.Unmarshal(rawPayload, &payload); err != nil {
				return factmeta.DeltaScope{}, fmt.Errorf("decode delta repository fact payload: %w", err)
			}
		}
		envelopes = append(envelopes, factmeta.Envelope{FactKind: kind, Payload: payload})
	}
	if err := rows.Err(); err != nil {
		return factmeta.DeltaScope{}, fmt.Errorf("iterate delta repository fact: %w", err)
	}
	return factmeta.ParseDeltaScope(envelopes), nil
}

func deltaBaseHasFactsForRead(ctx context.Context, queryer db.Queryer, scopeID, baseGenerationID string) (bool, error) {
	rows, err := queryer.QueryContext(ctx, deltaReadBaseHasFactsQuery, scopeID, baseGenerationID)
	if err != nil {
		return false, fmt.Errorf("check delta base facts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var exists bool
	if rows.Next() {
		if err := rows.Scan(&exists); err != nil {
			return false, fmt.Errorf("scan delta base facts: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate delta base facts: %w", err)
	}
	return exists, nil
}

func deltaScopeTouchedPaths(scope factmeta.DeltaScope) []string {
	touched := make([]string, 0, len(scope.Changed)+len(scope.Deleted))
	prefix := ""
	if scope.RepoPath != "" {
		prefix = scope.RepoPath + "/"
	}
	for _, group := range [][]string{scope.Changed, scope.Deleted} {
		for _, p := range group {
			if p == "" {
				continue
			}
			touched = append(touched, p)
			if prefix != "" {
				if rel, ok := strings.CutPrefix(p, prefix); ok && rel != "" {
					touched = append(touched, rel)
				}
			}
		}
	}
	slices.Sort(touched)
	return slices.Compact(touched)
}

// deltaNormalizedPathPrefixSQL and deltaNormalizedPathSuffixSQL wrap a raw
// SQL text expression to clean stored repository/document paths consistently
// with Go's path.Clean: trimming whitespace, collapsing repeated slashes,
// stripping internal "/." segments, and removing repeated leading "./" prefixes.
const (
	deltaNormalizedPathPrefixSQL = `COALESCE(NULLIF(regexp_replace(regexp_replace(regexp_replace(TRIM(`
	deltaNormalizedPathSuffixSQL = `), '/+', '/', 'g'), '/\.(?=/|$)', '', 'g'), '^(?:\./)+', ''), ''), '')`
)
