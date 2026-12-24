// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/scope"
)

const defaultGenerationDeadLetterReplayLimit = 100

// GenerationDeadLetterReplayFilter constrains operator replay of dead-lettered
// collector generations.
type GenerationDeadLetterReplayFilter struct {
	ScopeIDs      []string
	FailureClass  string
	CollectorKind scope.CollectorKind
	Limit         int
}

// GenerationDeadLetterReplayResult reports how many dead-lettered collector
// generations were marked replay_requested.
type GenerationDeadLetterReplayResult struct {
	Replayed      int
	GenerationIDs []string
}

// CollectorGenerationDeadLetterStore replays dead-lettered collector
// generations for operator recovery.
type CollectorGenerationDeadLetterStore struct {
	database db.ExecQueryer
}

// NewCollectorGenerationDeadLetterStore constructs a Postgres-backed collector
// generation dead-letter store.
func NewCollectorGenerationDeadLetterStore(database db.ExecQueryer) CollectorGenerationDeadLetterStore {
	return CollectorGenerationDeadLetterStore{database: database}
}

// ReplayGenerationDeadLetters marks matching dead-lettered generations as
// replay-requested for an operator or coordinator handoff.
func (s CollectorGenerationDeadLetterStore) ReplayGenerationDeadLetters(
	ctx context.Context,
	filter GenerationDeadLetterReplayFilter,
	now time.Time,
) (GenerationDeadLetterReplayResult, error) {
	if s.database == nil {
		return GenerationDeadLetterReplayResult{}, fmt.Errorf("collector generation dead-letter store database is required")
	}
	replayAt := now.UTC()
	if now.IsZero() {
		replayAt = time.Now().UTC()
	}
	query, args := buildReplayCollectorGenerationDeadLettersQuery(filter, replayAt)

	rows, err := s.database.QueryContext(ctx, query, args...)
	if err != nil {
		return GenerationDeadLetterReplayResult{}, fmt.Errorf("replay collector generation dead-letters: %w", err)
	}
	defer func() { _ = rows.Close() }()

	generationIDs := make([]string, 0)
	for rows.Next() {
		var generationID string
		if scanErr := rows.Scan(&generationID); scanErr != nil {
			return GenerationDeadLetterReplayResult{}, fmt.Errorf("replay collector generation dead-letters: %w", scanErr)
		}
		generationIDs = append(generationIDs, generationID)
	}
	if err := rows.Err(); err != nil {
		return GenerationDeadLetterReplayResult{}, fmt.Errorf("replay collector generation dead-letters: %w", err)
	}

	return GenerationDeadLetterReplayResult{
		Replayed:      len(generationIDs),
		GenerationIDs: generationIDs,
	}, nil
}

func buildReplayCollectorGenerationDeadLettersQuery(
	filter GenerationDeadLetterReplayFilter,
	replayAt time.Time,
) (string, []any) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultGenerationDeadLetterReplayLimit
	}
	args := []any{replayAt, limit}
	conditions := []string{"status = 'dead_letter'"}

	if len(filter.ScopeIDs) > 0 {
		args = append(args, filter.ScopeIDs)
		conditions = append(conditions, fmt.Sprintf("scope_id = ANY($%d)", len(args)))
	}
	if failureClass := strings.TrimSpace(filter.FailureClass); failureClass != "" {
		args = append(args, failureClass)
		conditions = append(conditions, fmt.Sprintf("failure_class = $%d", len(args)))
	}
	if filter.CollectorKind != "" {
		args = append(args, string(filter.CollectorKind))
		conditions = append(conditions, fmt.Sprintf("collector_kind = $%d", len(args)))
	}

	query := fmt.Sprintf(`
WITH candidates AS (
    SELECT generation_id
    FROM collector_generation_dead_letters
    WHERE %s
    ORDER BY last_dead_lettered_at ASC, generation_id ASC
    LIMIT $2
),
replayed AS (
    UPDATE collector_generation_dead_letters
    SET status = 'replay_requested',
        replay_count = replay_count + 1,
        last_replay_requested_at = $1,
        updated_at = $1
    WHERE generation_id IN (SELECT generation_id FROM candidates)
    RETURNING generation_id
)
SELECT generation_id
FROM replayed
ORDER BY generation_id ASC
`, strings.Join(conditions, "\n      AND "))

	return query, args
}
