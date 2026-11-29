// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// ConnectFailuresMetric counts failed pool connects by pool and closed
// reason (eshu-hq/eshu-api#523). The name is pool-generic: any pool
// family whose connector reports failures registers under it.
const ConnectFailuresMetric = "eshu_api_db_pool_connect_failures_total"

// connectFailures owns the connect-failure counter and the set of
// registered pool names.
type connectFailures struct {
	counter metric.Int64Counter

	mu    sync.Mutex
	names map[string]bool
}

// newConnectFailures creates the counter. It exports nothing until a
// pool registers.
func newConnectFailures(meter metric.Meter) (*connectFailures, error) {
	counter, err := meter.Int64Counter(ConnectFailuresMetric,
		metric.WithDescription("Failed pool connects (dial, TLS, login, or primary pin) by pool and closed reason."))
	if err != nil {
		return nil, fmt.Errorf("otelsdk: register %s: %w", ConnectFailuresMetric, err)
	}
	return &connectFailures{counter: counter, names: map[string]bool{}}, nil
}

// RegisterConnectFailures exports a zero row of the connect-failure
// counter under pool="<pool>" for every reason, so the first failure is
// an increase(), and returns the function that counts one failure. pool
// and every reason must match ^[a-z][a-z0-9_]*$; reasons must be
// non-empty and distinct, and pool new. The returned function is safe
// for concurrent use and allocates nothing; a reason outside the
// registered set is dropped, so the series set stays the registered
// pool x reason product.
func (p *Providers) RegisterConnectFailures(pool string, reasons []string) (func(reason string), error) {
	return p.connects.register(pool, reasons)
}

func (c *connectFailures) register(pool string, reasons []string) (func(string), error) {
	if !poolNamePattern.MatchString(pool) {
		return nil, fmt.Errorf("otelsdk: pool name %q must match %s", pool, poolNamePattern)
	}
	if len(reasons) == 0 {
		return nil, fmt.Errorf("otelsdk: pool %s registers no connect-failure reasons", pool)
	}
	opts := make(map[string]metric.AddOption, len(reasons))
	var errs []error
	for _, reason := range reasons {
		switch {
		case !poolNamePattern.MatchString(reason):
			errs = append(errs, fmt.Errorf("reason %q must match %s", reason, poolNamePattern))
		case opts[reason] != nil:
			errs = append(errs, fmt.Errorf("reason %s is listed twice", reason))
		default:
			opts[reason] = metric.WithAttributeSet(attribute.NewSet(
				attribute.String("pool", pool), attribute.String("reason", reason)))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("otelsdk: pool %s connect-failure reasons: %w", pool, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.names[pool] {
		return nil, fmt.Errorf("otelsdk: pool %s connect failures are already registered", pool)
	}
	c.names[pool] = true
	ctx := context.Background()
	for _, reason := range reasons {
		c.counter.Add(ctx, 0, opts[reason])
	}
	return func(reason string) {
		if opt, ok := opts[reason]; ok {
			c.counter.Add(ctx, 1, opt)
		}
	}, nil
}
