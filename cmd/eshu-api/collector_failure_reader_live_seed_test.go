// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"testing"
	"time"
)

// readerLiveFailureMessage is the provider text seeded on every failure;
// the reader role cannot read it and no answer may carry it.
const readerLiveFailureMessage = "provider text the reader must never read"

// readerSeed names the instances one seed planted. Every instance id
// carries the seed prefix.
type readerSeed struct {
	p                                     string
	live, hosted, stale, off, gone, other string
	ackCount                              int // acknowledgement rows planted
}

// seedReaderLive plants, as the fixture superuser, the collector-failure
// matrix both read paths must answer identically. Window margins are at
// least 5 minutes on either side of each edge.
//
//   - live (jira, 15 m interval, so a 45 m window, plain): s1 one
//     unacknowledged failure 10 m old; s2 an acknowledged failure 40 m old
//     plus a newer unacknowledged one 20 m old; s3 resolved by a later
//     completed item; s4 out of window at 2 h; s5 a free-text class and a
//     URL-like operation; s6 NULL class and operation; s7 a class only aws
//     owns; s8 an extension-shaped class on a plain instance; s9 aged 50 m,
//     just out of window.
//   - hosted (jira, extension-hosted, NULL interval, so a 30 m window): h1
//     an extension-shaped class 10 m old; h2 out of window at 35 m; h3 a
//     jira class 20 m old.
//   - stale (enabled, never projected), off (disabled), gone
//     (deactivated), other (aws, projected) round out the instance states.
//
// Acknowledgements: live/s2 (covers the 40 m failure); hosted/h1 with an
// extension-shaped class (hosted-sensitive, current instance); an aws
// record on instance live (kind mismatch, plain bound); a record on an
// instance with no row; an insensitive record on stale; and, oldest of
// all, a hosted-sensitive record on stale, which makes any read that
// reaches it fail closed.
func seedReaderLive(t *testing.T, db *retireLiveDB, p string) readerSeed {
	t.Helper()
	s := readerSeed{p: p, live: p + "-live", hosted: p + "-hosted", stale: p + "-stale", off: p + "-off", gone: p + "-gone", other: p + "-aws"}
	now := time.Now().UTC()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	const config = `{"scan_interval":"15m","token":"secret-value"}`
	for _, inst := range []struct {
		id, kind  string
		enabled   bool
		gone      bool
		project   bool
		hosted    bool
		intervalN any
	}{
		{s.live, "jira", true, false, true, false, int64(15 * time.Minute)},
		{s.hosted, "jira", true, false, true, true, nil},
		{s.stale, "jira", true, false, false, false, nil},
		{s.off, "jira", false, false, true, false, int64(15 * time.Minute)},
		{s.gone, "jira", true, true, true, false, int64(15 * time.Minute)},
		{s.other, "aws", true, false, true, false, int64(15 * time.Minute)},
	} {
		var deactivated any
		if inst.gone {
			deactivated = ago(24 * time.Hour)
		}
		db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, configuration, last_observed_at,
    deactivated_at, created_at, updated_at) VALUES ($1, $2, 'continuous', $3, $4::jsonb, $5, $6, $5, $5)`,
			inst.id, inst.kind, inst.enabled, config, now, deactivated)
		if inst.project {
			db.exec(t, `UPDATE collector_instances SET extension_hosted = $2, scan_interval_ns = $3, projection_version = 1,
    projection_source_sha256 = collector_instance_configuration_sha256(configuration) WHERE instance_id = $1`,
				inst.id, inst.hosted, inst.intervalN)
		}
	}
	db.exec(t, `INSERT INTO workflow_runs (run_id, trigger_kind, status, created_at, updated_at) VALUES ($1, 'schedule', 'running', $2, $2)`, p+"-run", now)
	item := func(id, instance, kind, scope, status string, class, op any, at time.Time) {
		db.exec(t, `INSERT INTO workflow_work_items (work_item_id, run_id, collector_kind, collector_instance_id, scope_id,
    generation_id, status, last_failure_class, last_failure_operation, last_failure_message, last_failure_status_code, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $1, $6, $7, $8, $9, 403, $10, $10)`,
			p+"-"+id, p+"-run", kind, instance, scope, status, class, op, readerLiveFailureMessage, at)
	}
	failed := "failed_terminal"
	item("w1", s.live, "jira", "s1", failed, "permission_hidden", "fetch_page", ago(10*time.Minute))
	item("w2a", s.live, "jira", "s2", failed, "permission_hidden", "fetch_page", ago(40*time.Minute))
	item("w2b", s.live, "jira", "s2", failed, "deleted", "fetch_page", ago(20*time.Minute))
	item("w3", s.live, "jira", "s3", failed, "archived", "fetch_page", ago(30*time.Minute))
	item("w3c", s.live, "jira", "s3", "completed", nil, nil, ago(25*time.Minute))
	item("w4", s.live, "jira", "s4", failed, "archived", "fetch_page", ago(2*time.Hour))
	item("w5", s.live, "jira", "s5", failed, "HTTP 500 from https://x", "GET /issues", ago(5*time.Minute))
	item("w6", s.live, "jira", "s6", failed, nil, nil, ago(6*time.Minute))
	item("w7", s.live, "jira", "s7", failed, "permission_denied", "describe", ago(7*time.Minute))
	item("w8", s.live, "jira", "s8", failed, "my.ext", "fetch_page", ago(8*time.Minute))
	item("w9", s.live, "jira", "s9", failed, "deleted", "fetch_page", ago(50*time.Minute))
	item("h1", s.hosted, "jira", "h1", failed, "my.ext", "run_ext", ago(10*time.Minute))
	item("h2", s.hosted, "jira", "h2", failed, "my.ext", "run_ext", ago(35*time.Minute))
	item("h3", s.hosted, "jira", "h3", failed, "permission_hidden", "run_ext", ago(20*time.Minute))
	item("x1", s.stale, "jira", "x1", failed, "deleted", "fetch_page", ago(5*time.Minute))
	item("o1", s.off, "jira", "o1", failed, "deleted", "fetch_page", ago(5*time.Minute))
	item("g1", s.gone, "jira", "g1", failed, "deleted", "fetch_page", ago(5*time.Minute))
	item("a1", s.other, "aws", "a1", failed, "permission_denied", "describe", ago(5*time.Minute))

	ack := func(kind, instance, scope, class, workItem string, failureAt time.Time, ackAge time.Duration) {
		db.exec(t, `INSERT INTO collector_terminal_failure_acknowledgements (collector_kind, collector_instance_id, scope_id,
    failure_class, failure_at, work_item_id, reason, actor_class, actor_id_hash, correlation_id, acknowledged_at)
VALUES ($1, $2, $3, $4, $5, $6, 'known outage', 'shared_token', 'hash-never-read', $7, $8)`,
			kind, instance, scope, class, failureAt, workItem, p+"-corr", ago(ackAge))
		s.ackCount++
	}
	ack("jira", s.live, "s2", "permission_hidden", p+"-w2a", ago(40*time.Minute), 35*time.Minute)
	ack("jira", s.hosted, "h1", "my.ext", p+"-h1", ago(10*time.Minute), 9*time.Minute)
	ack("aws", s.live, "s1", "my.ext", p+"-w1", ago(10*time.Minute), 8*time.Minute)
	ack("jira", p+"-nope", "n1", "my.ext", p+"-n1", ago(10*time.Minute), 7*time.Minute)
	ack("jira", s.stale, "x0", "auth_denied", p+"-x0", ago(10*time.Minute), 6*time.Minute)
	ack("jira", s.stale, "x1", "my.ext", p+"-x1", ago(5*time.Minute), 3*time.Hour)
	db.exec(t, `ANALYZE collector_instances, workflow_work_items, collector_terminal_failure_acknowledgements`)
	return s
}
