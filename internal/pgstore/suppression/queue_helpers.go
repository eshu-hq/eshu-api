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
    SELECT pg_advisory_xact_lock_shared(hashtext('` + lockstore.ReducerWorkItemScopeFenceLockNamespace + `'), hashtext(ordered_scopes.scope_id))
    FROM ordered_scopes
)
`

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

// upsertFactSingleQuery is verbatim from
// eshu@495ec00022:go/internal/storage/postgres/facts_streaming.go:216-260:
// the #11203 owner guard pins scope_id and generation_id equality and excludes
// timestamps from IS DISTINCT FROM to avoid no-op write churn on replay.
// vulnerability_suppression_store.go hashes generationID + "\x00" + stableFactKey
// into fact_id, so suppression facts are strictly generation-scoped and never
// reuse fact_id across generations.
const upsertFactSingleQuery = `
INSERT INTO fact_records (
    fact_id, scope_id, generation_id, fact_kind, stable_fact_key,
    schema_version, collector_kind, fencing_token, source_confidence,
    source_system, source_fact_key, source_uri, source_record_id,
    observed_at, ingested_at, is_tombstone, payload, domain_family
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17::jsonb, $18
)
ON CONFLICT (domain_family, fact_id) DO UPDATE SET
    fact_kind = EXCLUDED.fact_kind,
    stable_fact_key = EXCLUDED.stable_fact_key,
    schema_version = EXCLUDED.schema_version,
    collector_kind = EXCLUDED.collector_kind,
    fencing_token = EXCLUDED.fencing_token,
    source_confidence = EXCLUDED.source_confidence,
    source_system = EXCLUDED.source_system,
    source_fact_key = EXCLUDED.source_fact_key,
    source_uri = EXCLUDED.source_uri,
    source_record_id = EXCLUDED.source_record_id,
    observed_at = EXCLUDED.observed_at,
    ingested_at = EXCLUDED.ingested_at,
    is_tombstone = EXCLUDED.is_tombstone,
    payload = EXCLUDED.payload
WHERE fact_records.fencing_token <= EXCLUDED.fencing_token
  AND fact_records.scope_id = EXCLUDED.scope_id
  AND fact_records.generation_id = EXCLUDED.generation_id
  AND (
    fact_records.fact_kind IS DISTINCT FROM EXCLUDED.fact_kind
    OR fact_records.stable_fact_key IS DISTINCT FROM EXCLUDED.stable_fact_key
    OR fact_records.schema_version IS DISTINCT FROM EXCLUDED.schema_version
    OR fact_records.collector_kind IS DISTINCT FROM EXCLUDED.collector_kind
    OR fact_records.fencing_token IS DISTINCT FROM EXCLUDED.fencing_token
    OR fact_records.source_confidence IS DISTINCT FROM EXCLUDED.source_confidence
    OR fact_records.source_system IS DISTINCT FROM EXCLUDED.source_system
    OR fact_records.source_fact_key IS DISTINCT FROM EXCLUDED.source_fact_key
    OR fact_records.source_uri IS DISTINCT FROM EXCLUDED.source_uri
    OR fact_records.source_record_id IS DISTINCT FROM EXCLUDED.source_record_id
    OR fact_records.is_tombstone IS DISTINCT FROM EXCLUDED.is_tombstone
    OR fact_records.payload IS DISTINCT FROM EXCLUDED.payload
  )
RETURNING fact_id`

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
		observedAt := env.ObservedAt.UTC()
		if observedAt.IsZero() {
			return stats, fmt.Errorf("fact %q observed_at must not be zero", env.FactID)
		}
		if env.SourceConfidence != "" {
			if err := factmeta.ValidateSourceConfidence(env.SourceConfidence); err != nil {
				return stats, fmt.Errorf("fact %q source_confidence: %w", env.FactID, err)
			}
		}
		family, err := factmeta.DomainFamilyForFactKind(env.FactKind)
		if err != nil {
			return stats, fmt.Errorf("domain family for %q: %w", env.FactKind, err)
		}
		payloadJSON, err := payloadstore.MarshalPayload(env.Payload)
		if err != nil {
			return stats, fmt.Errorf("marshal fact payload: %w", err)
		}
		schemaVersion := payloadstore.EmptyToDefault(env.SchemaVersion, "0.0.0")
		collectorKind := payloadstore.EmptyToDefault(env.CollectorKind, payloadstore.EmptyToDefault(env.SourceRef.SourceSystem, "unknown"))
		sourceConfidence := payloadstore.EmptyToDefault(env.SourceConfidence, "unknown")
		sourceURI := payloadstore.EmptyToNil(env.SourceRef.SourceURI)
		sourceRecordID := payloadstore.EmptyToNil(env.SourceRef.SourceRecordID)
		rows, err := database.QueryContext(ctx, upsertFactSingleQuery,
			env.FactID, env.ScopeID, env.GenerationID, env.FactKind, env.StableFactKey,
			schemaVersion, collectorKind, env.FencingToken, sourceConfidence,
			env.SourceRef.SourceSystem, env.SourceRef.FactKey, sourceURI, sourceRecordID,
			// Verbatim bind from eshu@495ec00022:go/internal/storage/postgres/facts_streaming.go:199-200
			// (binds observedAt to both observed_at and ingested_at); writeVulnerabilitySuppressionFacts
			// passes the transaction's ingestedAt timestamp as env.ObservedAt.
			observedAt, observedAt, env.IsTombstone, payloadJSON, family,
		)
		if err != nil {
			return stats, fmt.Errorf("upsert fact %q: %w", env.FactID, err)
		}
		for rows.Next() {
			var acceptedFactID string
			if scanErr := rows.Scan(&acceptedFactID); scanErr != nil {
				_ = rows.Close()
				return stats, fmt.Errorf("scan accepted fact_id %q: %w", env.FactID, scanErr)
			}
			stats.Rows++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return stats, fmt.Errorf("upsert fact %q rows: %w", env.FactID, err)
		}
		if closeErr := rows.Close(); closeErr != nil {
			return stats, fmt.Errorf("close upsert fact %q rows: %w", env.FactID, closeErr)
		}
	}
	if stats.Rows > 0 {
		stats.Batches = 1
	}
	return stats, nil
}
