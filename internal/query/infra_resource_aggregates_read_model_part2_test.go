// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/infra/inventory"
)

func (f *failingInfraReadModel) CountBuckets(context.Context, inventory.Filter) ([]inventory.CountBucket, error) {
	return nil, errors.New("table unavailable")
}

// blockingGraphQuery blocks until its context is canceled.
type blockingGraphQuery struct{}

func (blockingGraphQuery) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (blockingGraphQuery) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// cancelTimingGraphQuery records how long each graph call ran. It blocks
// like blockingGraphQuery; the first (concurrent-leg) call ends when the
// table failure cancels it, while a P2-2 fallback call runs to the deadline.
type cancelTimingGraphQuery struct {
	mu   sync.Mutex
	durs []time.Duration
}

func (q *cancelTimingGraphQuery) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	start := time.Now()
	<-ctx.Done()
	q.mu.Lock()
	q.durs = append(q.durs, time.Since(start))
	q.mu.Unlock()
	return nil, ctx.Err()
}

func (q *cancelTimingGraphQuery) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	if _, err := q.Run(ctx, "", nil); err != nil {
		return nil, err
	}
	return nil, nil
}

// TestInfraAggregateReadModelFailureCancelsTheGraphLegThenFallsBack: a table
// failure must still cancel the concurrent graph pass promptly (P2-2 keeps
// the cancellation instead of waiting out a multi-second label scan), then
// the fallback re-reads the graph sequentially. Against a hung graph the
// route fails with the caller's deadline: the canceled concurrent leg ends
// fast even though the fallback consumes the budget.
func TestInfraAggregateReadModelFailureCancelsTheGraphLegThenFallsBack(t *testing.T) {
	t.Parallel()

	readModel := &failingInfraReadModel{fakeInfraReadModel{ready: true}}
	graph := &cancelTimingGraphQuery{}
	store := NewGraphInfraResourceAggregateStore(graph).WithReadModel(readModel)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := store.CountInfraResources(ctx, InfraResourceAggregateFilter{})
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Fatalf("CountInfraResources() error = %v, want the fallback deadline without a cancellation", err)
	}
	graph.mu.Lock()
	defer graph.mu.Unlock()
	if len(graph.durs) != 2 {
		t.Fatalf("graph calls = %d, want 2 (canceled concurrent leg plus one fallback)", len(graph.durs))
	}
	if graph.durs[0] > 2*time.Second {
		t.Fatalf("concurrent graph leg took %s; the table failure did not cancel it promptly", graph.durs[0])
	}
}
