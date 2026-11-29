// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// poolNamePattern is the closed shape of the pool label: the pool names
// are code constants, never request input.
var poolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// dbStats owns the six pool instruments and the set of registered
// pool names.
type dbStats struct {
	meter       metric.Meter
	maxOpen     metric.Int64ObservableGauge
	open        metric.Int64ObservableGauge
	inUse       metric.Int64ObservableGauge
	idle        metric.Int64ObservableGauge
	waits       metric.Int64ObservableCounter
	waitSeconds metric.Float64ObservableCounter

	mu    sync.Mutex
	names map[string]bool
}

// newDBStats creates the pool instruments. They export nothing until a
// pool registers.
func newDBStats(meter metric.Meter) (*dbStats, error) {
	s := &dbStats{meter: meter, names: map[string]bool{}}
	var errs []error
	gauge := func(name, desc string) metric.Int64ObservableGauge {
		g, err := meter.Int64ObservableGauge(name, metric.WithDescription(desc))
		errs = append(errs, err)
		return g
	}
	s.maxOpen = gauge("eshu_api_db_pool_max_open_connections", "Configured connection ceiling of the pool (sql.DBStats.MaxOpenConnections).")
	s.open = gauge("eshu_api_db_pool_open_connections", "Open connections, in use plus idle (sql.DBStats.OpenConnections).")
	s.inUse = gauge("eshu_api_db_pool_in_use_connections", "Connections checked out by a caller (sql.DBStats.InUse).")
	s.idle = gauge("eshu_api_db_pool_idle_connections", "Idle connections held by the pool (sql.DBStats.Idle).")
	var err error
	s.waits, err = meter.Int64ObservableCounter("eshu_api_db_pool_waits_total",
		metric.WithDescription("Connection requests that waited for a free connection (sql.DBStats.WaitCount)."))
	errs = append(errs, err)
	s.waitSeconds, err = meter.Float64ObservableCounter("eshu_api_db_pool_wait_duration_seconds_total",
		metric.WithDescription("Total seconds callers waited for a connection (sql.DBStats.WaitDuration)."))
	errs = append(errs, err)
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("otelsdk: register pool instruments: %w", err)
	}
	return s, nil
}

// register adds one pool's callback.
func (s *dbStats) register(pool string, db *sql.DB) error {
	if !poolNamePattern.MatchString(pool) {
		return fmt.Errorf("otelsdk: pool name %q must match %s", pool, poolNamePattern)
	}
	if db == nil {
		return fmt.Errorf("otelsdk: pool %s has a nil *sql.DB", pool)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.names[pool] {
		return fmt.Errorf("otelsdk: pool %s is already registered", pool)
	}
	attrs := metric.WithAttributeSet(attribute.NewSet(attribute.String("pool", pool)))
	_, err := s.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		stats := db.Stats()
		o.ObserveInt64(s.maxOpen, int64(stats.MaxOpenConnections), attrs)
		o.ObserveInt64(s.open, int64(stats.OpenConnections), attrs)
		o.ObserveInt64(s.inUse, int64(stats.InUse), attrs)
		o.ObserveInt64(s.idle, int64(stats.Idle), attrs)
		o.ObserveInt64(s.waits, stats.WaitCount, attrs)
		o.ObserveFloat64(s.waitSeconds, stats.WaitDuration.Seconds(), attrs)
		return nil
	}, s.maxOpen, s.open, s.inUse, s.idle, s.waits, s.waitSeconds)
	if err != nil {
		return fmt.Errorf("otelsdk: register pool %s callback: %w", pool, err)
	}
	s.names[pool] = true
	return nil
}
