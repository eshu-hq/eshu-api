// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestFenceRepositoryRetriesLockContentionAtStepOne proves the 1s ordered
// row-lock wait plus retry: a 55P03 (lock_not_available) or 40P01
// (deadlock_detected) on the fence section rolls back and restarts at step 1,
// and the retry then commits.
func TestFenceRepositoryRetriesLockContentionAtStepOne(t *testing.T) {
	t.Parallel()

	for _, sqlState := range []string{"55P03", "40P01"} {
		t.Run(sqlState, func(t *testing.T) {
			_, retryTx := stageFenceScriptedDB()
			lockErr := &pgconn.PgError{Code: sqlState, Message: "fence lock contention"}
			firstTx := &fakeTx{
				queryResponses: []queueFakeRows{
					{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
					{rows: [][]any{{"fence-scope-main", "fence-gen-1"}}},
					{rows: [][]any{{int64(0)}}},
					// Fail the row-lock fence query.
					{err: lockErr},
				},
			}
			database := &fakeTransactionalDB{
				txs: []*fakeTx{firstTx, retryTx},
				queryResponses: []queueFakeRows{
					// First attempt: resolve, generation counts, reducer counts,
					// projector drain, reducer drain.
					{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
					{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
					{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
					{rows: [][]any{}},
					{rows: [][]any{}},
					// Restarted attempt re-runs steps 1 and 2 from scratch.
					{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
					{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
					{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
					{rows: [][]any{}},
					{rows: [][]any{}},
				},
			}
			fencer := NewRetirementFencer(database, database)
			fencer.Options.Sleep = func(time.Duration) {}
			if _, err := fencer.FenceRepository(context.Background(), fenceTestRequest()); err != nil {
				t.Fatalf("FenceRepository after %s: %v", sqlState, err)
			}
			if !firstTx.rolledBack {
				t.Fatalf("first attempt rolledBack = false, want true after %s", sqlState)
			}
			if !retryTx.committed {
				t.Fatal("retry attempt committed = false, want true")
			}
			if got, want := database.beginCalls, 2; got != want {
				t.Fatalf("begin calls = %d, want %d (restart at step 1)", got, want)
			}
		})
	}
}

// TestFenceRepositoryAssertionPhantomReducerRowRestartsButLiveGenerationsTerminal
// pins the split step-8 assertion semantics: a phantom pending reducer row
// inserted after the row locks returns restart=true and converges on retry,
// while a remaining live generation is a terminal error without retry.
func TestFenceRepositoryAssertionPhantomReducerRowRestartsButLiveGenerationsTerminal(t *testing.T) {
	t.Parallel()

	t.Run("markable reducer rows remain restarts and commits", func(t *testing.T) {
		_, retryTx := stageFenceScriptedDB()
		firstTx := &fakeTx{
			queryResponses: []queueFakeRows{
				{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
				{rows: [][]any{{"fence-scope-main", "fence-gen-1"}, {"fence-scope-ref", "fence-gen-2"}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
				{rows: [][]any{{"/repo/fence"}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{"rr_fence01", "PARTITION:fence-repo", "fence-scope-main", "pending", "fenced"}}},
				// Step-8 assertion: 0 live generations, 1 phantom markable reducer row.
				{rows: [][]any{{int64(0)}}},
				{rows: [][]any{{int64(1)}}},
			},
		}
		database := &fakeTransactionalDB{
			txs: []*fakeTx{firstTx, retryTx},
			queryResponses: []queueFakeRows{
				{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{}},
				{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{}},
			},
		}
		fencer := NewRetirementFencer(database, database)
		fencer.Options.Sleep = func(time.Duration) {}
		if _, err := fencer.FenceRepository(context.Background(), fenceTestRequest()); err != nil {
			t.Fatalf("FenceRepository after phantom reducer row: %v", err)
		}
		if !firstTx.rolledBack {
			t.Fatal("first attempt rolledBack = false, want true after phantom reducer row")
		}
		if !retryTx.committed {
			t.Fatal("retry attempt committed = false, want true")
		}
		if got, want := database.beginCalls, 2; got != want {
			t.Fatalf("begin calls = %d, want %d", got, want)
		}
	})

	t.Run("live lease remains at step 8 restarts and commits", func(t *testing.T) {
		_, retryTx := stageFenceScriptedDB()
		firstTx := &fakeTx{
			queryResponses: []queueFakeRows{
				{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
				{rows: [][]any{{"fence-scope-main", "fence-gen-1"}, {"fence-scope-ref", "fence-gen-2"}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
				{rows: [][]any{{"/repo/fence"}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{"rr_fence01", "PARTITION:fence-repo", "fence-scope-main", "pending", "fenced"}}},
				// Step-8 assertion: 0 live generations, 0 markable rows, 1 phantom live lease.
				{rows: [][]any{{int64(0)}}},
				{rows: [][]any{{int64(0)}}},
				{rows: [][]any{{"phantom-live-work-item"}}},
			},
		}
		database := &fakeTransactionalDB{
			txs: []*fakeTx{firstTx, retryTx},
			queryResponses: []queueFakeRows{
				{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{}},
				{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{}},
			},
		}
		fencer := NewRetirementFencer(database, database)
		fencer.Options.Sleep = func(time.Duration) {}
		if _, err := fencer.FenceRepository(context.Background(), fenceTestRequest()); err != nil {
			t.Fatalf("FenceRepository after phantom live lease: %v", err)
		}
		if !firstTx.rolledBack {
			t.Fatal("first attempt rolledBack = false, want true after phantom live lease")
		}
		if !retryTx.committed {
			t.Fatal("retry attempt committed = false, want true")
		}
		if got, want := database.beginCalls, 2; got != want {
			t.Fatalf("begin calls = %d, want %d", got, want)
		}
	})

	t.Run("live generations remain is terminal", func(t *testing.T) {
		firstTx := &fakeTx{
			queryResponses: []queueFakeRows{
				{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
				{rows: [][]any{{"fence-scope-main", "fence-gen-1"}, {"fence-scope-ref", "fence-gen-2"}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{{"fence-scope-main"}, {"fence-scope-ref"}}},
				{rows: [][]any{{"/repo/fence"}}},
				{rows: [][]any{{int64(1)}}},
				{rows: [][]any{{"rr_fence01", "PARTITION:fence-repo", "fence-scope-main", "pending", "fenced"}}},
				// Step-8 assertion: 1 live generation remains -> terminal error.
				{rows: [][]any{{int64(1)}}},
			},
		}
		database := &fakeTransactionalDB{
			txs: []*fakeTx{firstTx},
			queryResponses: []queueFakeRows{
				{rows: [][]any{{"fence-scope-main", "PARTITION:fence-repo"}, {"fence-scope-ref", "PARTITION:fence-repo"}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(2)}}},
				{rows: [][]any{{"PARTITION:fence-repo", int64(1)}}},
				{rows: [][]any{}},
				{rows: [][]any{}},
			},
		}
		fencer := NewRetirementFencer(database, database)
		fencer.Options.Sleep = func(time.Duration) {}
		_, err := fencer.FenceRepository(context.Background(), fenceTestRequest())
		if err == nil || !strings.Contains(err.Error(), "live generations remain") {
			t.Fatalf("FenceRepository() error = %v, want terminal live generations remain error", err)
		}
		if !firstTx.rolledBack {
			t.Fatal("first attempt rolledBack = false, want true")
		}
		if got, want := database.beginCalls, 1; got != want {
			t.Fatalf("begin calls = %d, want %d (must not retry live generations assertion)", got, want)
		}
	})
}

func TestFenceAcquireRowAndAdvisoryLockErrorsAndRetries(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("db failure")
	lockTimeoutErr := &pgconn.PgError{Code: "55P03"}
	req := fenceTestRequest()
	repoIDs := []string{"PARTITION:fence-repo"}
	fencer := NewRetirementFencer(nil, nil)

	baseQueries := func() []queueFakeRows {
		return []queueFakeRows{
			{rows: [][]any{{"fence-scope-main"}}},
			{rows: [][]any{{"fence-scope-main", "fence-gen-1"}}},
			{rows: [][]any{{int64(1)}}},
		}
	}

	t.Run("pass-1 row lock non-retryable error wraps cause", func(t *testing.T) {
		tx := &fakeTx{queryResponses: append(baseQueries(), queueFakeRows{err: sentinel})}
		_, restart, err := fencer.fenceAcquire(context.Background(), tx, req, repoIDs, time.Second)
		if restart || !errors.Is(err, sentinel) {
			t.Fatalf("fenceAcquire() = (restart=%v, err=%v), want (false, wrapping sentinel)", restart, err)
		}
	})

	t.Run("advisory lock 55P03 triggers restart", func(t *testing.T) {
		tx := &fakeTx{
			queryResponses: append(baseQueries(), queueFakeRows{rows: [][]any{{int64(1)}}}),
			execErrors:     map[int]error{3: lockTimeoutErr},
		}
		_, restart, err := fencer.fenceAcquire(context.Background(), tx, req, repoIDs, time.Second)
		if !restart || err != nil {
			t.Fatalf("fenceAcquire() = (restart=%v, err=%v), want (true, nil)", restart, err)
		}
	})

	t.Run("advisory lock non-retryable error wraps cause", func(t *testing.T) {
		tx := &fakeTx{
			queryResponses: append(baseQueries(), queueFakeRows{rows: [][]any{{int64(1)}}}),
			execErrors:     map[int]error{3: sentinel},
		}
		_, restart, err := fencer.fenceAcquire(context.Background(), tx, req, repoIDs, time.Second)
		if restart || !errors.Is(err, sentinel) {
			t.Fatalf("fenceAcquire() = (restart=%v, err=%v), want (false, wrapping sentinel)", restart, err)
		}
	})

	t.Run("pass-2 row lock non-retryable error wraps cause", func(t *testing.T) {
		tx := &fakeTx{
			queryResponses: append(baseQueries(),
				queueFakeRows{rows: [][]any{{int64(1)}}},
				queueFakeRows{err: sentinel},
			),
		}
		_, restart, err := fencer.fenceAcquire(context.Background(), tx, req, repoIDs, time.Second)
		if restart || !errors.Is(err, sentinel) {
			t.Fatalf("fenceAcquire() = (restart=%v, err=%v), want (false, wrapping sentinel)", restart, err)
		}
	})

	t.Run("non-retryable PgError code does not restart", func(t *testing.T) {
		uniqueErr := &pgconn.PgError{Code: "23505", Message: "unique_violation"}
		tx := &fakeTx{queryResponses: append(baseQueries(), queueFakeRows{err: uniqueErr})}
		_, restart, err := fencer.fenceAcquire(context.Background(), tx, req, repoIDs, time.Second)
		if restart || !errors.Is(err, uniqueErr) {
			t.Fatalf("fenceAcquire() = (restart=%v, err=%v), want (false, wrapping uniqueErr)", restart, err)
		}
	})
}
