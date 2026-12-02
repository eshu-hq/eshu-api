// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// errDrainForced is the exit error when the drain had to cut in-flight
// requests, and the context cause those requests observe
// (context.Cause(r.Context())).
var errDrainForced = errors.New("eshu-api: drain forced in-flight requests closed")

// Forced-drain reasons: the closed vocabulary of the "eshu-api drain
// forced" log line.
const (
	forcedReasonBudget       = "budget_exceeded"
	forcedReasonSecondSignal = "second_signal"
)

// readinessFlipper is the readiness seam the drain flips first
// (api.Server.BeginDrain).
type readinessFlipper interface{ BeginDrain() }

// poolCloser is one backing pool the drain closes last. name is the
// closed pool vocabulary of the timeout log line: otel_providers (the
// flag-ON OTEL providers, closed first; see (*boot).closers),
// auth_library_pools, admin_read, auth_read, graph_read,
// status_graph_read (the status lane's own graph pool, PR5; an
// adapter derived from the delta-union runner closes with
// graph_read instead),
// admin_mutation_pools (the admin mutation writer and audit pools, opened
// only for an ON lane with a wirer, eshu-hq/eshu-api#336).
// auth_library_pools (the twelve auth library pools: session, audit,
// admin_read, session_write, identity_login, identity_write,
// admin_write, provider_write, provider_read, provider_probe,
// saml_login, and oauth_login, opened only with ESHU_API_AUTH_COMPUTE on
// and one of their DSNs set) closes last:
// pools close in reverse open order and it opens first.
// collector_failure_read_pool (the collector-failure reader pool) opens
// only when a collector-failure read flag is on and
// ESHU_API_COLLECTOR_FAILURE_READ_DSN is set. When the reader builds its
// own OTEL providers (no auth library, no mutation runtime) it opens after
// otel_providers, so it closes BEFORE otel_providers; with the auth
// library on, otel_providers still closes first.
type poolCloser struct {
	name  string
	close func(context.Context)
}

// inflightTracker counts requests inside the handler chain. It is a
// count with an idle signal instead of a sync.WaitGroup because a late
// connection can begin a request while the drain is already waiting,
// and WaitGroup.Add must not race Wait.
type inflightTracker struct {
	mu sync.Mutex
	n  int
	// idle is closed while n == 0 and replaced on every 0 -> 1 step.
	idle chan struct{}
}

func newInflightTracker() *inflightTracker {
	idle := make(chan struct{})
	close(idle)
	return &inflightTracker{idle: idle}
}

func (t *inflightTracker) begin() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.n == 0 {
		t.idle = make(chan struct{})
	}
	t.n++
}

func (t *inflightTracker) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n--
	if t.n == 0 {
		close(t.idle)
	}
}

func (t *inflightTracker) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.n
}

// waitIdle reports whether every tracked request returned within
// timeout.
func (t *inflightTracker) waitIdle(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		t.mu.Lock()
		if t.n == 0 {
			t.mu.Unlock()
			return true
		}
		idle := t.idle
		t.mu.Unlock()
		select {
		case <-idle:
		case <-timer.C:
			return false
		}
	}
}

// wrap counts every request through next, panics included.
//
// A request the forced close cut (context cause errDrainForced) is
// aborted when its handler returns: the forced close cancels request
// contexts before srv.Close reaches the connections, so a handler that
// returns on the cancellation without writing would otherwise get
// net/http's implicit 200 with an empty body on a connection that is
// still open. Panicking with http.ErrAbortHandler makes net/http drop
// the unflushed response and close the connection without logging a
// stack; the deferred end still runs, so the count stays exact.
func (t *inflightTracker) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.begin()
		defer t.end()
		next.ServeHTTP(w, r)
		if errors.Is(context.Cause(r.Context()), errDrainForced) {
			panic(http.ErrAbortHandler)
		}
	})
}

// drainer owns one server lifetime: serve until the first shutdown
// signal, then drain in four bounded phases (eshu-hq/eshu-api#499):
//
//  1. Flip /readyz to not-ready and keep serving for the readiness
//     delay, while endpoint removal propagates.
//  2. http.Server.Shutdown with the drain budget: the listener closes
//     and in-flight requests finish.
//  3. Only when the budget runs out or a second signal arrives: cancel
//     every request context with errDrainForced, close every
//     connection, and give handlers the settle bound to return.
//  4. Close the backing pools, bounded, after the handlers.
type drainer struct {
	srv        *http.Server
	cancelBase context.CancelCauseFunc
	tracker    *inflightTracker
	ready      readinessFlipper
	pools      []poolCloser
	cfg        drainConfig
	log        *slog.Logger
}

// newDrainer builds the production server around h: the in-flight
// tracker wraps the whole chain and every request context descends
// from a base context the forced close cancels. pools are closed in
// slice order (the boot owner passes them in reverse open order).
func newDrainer(addr string, h http.Handler, ready readinessFlipper, pools []poolCloser, cfg drainConfig, log *slog.Logger) *drainer {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	tracker := newInflightTracker()
	srv := buildServer(addr, tracker.wrap(h))
	base, cancel := context.WithCancelCause(context.Background())
	srv.BaseContext = func(net.Listener) context.Context { return base }
	return &drainer{srv: srv, cancelBase: cancel, tracker: tracker, ready: ready, pools: pools, cfg: cfg, log: log}
}

// serveSignals registers SIGTERM and SIGINT before Serve starts and
// serves ln until the drain completes. The default signal disposition
// is never restored during the drain: a default-action kill would skip
// the pool close and any detached finalize.
func (d *drainer) serveSignals(ln net.Listener) error {
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(sigs)
	return d.serve(ln, sigs)
}

// serve runs the server on ln. The first value on signals starts the
// drain and a later one escalates it to the forced close. It returns
// nil after a clean drain, errDrainForced after a forced one, and the
// Serve error (pools closed) when Serve fails on its own.
func (d *drainer) serve(ln net.Listener, signals <-chan os.Signal) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- d.srv.Serve(ln) }()
	select {
	case err := <-serveErr:
		// Cancel with errDrainForced so a handler that returns silently on
		// this path is aborted by the tracker instead of answered with an
		// implicit 200 (the Serve error itself is still what serve returns).
		d.cancelBase(errDrainForced)
		_ = d.srv.Close()
		d.tracker.waitIdle(d.cfg.settle)
		closePools(d.pools, d.cfg.poolClose, d.log)
		return err
	case sig := <-signals:
		return d.drain(sig, signals)
	}
}

func (d *drainer) drain(sig os.Signal, signals <-chan os.Signal) error {
	start := time.Now()
	if d.ready != nil {
		d.ready.BeginDrain()
	}
	d.log.Info("eshu-api drain started",
		"signal", signalName(sig),
		"inflight", d.tracker.count(),
		"readiness_delay_ms", d.cfg.readinessDelay.Milliseconds(),
		"drain_budget_ms", d.cfg.budget.Milliseconds())

	if d.cfg.readinessDelay > 0 {
		delay := time.NewTimer(d.cfg.readinessDelay)
		select {
		case <-delay.C:
		case <-signals:
			delay.Stop()
			return d.force(forcedReasonSecondSignal)
		}
	}

	shutdownStart := time.Now()
	inflightAtShutdown := d.tracker.count()
	ctx, cancel := context.WithTimeout(context.Background(), d.cfg.budget)
	defer cancel()
	shutdown := make(chan error, 1)
	go func() { shutdown <- d.srv.Shutdown(ctx) }()
	var shutdownErr error
	select {
	case shutdownErr = <-shutdown:
		if errors.Is(shutdownErr, context.DeadlineExceeded) {
			return d.force(forcedReasonBudget)
		}
	case <-signals:
		cancel()
		<-shutdown
		return d.force(forcedReasonSecondSignal)
	}
	// Shutdown waited for idle connections; hijacked ones it does not
	// track, so the tracker gets the settle bound as well. A handler
	// still running at the bound is abandoned: the pools close under it.
	abandoned := 0
	if !d.tracker.waitIdle(d.cfg.settle) {
		abandoned = d.tracker.count()
	}
	d.cancelBase(context.Canceled)
	closePools(d.pools, d.cfg.poolClose, d.log)
	outcome, level := drainOutcome(abandoned, shutdownErr)
	d.log.Log(context.Background(), level, "eshu-api drain complete",
		"outcome", outcome,
		"abandoned_requests", abandoned,
		"shutdown_error", shutdownErrorLabel(shutdownErr),
		"inflight_at_shutdown", inflightAtShutdown,
		"drain_ms", time.Since(shutdownStart).Milliseconds(),
		"total_ms", time.Since(start).Milliseconds())
	return nil
}

// Drain-complete outcomes: the closed vocabulary of the "eshu-api drain
// complete" line. Abandoned wins over a shutdown error because a
// handler still running when the pools close is the larger hazard.
const (
	drainOutcomeClean         = "clean"
	drainOutcomeAbandoned     = "abandoned"
	drainOutcomeShutdownError = "shutdown_error"
)

// drainOutcome classifies an unforced drain and picks its log level.
func drainOutcome(abandoned int, shutdownErr error) (string, slog.Level) {
	switch {
	case abandoned > 0:
		return drainOutcomeAbandoned, slog.LevelWarn
	case shutdownErr != nil:
		return drainOutcomeShutdownError, slog.LevelWarn
	default:
		return drainOutcomeClean, slog.LevelInfo
	}
}

// shutdownErrorLabel maps an unforced Shutdown error to a fixed label.
// Outside the deadline and cancel cases (handled before this point),
// http.Server.Shutdown returns only the error from closing its
// listeners; the net-layer text is never logged.
func shutdownErrorLabel(err error) string {
	if err == nil {
		return "none"
	}
	return "listener_close"
}

// force cuts what is still running: it cancels every request context
// with errDrainForced first (srv.Close alone leaves a handler blocked
// on an unread request body running), closes every connection, waits
// the settle bound so a committed mutation can run its detached
// finalize, and then closes the pools.
func (d *drainer) force(reason string) error {
	forced := d.tracker.count()
	d.cancelBase(errDrainForced)
	_ = d.srv.Close()
	abandoned := 0
	if !d.tracker.waitIdle(d.cfg.settle) {
		abandoned = d.tracker.count()
	}
	d.log.Error("eshu-api drain forced",
		"reason", reason,
		"forced_requests", forced,
		"abandoned_requests", abandoned,
		"drain_budget_ms", d.cfg.budget.Milliseconds())
	closePools(d.pools, d.cfg.poolClose, d.log)
	return errDrainForced
}

// signalName maps the shutdown signal to its closed log vocabulary.
func signalName(sig os.Signal) string {
	switch sig {
	case syscall.SIGTERM:
		return "SIGTERM"
	case os.Interrupt:
		return "SIGINT"
	default:
		return "other"
	}
}

// closePools closes pools in order within one total bound. A pool whose
// close is still blocked at the bound (pgxpool.Close waits for every
// checked-out connection) is logged, as is every pool after it, and the
// process moves on to exit.
func closePools(pools []poolCloser, bound time.Duration, log *slog.Logger) {
	if len(pools) == 0 {
		return
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	var closed atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, p := range pools {
			p.close(ctx)
			closed.Add(1)
		}
	}()
	select {
	case <-done:
		return
	case <-ctx.Done():
	}
	select {
	case <-done:
		return
	default:
	}
	for _, p := range pools[closed.Load():] {
		log.Error("eshu-api pool close timed out", "pool", p.name)
	}
}
