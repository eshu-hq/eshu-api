// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// TestRegisterDBStatsMirrorsPoolStats pins the six pool series: each
// equals the matching db.Stats() field, labelled by pool name.
func TestRegisterDBStatsMirrorsPoolStats(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	db := sql.OpenDB(fakeConnector{})
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(4)
	// Two held connections plus one returned by Ping give distinct
	// values: open 3, in use 2, idle 1, max 4.
	for range 2 {
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatalf("db.Conn() = %v", err)
		}
		defer func() { _ = conn.Close() }()
	}
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("db.Ping() = %v", err)
	}
	if err := p.RegisterDBStats("session", db); err != nil {
		t.Fatalf("RegisterDBStats() = %v", err)
	}
	stats := db.Stats()
	body := scrape(t, p)
	pool := `pool="session"`
	for name, want := range map[string]float64{
		"eshu_api_db_pool_max_open_connections":        float64(stats.MaxOpenConnections),
		"eshu_api_db_pool_open_connections":            float64(stats.OpenConnections),
		"eshu_api_db_pool_in_use_connections":          float64(stats.InUse),
		"eshu_api_db_pool_idle_connections":            float64(stats.Idle),
		"eshu_api_db_pool_waits_total":                 float64(stats.WaitCount),
		"eshu_api_db_pool_wait_duration_seconds_total": stats.WaitDuration.Seconds(),
	} {
		if got := sampleValue(t, body, name, pool, `service_name="eshu-api"`); got != want {
			t.Errorf("%s = %v, want db.Stats() %v", name, got, want)
		}
	}
	if got := sampleValue(t, body, "eshu_api_db_pool_max_open_connections", pool); got != 4 {
		t.Errorf("max_open = %v, want 4", got)
	}
	for name, want := range map[string]float64{
		"eshu_api_db_pool_open_connections":   3,
		"eshu_api_db_pool_in_use_connections": 2,
		"eshu_api_db_pool_idle_connections":   1,
	} {
		if got := sampleValue(t, body, name, pool); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	for _, family := range []string{"eshu_api_db_pool_open_connections", "eshu_api_db_pool_waits_total", "eshu_api_db_pool_wait_duration_seconds_total"} {
		if !strings.Contains(body, "# TYPE "+family+" ") {
			t.Errorf("tail has no TYPE line for %s", family)
		}
	}
	if !strings.Contains(body, "# TYPE eshu_api_db_pool_waits_total counter") {
		t.Error("waits_total is not exposed as a counter")
	}
}

// TestRegisterDBStatsClosedDBScrapeSafe pins the drain case: a pool
// closed before the last scrape still reports, with nothing open.
func TestRegisterDBStatsClosedDBScrapeSafe(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	db := sql.OpenDB(fakeConnector{})
	if err := p.RegisterDBStats("audit", db); err != nil {
		t.Fatalf("RegisterDBStats() = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close() = %v", err)
	}
	if got := sampleValue(t, scrape(t, p), "eshu_api_db_pool_open_connections", `pool="audit"`); got != 0 {
		t.Fatalf("open after close = %v, want 0", got)
	}
}

// TestRegisterDBStatsRefusals pins the name and handle guards: the pool
// label is a closed snake_case vocabulary registered once, and a nil
// handle is refused rather than observed.
func TestRegisterDBStatsRefusals(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	db := sql.OpenDB(fakeConnector{})
	t.Cleanup(func() { _ = db.Close() })
	if err := p.RegisterDBStats("session", db); err != nil {
		t.Fatalf("RegisterDBStats(session) = %v", err)
	}
	for name, pool := range map[string]string{
		"empty":     "",
		"upper":     "Session",
		"digit":     "1pool",
		"dash":      "auth-read",
		"space":     "auth read",
		"duplicate": "session",
	} {
		if err := p.RegisterDBStats(pool, db); err == nil {
			t.Errorf("RegisterDBStats(%q) %s = nil, want a refusal", pool, name)
		}
	}
	if err := p.RegisterDBStats("audit", nil); err == nil {
		t.Error("RegisterDBStats(audit, nil) = nil, want a refusal")
	}
	if got := strings.Count(scrape(t, p), "eshu_api_db_pool_max_open_connections{"); got != 1 {
		t.Fatalf("max_open rows = %d, want only the one accepted pool", got)
	}
}
