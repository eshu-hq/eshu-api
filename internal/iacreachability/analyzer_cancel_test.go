// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iacreachability

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// cancelInStageContext is a deterministic context whose Err() cancels only once
// the named analyzer stage function appears on the call stack for the
// cancelOnHit-th time. If a stage drops its ctx.Err() polling, that stage's
// subtest never observes cancellation and fails immediately.
type cancelInStageContext struct {
	context.Context
	targetStage string
	cancelOnHit int64
	stageHits   atomic.Int64
	totalCalls  atomic.Int64
	triggered   atomic.Bool
	canceledAt  atomic.Int64
	closeOnce   sync.Once
	done        chan struct{}
}

func newCancelInStageContext(targetStage string, cancelOnHit int64) *cancelInStageContext {
	return &cancelInStageContext{
		Context:     context.Background(),
		targetStage: "." + targetStage,
		cancelOnHit: cancelOnHit,
		done:        make(chan struct{}),
	}
}

func (c *cancelInStageContext) Err() error {
	c.totalCalls.Add(1)
	if c.triggered.Load() {
		return context.Canceled
	}
	if !c.inTargetStage() {
		return nil
	}
	if c.stageHits.Add(1) >= c.cancelOnHit {
		c.canceledAt.CompareAndSwap(0, time.Now().UnixNano())
		c.closeOnce.Do(func() { close(c.done) })
		c.triggered.Store(true)
		return context.Canceled
	}
	return nil
}

func (c *cancelInStageContext) inTargetStage() bool {
	var pcs [1]uintptr
	if runtime.Callers(3, pcs[:]) == 0 {
		return false
	}
	fn := runtime.FuncForPC(pcs[0])
	return fn != nil && strings.HasSuffix(fn.Name(), c.targetStage)
}

func (c *cancelInStageContext) Done() <-chan struct{} {
	return c.done
}

// TestAnalyzeContextStopsPromptlyOnCancellation verifies that AnalyzeContext
// honors pre-canceled, timed-out, and mid-flight canceled contexts on a 120 MiB
// workload (stopping within 1 s after cancellation triggers and keeping total
// elapsed time bounded within 10 s under -race -cover), returning ctx.Err()
// and no partial rows.
func TestAnalyzeContextStopsPromptlyOnCancellation(t *testing.T) {
	t.Parallel()

	corpus := build120MiBFixture()

	t.Run("already canceled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		start := time.Now()
		rows, err := AnalyzeContext(ctx, corpus, Options{IncludeAmbiguous: true})
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if rows != nil {
			t.Fatalf("rows = %d, want nil on cancellation", len(rows))
		}
		if elapsed >= time.Second {
			t.Fatalf("canceled AnalyzeContext took %v, want < 1s", elapsed)
		}
	})

	t.Run("deadline exceeded", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()

		start := time.Now()
		rows, err := AnalyzeContext(ctx, corpus, Options{IncludeAmbiguous: true})
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if rows != nil {
			t.Fatalf("rows = %d, want nil on deadline exceeded", len(rows))
		}
		if elapsed >= time.Second {
			t.Fatalf("expired AnalyzeContext took %v, want < 1s", elapsed)
		}
	})

	t.Run("mid-flight cancel on 120 MiB fixture", func(t *testing.T) {
		t.Parallel()
		// Trigger cancellation deterministically only when the named work loop
		// stage is on the call stack, proving each stage observes ctx.Err()
		// mid-flight rather than relying on global poll counts.
		for _, stage := range []struct {
			name        string
			cancelOnHit int64
		}{
			{name: "discoverArtifacts", cancelOnHit: 50},
			{name: "collectReachedAnsiblePlaybooks", cancelOnHit: 50},
			{name: "buildReferenceIndex", cancelOnHit: 50},
		} {
			t.Run(stage.name, func(t *testing.T) {
				t.Parallel()
				ctx := newCancelInStageContext(stage.name, stage.cancelOnHit)

				start := time.Now()
				rows, err := AnalyzeContext(ctx, corpus, Options{IncludeAmbiguous: true})
				totalElapsed := time.Since(start)
				if !ctx.triggered.Load() {
					t.Fatalf("stage %s never observed cancellation (stageHits=%d totalCalls=%d err=%v)", stage.name, ctx.stageHits.Load(), ctx.totalCalls.Load(), err)
				}
				stopElapsed := time.Since(time.Unix(0, ctx.canceledAt.Load()))
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want context.Canceled (stageHits=%d totalCalls=%d)", err, ctx.stageHits.Load(), ctx.totalCalls.Load())
				}
				if rows != nil {
					t.Fatalf("rows = %d, want nil on mid-flight cancellation", len(rows))
				}
				if stopElapsed >= time.Second {
					t.Fatalf("mid-flight canceled AnalyzeContext took %v after cancel (total=%v), want < 1s", stopElapsed, totalElapsed)
				}
				if totalElapsed >= 10*time.Second {
					t.Fatalf("mid-flight canceled AnalyzeContext total elapsed = %v, want < 10s", totalElapsed)
				}
				t.Logf("stage=%s stageHits=%d totalCalls=%d stopElapsed=%v totalElapsed=%v", stage.name, ctx.stageHits.Load(), ctx.totalCalls.Load(), stopElapsed, totalElapsed)
			})
		}
	})
}
