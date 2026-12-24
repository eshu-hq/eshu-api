// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// readerCase is one request of the reader matrix and a sanity check of
// its answer: its status and a substring. readerGoldens pins the full
// answer.
type readerCase struct {
	name, path, key, body string
	code                  int
	want                  string
}

// readerCases is the matrix over one seed.
func readerCases(s readerSeed) []readerCase {
	const (
		failuresFailed = "collector terminal failure query failed"
		acksFailed     = "collector terminal failure acknowledgement query failed"
	)
	f, a := readerFailuresPath, readerAcksPath
	fb := readerFailuresBody
	ab := func(fields string) string { return "{" + fields + "}" }
	return []readerCase{
		{"live default", f, "key", fb("jira", s.live, ""), 200, `{"count":7,`},
		{"live classes bounded", f, "key", fb("jira", s.live, ""), 200, `"failure_class":"unknown","failure_operation":"unknown"`},
		{"live limit 1", f, "key", fb("jira", s.live, `"limit":1`), 200, `"next_cursor":"s1","pagination":{"mode":"cursor","returned":1,"limit":1,`},
		{"live cursor walk", f, "key", fb("jira", s.live, `"limit":1,"cursor":"s1"`), 200, `{"count":2,`},
		{"live cursor at the end", f, "key", fb("jira", s.live, `"limit":2,"cursor":"s7"`), 200, `{"count":1,`},
		{"live limit 0", f, "key", fb("jira", s.live, `"limit":0`), 200, `{"count":7,`},
		{"live limit 500", f, "key", fb("jira", s.live, `"limit":500`), 200, `{"count":7,`},
		// Since coreserve v0.9.22 (bounded pagination) a limit past the
		// 500 maximum is refused before any query, no longer clamped.
		{"live limit 501", f, "key", fb("jira", s.live, `"limit":501`), 400, "limit must be <= 500"},
		{"padded selectors", f, "key", fb(" jira ", " "+s.live+" ", ""), 200, `{"count":7,`},
		{"unknown instance", f, "key", fb("jira", s.p+"-none", ""), 200, `{"count":0,`},
		{"kind mismatch", f, "key", fb("aws", s.live, ""), 200, `{"count":0,`},
		{"disabled", f, "key", fb("jira", s.off, ""), 200, `{"count":0,`},
		{"deactivated", f, "key", fb("jira", s.gone, ""), 200, `{"count":0,`},
		{"hosted", f, "key", fb("jira", s.hosted, ""), 200, `"failure_class":"extension_defined"`},
		{"other kind", f, "key", fb("aws", s.other, ""), 200, `"failure_class":"permission_denied"`},
		{"not current", f, "key", fb("jira", s.stale, ""), 500, failuresFailed},
		{"bad json", f, "key", `{not json`, 400, "invalid JSON"},
		{"missing fields", f, "key", `{"collector_kind":"jira"}`, 400, "collector_kind and instance_id are required"},

		{"acks unfiltered reaches the stale record", a, "key", `{}`, 500, acksFailed},
		// Since coreserve v0.9.22 the acknowledgement read probes limit+1
		// rows to detect truncation, so the largest limit that stays above
		// the stale record is ackCount-2, and ackCount-1 reaches it.
		{"acks lookahead reaches the stale record", a, "key", ab(fmt.Sprintf(`"limit":%d`, s.ackCount-1)), 500, acksFailed},
		{"acks unfiltered above it", a, "key", ab(fmt.Sprintf(`"limit":%d`, s.ackCount-2)), 200, fmt.Sprintf(`"count":%d`, s.ackCount-2)},
		{"acks limit 1", a, "key", ab(`"limit":1`), 200, `"count":1`},
		{"acks limit 501", a, "key", ab(`"limit":501`), 400, "limit must be <= 500"},
		{"acks kind and instance", a, "key", ab(fmt.Sprintf(`"collector_kind":"jira","instance_id":%q`, s.live)), 200, `"count":1`},
		{"acks instance", a, "key", ab(fmt.Sprintf(`"instance_id":%q`, s.live)), 200, `"count":2`},
		{"acks padded instance", a, "key", ab(fmt.Sprintf(`"instance_id":%q`, " "+s.live+" ")), 200, `"count":2`},
		{"acks hosted sensitive", a, "key", ab(fmt.Sprintf(`"instance_id":%q`, s.hosted)), 200, `"failure_class":"extension_defined"`},
		{"acks scope", a, "key", ab(`"scope_id":"s2"`), 200, `"count":1`},
		{"acks kind mismatched row", a, "key", ab(`"collector_kind":"aws"`), 200, `"failure_class":"unknown"`},
		{"acks missing instance row", a, "key", ab(fmt.Sprintf(`"instance_id":%q`, s.p+"-nope")), 200, `"failure_class":"unknown"`},
		{"acks not current", a, "key", ab(fmt.Sprintf(`"instance_id":%q`, s.stale)), 500, acksFailed},
		{"acks insensitive on stale", a, "key", ab(fmt.Sprintf(`"instance_id":%q,"scope_id":"x0"`, s.stale)), 200, `"failure_class":"auth_denied"`},
		{"acks bad json", a, "key", `{not json`, 400, "invalid JSON"},
	}
}

// requireReaderMatrix boots the served path as r in mode and requires the
// pool session settings, every matrix answer equal to its pinned golden,
// and the metrics.
func requireReaderMatrix(t *testing.T, db *retireLiveDB, r liveRole, s readerSeed, mode string) {
	t.Helper()
	b := bootReaderLane(t, db, r, mode)
	pool := b.collectorFailureReader.db
	var user, gotMode, path, super string
	if err := pool.QueryRowContext(db.ctx, `SELECT current_user, current_setting('plan_cache_mode'), current_setting('search_path'), current_setting('is_superuser')`).
		Scan(&user, &gotMode, &path, &super); err != nil {
		t.Fatalf("reader pool settings: %v", err)
	}
	if user != r.name || gotMode != mode || path != "public" || super != "off" {
		t.Fatalf("reader pool session = %s %s %s superuser=%s, want %s %s public off", user, gotMode, path, super, r.name, mode)
	}
	cases := readerCases(s)
	if len(cases) != len(readerGoldens) {
		t.Fatalf("%d cases, %d pinned answers", len(cases), len(readerGoldens))
	}
	for _, tc := range cases {
		got := readerPost(b.handler, tc.path, tc.key, tc.body)
		if got.code != tc.code || !strings.Contains(got.body, tc.want) {
			t.Errorf("%s = %d %s, want %d containing %q", tc.name, got.code, got.body, tc.code, tc.want)
		}
		golden, ok := readerGoldens[tc.name]
		if !ok {
			t.Errorf("%s: no pinned answer", tc.name)
		} else if body := normalizeReaderBody(t, tc.name, got.body); got.code != golden.code || got.contentType != golden.contentType || body != golden.body+"\n" {
			t.Errorf("%s = %d %q %s\npinned %d %q %s", tc.name, got.code, got.contentType, body, golden.code, golden.contentType, golden.body)
		}
		for _, secret := range []string{readerLiveFailureMessage, "secret-value", "hash-never-read"} {
			if strings.Contains(got.body, secret) {
				t.Errorf("%s answer carries %q", tc.name, secret)
			}
		}
	}
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_terminal_failure_reads_total{|operation="collector_failures_query",result="ok"}`:                     14,
		`eshu_api_terminal_failure_reads_total{|operation="collector_failures_query",result="projection_not_current"}`: 1,
		`eshu_api_terminal_failure_reads_total{|operation="collector_failures_query",result="bad_request"}`:            3,
		`eshu_api_terminal_failure_reads_total{|operation="acknowledgements_query",result="ok"}`:                       10,
		`eshu_api_terminal_failure_reads_total{|operation="acknowledgements_query",result="bad_request"}`:              2,
		`eshu_api_terminal_failure_reads_total{|operation="acknowledgements_query",result="projection_not_current"}`:   3,
		`eshu_api_db_pool_max_open_connections{|pool="collector_failure_read"`:                                         failureread.DefaultMaxConns,
		`eshu_api_db_pool_connect_failures_total{|pool="collector_failure_read",reason="not_primary"`:                  0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Errorf("%s%s = %d, want %d", name, label, got, want)
		}
	}
}

// requireReaderFailsClosed boots each fail-closed configuration and
// requires both lanes to answer the apilib not-configured 503 with zero
// core contact and the boot log to name the cause.
func requireReaderFailsClosed(t *testing.T, db *retireLiveDB, manifest, probeRows []coreserve.AdminMutationGrant) {
	t.Helper()
	short := db.createLoginRole(t, "cfr_short", slices.Concat(
		withoutColumn(manifest, "collector_terminal_failure_acknowledgements", coreserve.AdminMutationPrivilegeSelect, "reason"), probeRows))
	noProbe := db.createLoginRole(t, "cfr_noprobe", manifest)
	full := db.createLoginRole(t, "cfr_full", slices.Concat(manifest, probeRows))
	const future = "go/internal/storage/postgres/migrations/999_reader_probe_future.sql"
	cases := []struct {
		name, dsn, wantLog string
		before             func(t *testing.T)
	}{
		{
			"one column unit revoked", db.roleDSN(short, "auto"),
			"schema probe for the collector_failure reader role: incompatible (privilege_missing=1)", nil,
		},
		{
			"probe rows absent", db.roleDSN(noProbe, "auto"),
			"schema probe for the collector_failure reader role: incompatible (", nil,
		},
		{
			"unrecognized ledger row", db.roleDSN(full, "auto"),
			"schema probe for the collector_failure reader role: unknown (database is ahead of the pinned core: migration_unrecognized=1)",
			func(t *testing.T) {
				db.exec(t, `INSERT INTO eshu_schema_migrations (path, variant, checksum_sha256) VALUES ($1, 'full', 'x')`, future)
				t.Cleanup(func() { db.exec(t, `DELETE FROM eshu_schema_migrations WHERE path = $1`, future) })
			},
		},
		{
			"superuser login", db.dsn("", "", map[string]string{"sslmode": "disable"}),
			"schema probe for the collector_failure reader role: failed (reason=connect_superuser)", nil,
		},
		{"dsn absent", "", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.before != nil {
				tc.before(t)
			}
			b, logs := bootRetireLane(t, readerLiveEnv(tc.dsn))
			if tc.wantLog != "" {
				if n := strings.Count(logs.String(), tc.wantLog); n != 2 {
					t.Fatalf("boot log names %q %d times, want once per ON lane:\n%s", tc.wantLog, n, logs.String())
				}
			} else if b.collectorFailureReader.db != nil || slices.Contains(closerNames(b), collectorFailureReadPoolCloser) {
				t.Fatalf("absent DSN opened the reader pool; closers=%v", closerNames(b))
			}
			for _, path := range []string{readerFailuresPath, readerAcksPath} {
				got := readerPost(b.handler, path, "key", readerFailuresBody("jira", "x", ""))
				if got.code != http.StatusServiceUnavailable || !strings.Contains(got.body, readerNotConfigured) {
					t.Fatalf("%s = %+v, want the apilib not-configured 503", path, got)
				}
			}
		})
	}
}

// requireReaderSeesNewAck writes an acknowledgement as the fixture
// superuser (standing in for the #320 writer lane on the same primary)
// and requires the next read of both lanes to show it.
func requireReaderSeesNewAck(t *testing.T, db *retireLiveDB, r liveRole, s readerSeed) {
	t.Helper()
	b := bootReaderLane(t, db, r, "auto")
	before := readerPost(b.handler, readerFailuresPath, "key", readerFailuresBody("jira", s.live, `"limit":1`))
	if before.code != http.StatusOK || !strings.Contains(before.body, `"acknowledged":false`) || strings.Contains(before.body, `"acknowledged":true`) {
		t.Fatalf("before = %+v, want s1 unacknowledged", before)
	}
	db.exec(t, `INSERT INTO collector_terminal_failure_acknowledgements (collector_kind, collector_instance_id, scope_id,
    failure_class, failure_at, work_item_id, reason, actor_class, acknowledged_at)
SELECT collector_kind, collector_instance_id, scope_id, last_failure_class, updated_at, work_item_id, 'just now', 'shared_token', now()
FROM workflow_work_items WHERE work_item_id = $1`, s.p+"-w1")
	after := readerPost(b.handler, readerFailuresPath, "key", readerFailuresBody("jira", s.live, `"limit":1`))
	if after.code != http.StatusOK || !strings.Contains(after.body, `"acknowledged":true`) || strings.Contains(after.body, `"acknowledged":false`) {
		t.Fatalf("after = %+v, want s1 acknowledged on the first read", after)
	}
	acks := readerPost(b.handler, readerAcksPath, "key", fmt.Sprintf(`{"collector_kind":"jira","instance_id":%q,"scope_id":"s1"}`, s.live))
	if acks.code != http.StatusOK || !strings.Contains(acks.body, `"count":1`) || !strings.Contains(acks.body, `"reason":"just now"`) {
		t.Fatalf("acks = %+v, want the new acknowledgement", acks)
	}
}
