// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package suppression

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	payloadstore "github.com/eshu-hq/eshu-api/internal/pgstore/facts/payload"
	lockstore "github.com/eshu-hq/eshu-api/internal/pgstore/lock"
	"github.com/eshu-hq/eshu-api/internal/pgstore/wake"
)

const columnsPerReducerEnqueue = 8

const enqueueReducerBatchCTEPrefix = `WITH ordered_scopes AS MATERIALIZED (
    SELECT s.scope_id FROM unnest( $%d::text[] ) AS s(scope_id) ORDER BY s.scope_id COLLATE "C"
),
enqueue_scope_fence AS MATERIALIZED (
    SELECT pg_advisory_xact_lock_shared(hashtext('`

const enqueueReducerBatchPrefix = `INSERT INTO fact_work_items (
    work_item_id, scope_id, generation_id, stage, domain, status,
    conflict_domain, conflict_key,
    attempt_count, lease_owner, claim_until, visible_at, last_attempt_at,
    next_attempt_at, failure_class, failure_message, failure_details,
    payload, created_at, updated_at
)
SELECT v.*
FROM (VALUES `

const enqueueReducerBatchSuffix = `) AS v(
    work_item_id, scope_id, generation_id, stage, domain, status,
    conflict_domain, conflict_key,
    attempt_count, lease_owner, claim_until, visible_at, last_attempt_at,
    next_attempt_at, failure_class, failure_message, failure_details,
    payload, created_at, updated_at
)
WHERE (SELECT count(*) FROM enqueue_scope_fence) >= 0
ON CONFLICT (work_item_id) DO NOTHING
`

const enqueueProjectorWorkQuery = `
INSERT INTO fact_work_items (
    work_item_id,
    scope_id,
    generation_id,
    stage,
    domain,
    status,
    attempt_count,
    lease_owner,
    claim_until,
    visible_at,
    last_attempt_at,
    next_attempt_at,
    failure_class,
    failure_message,
    failure_details,
    payload,
    created_at,
    updated_at
) VALUES (
    $1, $2, $3, 'projector', $4, 'pending', 0, NULL, NULL, $5, NULL, NULL, NULL, NULL, NULL, '{}'::jsonb, $5, $5
)
ON CONFLICT (work_item_id) DO NOTHING
`

// ReducerQueue enqueues reducer intents into fact_work_items.
type ReducerQueue struct {
	database   db.ExecQueryer
	leaseOwner string
	leaseTTL   time.Duration
}

// NewReducerQueue constructs a minimal ReducerQueue for suppression reopen paths.
func NewReducerQueue(database db.ExecQueryer, leaseOwner string, leaseTTL time.Duration) ReducerQueue {
	return ReducerQueue{database: database, leaseOwner: leaseOwner, leaseTTL: leaseTTL}
}

func reducerWorkItemID(intent ReducerIntent) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf(
		"reducer:%s:%s:%s:%s",
		intent.ScopeID, intent.GenerationID, intent.Domain, intent.EntityKey,
	)))
	return "reducer_" + hex.EncodeToString(sum[:16])
}

func (q ReducerQueue) enqueueReducerBatch(ctx context.Context, batch []ReducerIntent, now time.Time) (int64, error) {
	if len(batch) == 0 {
		return 0, nil
	}
	if q.database == nil {
		return 0, errors.New("reducer queue database is required")
	}
	var args []any
	scopeIDs := make([]string, 0, len(batch))
	var values strings.Builder
	for i, intent := range batch {
		scopeIDs = append(scopeIDs, intent.ScopeID)
		payload := make(map[string]any, len(intent.Payload)+4)
		for k, v := range intent.Payload {
			payload[k] = v
		}
		payload["entity_key"] = intent.EntityKey
		payload["reason"] = intent.Reason
		payload["fact_id"] = intent.FactID
		payload["source_system"] = intent.SourceSystem
		payloadJSON, err := payloadstore.MarshalPayload(payload)
		if err != nil {
			return 0, fmt.Errorf("marshal reducer payload: %w", err)
		}
		if i > 0 {
			values.WriteString(", ")
		}
		offset := i * columnsPerReducerEnqueue
		fmt.Fprintf(
			&values,
			"($%d::text, $%d::text, $%d::text, 'reducer'::text, $%d::text, 'pending'::text, $%d::text, $%d::text, 0::integer, NULL::text, NULL::timestamptz, $%d::timestamptz, NULL::timestamptz, NULL::timestamptz, NULL::text, NULL::text, NULL::text, $%d::jsonb, $%d::timestamptz, $%d::timestamptz)",
			offset+1, offset+2, offset+3, offset+4, offset+5, offset+6, offset+7, offset+8, offset+7, offset+7,
		)
		args = append(
			args,
			reducerWorkItemID(intent),
			intent.ScopeID,
			intent.GenerationID,
			string(intent.Domain),
			string(intent.Domain),
			intent.EntityKey,
			now,
			payloadJSON,
		)
	}
	sortedScopes := lockstore.SortedUniqueScopeIDs(scopeIDs)
	scopeParamIdx := len(args) + 1
	args = append(args, sortedScopes)

	var query strings.Builder
	fmt.Fprintf(&query, enqueueReducerBatchCTEPrefix, scopeParamIdx)
	query.WriteString(enqueueReducerBatchPrefix)
	query.WriteString(values.String())
	query.WriteString(enqueueReducerBatchSuffix)

	res, err := q.database.ExecContext(ctx, query.String(), args...)
	if err != nil {
		return 0, fmt.Errorf("enqueue reducer batch (%d intents): %w", len(batch), err)
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("enqueue reducer batch (%d intents): rows affected: %w", len(batch), err)
	}
	return inserted, nil
}

// ProjectorQueue enqueues projector work items into fact_work_items.
type ProjectorQueue struct {
	database db.ExecQueryer
	Now      func() time.Time
}

func (q ProjectorQueue) now() time.Time {
	if q.Now != nil {
		return q.Now().UTC()
	}
	return time.Now().UTC()
}

// Enqueue enqueues one source_local projector work item for (scopeID, generationID).
func (q ProjectorQueue) Enqueue(ctx context.Context, scopeID, generationID string) error {
	if q.database == nil {
		return errors.New("projector queue database is required")
	}
	if scopeID == "" {
		return errors.New("projector queue scope_id is required")
	}
	if generationID == "" {
		return errors.New("projector queue generation_id is required")
	}
	res, err := q.database.ExecContext(ctx, enqueueProjectorWorkQuery,
		"projector_"+scopeID+"_"+generationID, scopeID, generationID, "source_local", q.now())
	if err != nil {
		return fmt.Errorf("enqueue projector work: %w", err)
	}
	if inserted, rowsErr := res.RowsAffected(); rowsErr == nil && inserted > 0 {
		if err := wake.NotifyProjector(ctx, q.database); err != nil {
			return fmt.Errorf("notify projector work: %w", err)
		}
	}
	return nil
}

type factUpsertStats struct {
	Rows    int
	Batches int
}

const upsertFactSingleQuery = `
INSERT INTO fact_records (
    fact_id, scope_id, generation_id, domain_family, fact_kind, stable_fact_key,
    schema_version, collector_kind, fencing_token, source_confidence,
    source_system, source_fact_key, source_uri, source_record_id,
    observed_at, is_tombstone, payload
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17::jsonb
)
ON CONFLICT (domain_family, fact_id) DO NOTHING`

func upsertStreamingFacts(
	ctx context.Context,
	database db.ExecQueryer,
	factStream <-chan factmeta.Envelope,
	scopeID string,
	generationID string,
	_ func([]factmeta.Envelope, int) error,
) (factUpsertStats, error) {
	var stats factUpsertStats
	if database == nil {
		return stats, fmt.Errorf("fact store database is required")
	}
	if factStream == nil {
		return stats, nil
	}
	for env := range factStream {
		if env.ScopeID != scopeID {
			return stats, fmt.Errorf("fact %q scope_id %q does not match scope %q", env.FactID, env.ScopeID, scopeID)
		}
		if env.GenerationID != generationID {
			return stats, fmt.Errorf("fact %q generation_id %q does not match generation %q", env.FactID, env.GenerationID, generationID)
		}
		family, err := factmeta.DomainFamilyForFactKind(env.FactKind)
		if err != nil {
			return stats, fmt.Errorf("domain family for %q: %w", env.FactKind, err)
		}
		payloadJSON, err := payloadstore.MarshalPayload(env.Payload)
		if err != nil {
			return stats, fmt.Errorf("marshal fact payload: %w", err)
		}
		if _, err := database.ExecContext(ctx, upsertFactSingleQuery,
			env.FactID, env.ScopeID, env.GenerationID, family, env.FactKind, env.StableFactKey,
			env.SchemaVersion, env.CollectorKind, env.FencingToken, env.SourceConfidence,
			env.SourceRef.SourceSystem, env.SourceRef.FactKey, env.SourceRef.SourceURI, env.SourceRef.SourceRecordID,
			env.ObservedAt.UTC(), env.IsTombstone, payloadJSON,
		); err != nil {
			return stats, fmt.Errorf("upsert fact %q: %w", env.FactID, err)
		}
		stats.Rows++
	}
	if stats.Rows > 0 {
		stats.Batches = 1
	}
	return stats, nil
}
