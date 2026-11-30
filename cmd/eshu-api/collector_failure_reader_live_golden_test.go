// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// readerTimestamp matches each timestamp field the two lanes answer.
var readerTimestamp = regexp.MustCompile(`"(failed_at|acknowledged_at|failure_at)":"([^"]*)"`)

// normalizeReaderBody requires every timestamp in body to be RFC 3339 in
// UTC and replaces each with "T", so a golden body does not depend on the
// seed's wall-clock ages.
func normalizeReaderBody(t *testing.T, name, body string) string {
	t.Helper()
	for _, m := range readerTimestamp.FindAllStringSubmatch(body, -1) {
		if _, err := time.Parse(time.RFC3339Nano, m[2]); err != nil || !strings.HasSuffix(m[2], "Z") {
			t.Errorf("%s: %s %q is not an RFC 3339 UTC timestamp", name, m[1], m[2])
		}
	}
	return readerTimestamp.ReplaceAllString(body, `"$1":"T"`)
}

// readerGolden is one pinned answer of the reader matrix: status,
// Content-Type, and the body after normalizeReaderBody without the final
// newline the JSON encoder writes (the comparison appends it).
type readerGolden struct {
	code        int
	contentType string
	body        string
}

// readerGoldens pins every readerCases answer over seedReaderLive(t, db,
// "rl"), the same in all three plan_cache_mode values. They were the
// mirror oracle's answers and the new path's, byte for byte, when the
// oracle was retired (eshu-hq/eshu-api#322), so after it they stand as the
// expected bytes. A change to seedReaderLive or readerCases updates them
// in the same commit.
var readerGoldens = map[string]readerGolden{
	"acks bad json": {
		400, "application/json; charset=utf-8",
		`{"detail":"invalid JSON: invalid character 'n' looking for beginning of object key string","error":"Bad Request"}`,
	},
	"acks hosted sensitive": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"extension_defined","instance_id":"rl-hosted","reason":"known outage","scope_id":"h1","work_item_id":"rl-h1"}],"count":1}`,
	},
	"acks insensitive on stale": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"auth_denied","instance_id":"rl-stale","reason":"known outage","scope_id":"x0","work_item_id":"rl-x0"}],"count":1}`,
	},
	"acks instance": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"aws","correlation_id":"rl-corr","failed_at":"T","failure_class":"unknown","instance_id":"rl-live","reason":"known outage","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"permission_hidden","instance_id":"rl-live","reason":"known outage","scope_id":"s2","work_item_id":"rl-w2a"}],"count":2}`,
	},
	"acks kind and instance": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"permission_hidden","instance_id":"rl-live","reason":"known outage","scope_id":"s2","work_item_id":"rl-w2a"}],"count":1}`,
	},
	"acks kind mismatched row": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"aws","correlation_id":"rl-corr","failed_at":"T","failure_class":"unknown","instance_id":"rl-live","reason":"known outage","scope_id":"s1","work_item_id":"rl-w1"}],"count":1}`,
	},
	"acks limit 1": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"auth_denied","instance_id":"rl-stale","reason":"known outage","scope_id":"x0","work_item_id":"rl-x0"}],"count":1}`,
	},
	"acks limit 501": {
		500, "application/json; charset=utf-8",
		`{"detail":"collector terminal failure acknowledgement query failed","error":"Internal Server Error"}`,
	},
	"acks missing instance row": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"unknown","instance_id":"rl-nope","reason":"known outage","scope_id":"n1","work_item_id":"rl-n1"}],"count":1}`,
	},
	"acks not current": {
		500, "application/json; charset=utf-8",
		`{"detail":"collector terminal failure acknowledgement query failed","error":"Internal Server Error"}`,
	},
	"acks padded instance": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"aws","correlation_id":"rl-corr","failed_at":"T","failure_class":"unknown","instance_id":"rl-live","reason":"known outage","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"permission_hidden","instance_id":"rl-live","reason":"known outage","scope_id":"s2","work_item_id":"rl-w2a"}],"count":2}`,
	},
	"acks scope": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"permission_hidden","instance_id":"rl-live","reason":"known outage","scope_id":"s2","work_item_id":"rl-w2a"}],"count":1}`,
	},
	"acks unfiltered above it": {
		200, "application/json; charset=utf-8",
		`{"acknowledgements":[{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"auth_denied","instance_id":"rl-stale","reason":"known outage","scope_id":"x0","work_item_id":"rl-x0"},{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"unknown","instance_id":"rl-nope","reason":"known outage","scope_id":"n1","work_item_id":"rl-n1"},{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"aws","correlation_id":"rl-corr","failed_at":"T","failure_class":"unknown","instance_id":"rl-live","reason":"known outage","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"extension_defined","instance_id":"rl-hosted","reason":"known outage","scope_id":"h1","work_item_id":"rl-h1"},{"acknowledged_at":"T","actor_class":"shared_token","collector_kind":"jira","correlation_id":"rl-corr","failed_at":"T","failure_class":"permission_hidden","instance_id":"rl-live","reason":"known outage","scope_id":"s2","work_item_id":"rl-w2a"}],"count":5}`,
	},
	"acks unfiltered reaches the stale record": {
		500, "application/json; charset=utf-8",
		`{"detail":"collector terminal failure acknowledgement query failed","error":"Internal Server Error"}`,
	},
	"bad json": {
		400, "application/json; charset=utf-8",
		`{"detail":"invalid JSON: invalid character 'n' looking for beginning of object key string","error":"Bad Request"}`,
	},
	"deactivated": {
		200, "application/json; charset=utf-8",
		`{"count":0,"items":[],"truncated":false}`,
	},
	"disabled": {
		200, "application/json; charset=utf-8",
		`{"count":0,"items":[],"truncated":false}`,
	},
	"hosted": {
		200, "application/json; charset=utf-8",
		`{"count":2,"items":[{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"extension_defined","failure_operation":"run_ext","scope_id":"h1","work_item_id":"rl-h1"},{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"run_ext","scope_id":"h3","work_item_id":"rl-h3"}],"truncated":false}`,
	},
	"kind mismatch": {
		200, "application/json; charset=utf-8",
		`{"count":0,"items":[],"truncated":false}`,
	},
	"live classes bounded": {
		200, "application/json; charset=utf-8",
		`{"count":7,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s5","work_item_id":"rl-w5"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s6","work_item_id":"rl-w6"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"describe","scope_id":"s7","work_item_id":"rl-w7"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"live cursor at the end": {
		200, "application/json; charset=utf-8",
		`{"count":1,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"live cursor walk": {
		200, "application/json; charset=utf-8",
		`{"count":2,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"}],"next_cursor":"s2","truncated":true}`,
	},
	"live default": {
		200, "application/json; charset=utf-8",
		`{"count":7,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s5","work_item_id":"rl-w5"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s6","work_item_id":"rl-w6"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"describe","scope_id":"s7","work_item_id":"rl-w7"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"live limit 0": {
		200, "application/json; charset=utf-8",
		`{"count":7,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s5","work_item_id":"rl-w5"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s6","work_item_id":"rl-w6"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"describe","scope_id":"s7","work_item_id":"rl-w7"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"live limit 1": {
		200, "application/json; charset=utf-8",
		`{"count":1,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"}],"next_cursor":"s1","truncated":true}`,
	},
	"live limit 500": {
		200, "application/json; charset=utf-8",
		`{"count":7,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s5","work_item_id":"rl-w5"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s6","work_item_id":"rl-w6"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"describe","scope_id":"s7","work_item_id":"rl-w7"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"live limit 501": {
		200, "application/json; charset=utf-8",
		`{"count":7,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s5","work_item_id":"rl-w5"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s6","work_item_id":"rl-w6"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"describe","scope_id":"s7","work_item_id":"rl-w7"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"missing fields": {
		400, "application/json; charset=utf-8",
		`{"detail":"collector_kind and instance_id are required","error":"Bad Request"}`,
	},
	"not current": {
		500, "application/json; charset=utf-8",
		`{"detail":"collector terminal failure query failed","error":"Internal Server Error"}`,
	},
	"other kind": {
		200, "application/json; charset=utf-8",
		`{"count":1,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_denied","failure_operation":"describe","scope_id":"a1","work_item_id":"rl-a1"}],"truncated":false}`,
	},
	"padded selectors": {
		200, "application/json; charset=utf-8",
		`{"count":7,"items":[{"acknowledged":false,"failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s1","work_item_id":"rl-w1"},{"acknowledged":false,"failed_at":"T","failure_class":"deleted","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2b"},{"acknowledged":true,"acknowledged_at":"T","failed_at":"T","failure_class":"permission_hidden","failure_operation":"fetch_page","scope_id":"s2","work_item_id":"rl-w2a"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s5","work_item_id":"rl-w5"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"unknown","scope_id":"s6","work_item_id":"rl-w6"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"describe","scope_id":"s7","work_item_id":"rl-w7"},{"acknowledged":false,"failed_at":"T","failure_class":"unknown","failure_operation":"fetch_page","scope_id":"s8","work_item_id":"rl-w8"}],"truncated":false}`,
	},
	"unknown instance": {
		200, "application/json; charset=utf-8",
		`{"count":0,"items":[],"truncated":false}`,
	},
}
