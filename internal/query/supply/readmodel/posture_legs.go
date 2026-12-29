// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package readmodel

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Posture read budget (eshu-hq/eshu-api#930). The posture legs are independent
// Postgres reads; run back to back they made the service story's
// supply_chain_posture stage the sum of every leg (9.7s observed). They now run
// concurrently, at most postureLegConcurrency at once so one story cannot
// take more than that many of the shared read pool's connections, all inside
// one postureReadBudget deadline. A leg that overruns the deadline is recorded
// in ReadErrors and the section keeps whatever the other legs found: the
// story degrades honestly instead of stalling or dropping the section.
const (
	postureReadBudget     = 3 * time.Second
	postureLegConcurrency = 3
)

// postureLeg is one independent posture read. It writes only its own field of
// the section, so legs never write the same memory concurrently.
type postureLeg struct {
	name string
	run  func(ctx context.Context) error
}

// runPostureLegs runs the legs concurrently under one deadline and returns
// each leg's error at its own index, so the caller reports failures in leg
// order regardless of completion order. A leg still waiting for a slot when
// the deadline passes fails with the context error without issuing a query.
func runPostureLegs(ctx context.Context, legs []postureLeg, budget time.Duration) []error {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	errs := make([]error, len(legs))
	slots := make(chan struct{}, postureLegConcurrency)
	var wg sync.WaitGroup
	for i := range legs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				errs[i] = fmt.Errorf("%s: %w", legs[i].name, ctx.Err())
				return
			}
			errs[i] = legs[i].run(ctx)
		}()
	}
	wg.Wait()
	return errs
}
