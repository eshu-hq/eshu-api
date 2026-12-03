// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// L7 consumer-search PG fan-out census (census L7; arbiter-424
// ruling note 6 — the census obligation against the impactread
// pool): the deployment-trace consumer search (pin
// impact/deployment/consumer_search.go searchConsumerEvidenceAnyRepo)
// launches one goroutine per search with no semaphore — one
// service-name search plus one per surviving hostname, the
// hostname list capped at IndirectEvidenceHostnameLimit = 4
// (pin impact/deployment/hostnames.go) — so one request's PG
// fan-out width is at most 5 statements. The question #424's
// graph collapse poses for this pool: does width-vs-pool refuse
// work the way the graph slots semaphore does (fail-fast: a lost
// leg fails the request), or wait? database/sql waits: a query
// past MaxOpenConns blocks on the pool until a connection frees
// or its context ends (here the 30 s impact request budget,
// ImpactRequestBudget). This probe measures exactly that
// against the impactread defaults (DefaultMaxConns = MinMaxConns
// = 2): a stub driver holds each statement for a fixed delay
// and tracks peak in-flight, while requests fan out 5-wide in
// the consumer search's own shape (unbounded goroutines, one
// statement each, all must succeed). Verdict recorded in the
// census: no refusal at any concurrency — excess statements
// serialize into ceil(width/pool) waves, a bounded latency
// multiplier, not the #424 collapse class — so neither flip is
// stopped by the fan-out. The paired benches below put a
// number on the wave cost at pool 2 vs pool 5.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/impactread"
)

// consumerSearchWidth is the pin's per-request consumer-search
// fan-out ceiling: one service-name search plus
// IndirectEvidenceHostnameLimit (4) hostname searches.
const consumerSearchWidth = 5

// slowPGDriver is a database/sql connector whose connections
// hold each query for delay, tracking peak in-flight
// statements so pool contention is observable.
type slowPGDriver struct {
	delay    time.Duration
	inflight atomic.Int64
	peak     atomic.Int64
}

func (d *slowPGDriver) Connect(context.Context) (driver.Conn, error) {
	return &slowPGConn{d: d}, nil
}

func (d *slowPGDriver) Driver() driver.Driver { return slowPGDriverShim{} }

type slowPGDriverShim struct{}

func (slowPGDriverShim) Open(string) (driver.Conn, error) {
	return nil, driver.ErrSkip
}

type slowPGConn struct{ d *slowPGDriver }

func (c *slowPGConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *slowPGConn) Close() error                        { return nil }
func (c *slowPGConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (c *slowPGConn) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	cur := c.d.inflight.Add(1)
	for {
		peak := c.d.peak.Load()
		if cur <= peak || c.d.peak.CompareAndSwap(peak, cur) {
			break
		}
	}
	defer c.d.inflight.Add(-1)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(c.d.delay):
	}
	return &slowPGRows{}, nil
}

type slowPGRows struct{}

func (*slowPGRows) Columns() []string         { return []string{"x"} }
func (*slowPGRows) Close() error              { return nil }
func (*slowPGRows) Next([]driver.Value) error { return io.EOF }

// consumerSearchFanout runs one request's consumer search in
// the pin's shape: width unbounded goroutines, one statement
// each; every statement must succeed.
func consumerSearchFanout(ctx context.Context, db *sql.DB, width int) error {
	var wg sync.WaitGroup
	errs := make(chan error, width)
	for range width {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := db.QueryContext(ctx, "SELECT consumer_evidence")
			if err != nil {
				errs <- err
				return
			}
			errs <- rows.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// TestImpactTraceConsumerSearchPGFanout is the L7 fan-out
// census: at the impactread default pool (2), the 5-wide
// consumer search must never refuse work — a lone request and
// four concurrent requests all complete, with peak in-flight
// exactly the pool size (the excess waits), where the #424
// graph pool answered the retryable refusal for the same
// overlap shape.
func TestImpactTraceConsumerSearchPGFanout(t *testing.T) {
	t.Parallel()

	const delay = 10 * time.Millisecond
	slow := &slowPGDriver{delay: delay}
	db := sql.OpenDB(slow)
	db.SetMaxOpenConns(impactread.DefaultMaxConns)
	t.Cleanup(func() { _ = db.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), ImpactRequestBudget)
	defer cancel()

	start := time.Now()
	if err := consumerSearchFanout(ctx, db, consumerSearchWidth); err != nil {
		t.Fatalf("single 5-wide fan-out on pool %d: %v, want bounded wait, not refusal", impactread.DefaultMaxConns, err)
	}
	elapsed := time.Since(start)
	peak := slow.peak.Load()
	t.Logf("single request: width %d on pool %d, peak in-flight %d, elapsed %v (statement delay %v)",
		consumerSearchWidth, impactread.DefaultMaxConns, peak, elapsed, delay)
	if peak != int64(impactread.DefaultMaxConns) {
		t.Fatalf("peak in-flight = %d, want the pool cap %d: the fan-out must saturate, not exceed or serialize below, the pool", peak, impactread.DefaultMaxConns)
	}
	// 5 statements over 2 connections = 3 waves; allow generous
	// scheduling slack above the 3-wave floor.
	if elapsed < 3*delay || elapsed > 10*delay {
		t.Errorf("elapsed = %v, want roughly 3 waves of %v", elapsed, delay)
	}

	for _, concurrent := range []int{2, 4} {
		var wg sync.WaitGroup
		errs := make([]error, concurrent)
		start := time.Now()
		for i := range concurrent {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = consumerSearchFanout(ctx, db, consumerSearchWidth)
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("concurrency %d request %d: %v, want bounded wait (the #424 graph pool refused here; database/sql must not)", concurrent, i, err)
			}
		}
		t.Logf("concurrency %d: all %d requests served in %v, peak in-flight %d",
			concurrent, concurrent, time.Since(start), slow.peak.Load())
	}
}

// BenchmarkImpactTraceConsumerSearchFanout pairs the 5-wide
// fan-out at the impactread default pool against a pool wide
// enough to run it in one wave. Metric boundary: pool-wait
// cost only (stub driver, fixed statement delay excluded from
// neither leg — the delta between legs is the wave cost).
func BenchmarkImpactTraceConsumerSearchFanout(b *testing.B) {
	for _, leg := range []struct {
		name string
		pool int
	}{
		{"pool-default-2", impactread.DefaultMaxConns},
		{"pool-width-5", consumerSearchWidth},
	} {
		b.Run(leg.name, func(b *testing.B) {
			db := sql.OpenDB(&slowPGDriver{delay: time.Millisecond})
			db.SetMaxOpenConns(leg.pool)
			b.Cleanup(func() { _ = db.Close() })
			ctx := context.Background()
			if err := consumerSearchFanout(ctx, db, consumerSearchWidth); err != nil {
				b.Fatalf("warmup: %v", err)
			}
			b.ReportAllocs()
			for range b.N {
				if err := consumerSearchFanout(ctx, db, consumerSearchWidth); err != nil {
					b.Fatalf("fan-out: %v", err)
				}
			}
		})
	}
}
