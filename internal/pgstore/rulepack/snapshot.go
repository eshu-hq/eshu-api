// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	queryrulepack "github.com/eshu-hq/eshu-api/internal/query/rulepack"
	sdkrulepack "github.com/eshu-hq/eshu-sdk/rulepack"
	"github.com/eshu-hq/eshu-sdk/rulepack/evaluator"
	"github.com/jackc/pgx/v5"
)

// deltaScopeMarkerQueryExecMode pins a custom plan on deltaScopeMarkerFactsSQL,
// whose stable_fact_key = ANY($3::text[]) residual filter otherwise risks a
// PostgreSQL generic-plan regression on repeated calls (matching
// internal/pgstore/read/delta_overlay.go).
const deltaScopeMarkerQueryExecMode = pgx.QueryExecModeCacheDescribe

const activeInputFactsSQL = `
SELECT f.fact_id, f.fact_kind, f.scope_id, f.generation_id, f.payload,
       f.observed_at, f.is_tombstone, COALESCE(f.stable_fact_key, '')
FROM fact_records AS f
INNER JOIN ingestion_scopes AS s
  ON s.scope_id = f.scope_id
 AND s.active_generation_id = f.generation_id
WHERE f.fact_kind = ANY($1)
  AND NOT f.is_tombstone
  AND ($2 = '' OR f.scope_id = $2)
  AND (NOT $3::boolean OR ((s.scope_kind = 'repository' AND s.source_key = ANY($4::text[])) OR s.scope_id = ANY($5::text[])))
ORDER BY f.observed_at ASC, f.fact_id ASC
LIMIT $6
`

const activeInputFactsPartitionedSQL = `
SELECT f.fact_id, f.fact_kind, f.scope_id, f.generation_id, f.payload,
       f.observed_at, f.is_tombstone, COALESCE(f.stable_fact_key, '')
FROM fact_records AS f
INNER JOIN ingestion_scopes AS s
  ON s.scope_id = f.scope_id
 AND s.active_generation_id = f.generation_id
WHERE f.domain_family = ANY($1)
  AND f.fact_kind = ANY($2)
  AND NOT f.is_tombstone
  AND ($3 = '' OR f.scope_id = $3)
  AND (NOT $4::boolean OR ((s.scope_kind = 'repository' AND s.source_key = ANY($5::text[])) OR s.scope_id = ANY($6::text[])))
ORDER BY f.observed_at ASC, f.fact_id ASC
LIMIT $7
`

const deltaActiveScopesSQL = `
SELECT s.scope_id, s.active_generation_id,
       COALESCE(NULLIF(TRIM(g.delta_union_base_commit_sha), ''), NULLIF(TRIM(g.delta_baseline_commit_sha), ''), '')
FROM ingestion_scopes AS s
INNER JOIN scope_generations AS g
  ON g.scope_id = s.scope_id
 AND g.generation_id = s.active_generation_id
WHERE g.is_delta = TRUE
  AND ($1 = '' OR s.scope_id = $1)
  AND (NOT $2::boolean OR ((s.scope_kind = 'repository' AND s.source_key = ANY($3::text[])) OR s.scope_id = ANY($4::text[])))
ORDER BY s.scope_id ASC
`

const deltaBaseGenerationSQL = `
SELECT g.scope_id, g.generation_id
FROM scope_generations AS g
WHERE g.scope_id = $1
  AND g.is_delta = FALSE
  AND g.activated_at IS NOT NULL
  AND g.source_commit_sha = $2
ORDER BY g.observed_at DESC, g.generation_id DESC
LIMIT 1
`

const generationFactsSQL = `
SELECT f.fact_id, f.fact_kind, f.scope_id, f.generation_id, f.payload,
       f.observed_at, f.is_tombstone, COALESCE(f.stable_fact_key, '')
FROM fact_records AS f
WHERE f.scope_id = $1
  AND f.generation_id = $2
  AND f.fact_kind = ANY($3)
  AND NOT f.is_tombstone
ORDER BY f.observed_at ASC, f.fact_id ASC
LIMIT $4
`

const generationFactsPartitionedSQL = `
SELECT f.fact_id, f.fact_kind, f.scope_id, f.generation_id, f.payload,
       f.observed_at, f.is_tombstone, COALESCE(f.stable_fact_key, '')
FROM fact_records AS f
WHERE f.domain_family = ANY($1)
  AND f.scope_id = $2
  AND f.generation_id = $3
  AND f.fact_kind = ANY($4)
  AND NOT f.is_tombstone
ORDER BY f.observed_at ASC, f.fact_id ASC
LIMIT $5
`

const deltaScopeMarkerFactsSQL = `
SELECT f.fact_id, f.fact_kind, f.scope_id, f.generation_id, f.payload,
       f.observed_at, f.is_tombstone, COALESCE(f.stable_fact_key, '')
FROM fact_records AS f
WHERE f.scope_id = $1
  AND f.generation_id = $2
  AND (f.fact_kind IN ('repository', 'repositoryFact') OR f.stable_fact_key = ANY($3::text[]))
ORDER BY f.observed_at ASC, f.fact_id ASC
`

// LoadInputFactsReadOnly reads active facts matching req.FactKinds inside a
// single READ ONLY ISOLATION LEVEL REPEATABLE READ transaction, overlaying base
// generation rows for any delta-active scopes and capping the total at
// req.MaxFacts.
func (s *Store) LoadInputFactsReadOnly(
	ctx context.Context,
	req queryrulepack.FactSnapshotRequest,
) ([]evaluator.Fact, bool, error) {
	if s == nil || s.database == nil {
		return nil, false, fmt.Errorf("rule-pack store is not configured")
	}
	if len(req.FactKinds) == 0 || req.Access.Empty() {
		return []evaluator.Fact{}, false, nil
	}
	allowedScopes, allowedRepos, scoped := scopedAccessGrants(req.Access)
	if scoped && len(allowedScopes) == 0 && len(allowedRepos) == 0 {
		return []evaluator.Fact{}, false, nil
	}
	if scoped && len(allowedRepos) == 0 && req.ScopeID != "" && !slices.Contains(allowedScopes, req.ScopeID) {
		return []evaluator.Fact{}, false, nil
	}
	maxFacts := req.MaxFacts
	if maxFacts <= 0 {
		maxFacts = queryrulepack.DefaultDiffMaxFacts
	}
	fetchLimit := maxFacts + 1

	domainFamilies := domainFamiliesForFactKinds(req.FactKinds)
	var envelopes []factmeta.Envelope
	var deltaTruncated bool
	err := runInReadOnlySnapshot(ctx, s.database, func(q db.Queryer) error {
		var (
			active []factmeta.Envelope
			err    error
		)
		if len(domainFamilies) > 0 {
			active, err = queryFactEnvelopes(ctx, q, activeInputFactsPartitionedSQL, domainFamilies, req.FactKinds, req.ScopeID, scoped, allowedRepos, allowedScopes, fetchLimit)
		} else {
			active, err = queryFactEnvelopes(ctx, q, activeInputFactsSQL, req.FactKinds, req.ScopeID, scoped, allowedRepos, allowedScopes, fetchLimit)
		}
		if err != nil {
			return fmt.Errorf("read active input facts: %w", err)
		}
		envelopes, deltaTruncated, err = overlayDeltaScopesInSnapshot(ctx, q, domainFamilies, req.FactKinds, req.ScopeID, scoped, allowedRepos, allowedScopes, maxFacts, active)
		return err
	})
	if err != nil {
		return nil, false, err
	}

	truncated := len(envelopes) > maxFacts || deltaTruncated
	if len(envelopes) > maxFacts {
		envelopes = envelopes[:maxFacts]
	}
	facts := make([]evaluator.Fact, 0, len(envelopes))
	for _, env := range envelopes {
		facts = append(facts, envelopeToEvaluatorFact(env))
	}
	return facts, truncated, nil
}

func overlayDeltaScopesInSnapshot(
	ctx context.Context,
	q db.Queryer,
	domainFamilies []string,
	factKinds []string,
	scopeID string,
	scoped bool,
	allowedRepos []string,
	allowedScopes []string,
	maxFacts int,
	active []factmeta.Envelope,
) ([]factmeta.Envelope, bool, error) {
	fetchLimit := maxFacts + 1
	deltaRows, err := q.QueryContext(ctx, deltaActiveScopesSQL, scopeID, scoped, allowedRepos, allowedScopes)
	if err != nil {
		return nil, false, fmt.Errorf("read delta active scopes: %w", err)
	}
	type deltaScope struct {
		scopeID    string
		deltaGenID string
		baseCommit string
	}
	var deltas []deltaScope
	for deltaRows.Next() {
		var d deltaScope
		if scanErr := deltaRows.Scan(&d.scopeID, &d.deltaGenID, &d.baseCommit); scanErr != nil {
			_ = deltaRows.Close()
			return nil, false, fmt.Errorf("scan delta active scope: %w", scanErr)
		}
		if d.baseCommit != "" {
			deltas = append(deltas, d)
		}
	}
	if err := deltaRows.Err(); err != nil {
		_ = deltaRows.Close()
		return nil, false, fmt.Errorf("iterate delta active scopes: %w", err)
	}
	_ = deltaRows.Close()
	if len(deltas) == 0 {
		return active, false, nil
	}

	merged := slices.Clone(active)
	seen := make(map[string]struct{}, len(merged))
	for _, env := range merged {
		seen[env.FactID] = struct{}{}
	}
	baseTruncated := false
	for _, d := range deltas {
		baseGenID, found, err := queryDeltaBaseGenID(ctx, q, d.scopeID, d.baseCommit)
		if err != nil {
			return nil, false, err
		}
		if !found {
			continue
		}
		var baseRows []factmeta.Envelope
		if len(domainFamilies) > 0 {
			baseRows, err = queryFactEnvelopes(ctx, q, generationFactsPartitionedSQL, domainFamilies, d.scopeID, baseGenID, factKinds, fetchLimit)
		} else {
			baseRows, err = queryFactEnvelopes(ctx, q, generationFactsSQL, d.scopeID, baseGenID, factKinds, fetchLimit)
		}
		if err != nil {
			return nil, false, fmt.Errorf("read delta base facts for %s: %w", d.scopeID, err)
		}
		if len(baseRows) == 0 {
			continue
		}
		if len(baseRows) > maxFacts {
			baseTruncated = true
		}
		baseKeys := collectStableFactKeys(baseRows)
		// Read only the delta-generation repository markers and rows matching
		// baseRows' stable_fact_key set so overlay stays bounded by maxFacts
		// while still honoring both 'repository' and legacy 'repositoryFact' markers.
		deltaScopeFacts, err := queryFactEnvelopes(ctx, q, deltaScopeMarkerFactsSQL, deltaScopeMarkerQueryExecMode, d.scopeID, d.deltaGenID, baseKeys)
		if err != nil {
			return nil, false, fmt.Errorf("read delta markers for %s: %w", d.scopeID, err)
		}
		parsed := factmeta.ParseDeltaScope(deltaScopeFacts)
		if !parsed.IsDelta {
			continue
		}
		for _, env := range factmeta.OverlayDeltaBase(baseRows, deltaScopeFacts, parsed) {
			if env.GenerationID != baseGenID || env.IsTombstone {
				continue
			}
			if _, dup := seen[env.FactID]; dup {
				continue
			}
			seen[env.FactID] = struct{}{}
			merged = append(merged, env)
		}
	}
	slices.SortStableFunc(merged, func(a, b factmeta.Envelope) int {
		if c := a.ObservedAt.Compare(b.ObservedAt); c != 0 {
			return c
		}
		return strings.Compare(a.FactID, b.FactID)
	})
	return merged, baseTruncated, nil
}

func collectStableFactKeys(rows []factmeta.Envelope) []string {
	seen := make(map[string]struct{}, len(rows))
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		k := strings.TrimSpace(row.StableFactKey)
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// domainFamiliesForFactKinds resolves the deduplicated sorted set of
// fact_records partition families when every requested fact kind is registered
// in internal/factmeta. Returning nil for any unknown/custom kind falls back to
// an unpruned scan so community packs with unregistered kinds never silently
// drop rows.
func domainFamiliesForFactKinds(factKinds []string) []string {
	seen := make(map[string]struct{}, len(factKinds))
	families := make([]string, 0, len(factKinds))
	for _, kind := range factKinds {
		family, err := factmeta.DomainFamilyForFactKind(kind)
		if err != nil || family == "" {
			return nil
		}
		if _, dup := seen[family]; dup {
			continue
		}
		seen[family] = struct{}{}
		families = append(families, family)
	}
	slices.Sort(families)
	return families
}

func queryDeltaBaseGenID(ctx context.Context, q db.Queryer, scopeID, baseCommit string) (string, bool, error) {
	rows, err := q.QueryContext(ctx, deltaBaseGenerationSQL, scopeID, baseCommit)
	if err != nil {
		return "", false, fmt.Errorf("resolve delta base generation for %s: %w", scopeID, err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return "", false, rows.Err()
	}
	var scannedScope, genID string
	if err := rows.Scan(&scannedScope, &genID); err != nil {
		return "", false, fmt.Errorf("scan delta base generation: %w", err)
	}
	return genID, genID != "", nil
}

func queryFactEnvelopes(ctx context.Context, q db.Queryer, query string, args ...any) ([]factmeta.Envelope, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]factmeta.Envelope, 0)
	for rows.Next() {
		var (
			env     factmeta.Envelope
			payload []byte
		)
		if err := rows.Scan(
			&env.FactID,
			&env.FactKind,
			&env.ScopeID,
			&env.GenerationID,
			&payload,
			&env.ObservedAt,
			&env.IsTombstone,
			&env.StableFactKey,
		); err != nil {
			return nil, fmt.Errorf("scan fact envelope: %w", err)
		}
		if len(payload) > 0 {
			var attrs map[string]any
			if err := json.Unmarshal(payload, &attrs); err != nil {
				return nil, fmt.Errorf("decode fact_records payload for fact_id %q: %w", env.FactID, err)
			}
			env.Payload = attrs
		}
		out = append(out, env)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func envelopeToEvaluatorFact(env factmeta.Envelope) evaluator.Fact {
	attrs := env.Payload
	if attrs == nil {
		attrs = map[string]any{}
	}
	orderKey := env.FactID
	if !env.ObservedAt.IsZero() {
		orderKey = env.ObservedAt.UTC().Format(time.RFC3339Nano) + "\x00" + env.FactID
	}
	return evaluator.Fact{
		ID:             env.FactID,
		Kind:           env.FactKind,
		ScopeID:        env.ScopeID,
		Attributes:     attrs,
		TruthLevel:     sdkrulepack.CoreTruthCeiling,
		SourceOrderKey: orderKey,
	}
}

func scopedAccessGrants(access querycontract.RepositoryAccessFilter) (scopeIDs []string, repoIDs []string, scoped bool) {
	if !access.Scoped() {
		return nil, nil, false
	}
	scopeIDs = dedupeSortedTrimmed(access.GrantedScopeIDs())
	repoIDs = dedupeSortedTrimmed(access.GrantedRepositoryIDs())
	return scopeIDs, repoIDs, true
}

func dedupeSortedTrimmed(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}

// runInReadOnlySnapshot executes fn inside a READ ONLY ISOLATION LEVEL
// REPEATABLE READ transaction via either db.ReadOnlyRepeatableReadBeginner or
// db.ReadSnapshotBeginner. It always rolls back rather than committing writes.
func runInReadOnlySnapshot(ctx context.Context, database db.Queryer, fn func(db.Queryer) error) (err error) {
	switch beginner := database.(type) {
	case db.ReadOnlyRepeatableReadBeginner:
		tx, beginErr := beginner.BeginReadOnlyRepeatableRead(ctx)
		if beginErr != nil {
			return fmt.Errorf("begin read-only repeatable-read transaction: %w", beginErr)
		}
		if tx == nil {
			return fmt.Errorf("begin read-only repeatable-read transaction: nil transaction")
		}
		defer func() {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				err = errors.Join(err, fmt.Errorf("rollback read-only transaction: %w", rbErr))
			}
		}()
		return fn(tx)
	case db.ReadSnapshotBeginner:
		tx, beginErr := beginner.BeginReadOnlySnapshot(ctx)
		if beginErr != nil {
			return fmt.Errorf("begin read-only snapshot transaction: %w", beginErr)
		}
		if tx == nil {
			return fmt.Errorf("begin read-only snapshot transaction: nil transaction")
		}
		defer func() {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				err = errors.Join(err, fmt.Errorf("rollback read-only snapshot: %w", rbErr))
			}
		}()
		return fn(tx)
	default:
		return fmt.Errorf("database does not support read-only repeatable-read transactions")
	}
}
