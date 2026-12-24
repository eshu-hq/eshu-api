// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// contentSearchLatencyOps are the measured requests of the two flipped
// searches: a repository-filtered and an unscoped 200 row per route,
// and the ranked entity walk start.
var contentSearchLatencyOps = []struct{ route, body string }{
	{"/api/v0/content/files/search", `{"repo_id":"repo-alpha","query":"hello"}`},
	{"/api/v0/content/files/search", `{"query":"hello"}`},
	{"/api/v0/content/entities/search", `{"repo_id":"repo-alpha","query":"main"}`},
	{"/api/v0/content/entities/search", `{"query":"main"}`},
	{"/api/v0/content/entities/search", `{"repo_id":"repo-alpha","query":"payment refund","rank_cursor":"start"}`},
}

// TestContentSearchLatencyTable is the files and entities search
// counterpart of TestContentPointReadsLatencyTable: the same cell shape
// (measureContentCell), the same environment variables, and the same
// boundary and limits. It is a measurement, not a gate, and no CI lane
// runs it. Rows follow contentSearchLatencyOps, so a route has one row
// set per request shape in that order. Run:
//
//	ESHU_CONTENT_LATENCY_PG_DSN=postgres://... go test ./cmd/eshu-api/ \
//	  -run '^TestContentSearchLatencyTable$' -count=1 -v
func TestContentSearchLatencyTable(t *testing.T) {
	base := strings.TrimSpace(os.Getenv(contentLatencyDSNEnv))
	if base == "" {
		t.Skip(contentLatencyDSNEnv + " unset: the latency table is a manual measurement")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	t.Logf("| op | lane | max conns | callers | p50 ms | p95 ms | reader WaitCount | reader WaitDuration | ref WaitCount | ref MaxIdleClosed |")
	t.Logf("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	lanes := []bool{true, false}
	if os.Getenv(contentLatencyRelayFirstEnv) == "1" {
		slices.Reverse(lanes)
	}
	for _, op := range contentSearchLatencyOps {
		t.Logf("request: %s %s", op.route, op.body)
		for _, conns := range []int{2, 4} {
			for _, local := range lanes {
				env := map[string]string{contentEmbedderEnv: "hash"}
				env[contentread.MaxConnsEnv] = strconv.Itoa(conns)
				d := h.dest(t, contentDestOptions{env: env, noDSN: !local, coreDown: local})
				for _, callers := range []int{1, contentLatencyWorkers} {
					t.Logf("%s", measureContentCell(t, d, h.refDB, op.route, op.body, local, conns, callers))
				}
			}
		}
	}
}
