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

// contentEntityPageLatencyOps are the measured requests: one 200 page
// with rows per route (unscoped, so one statement per call).
var contentEntityPageLatencyOps = []struct{ route, body string }{
	{contentDockerfileInstallsPath, `{"package":"curl","limit":2}`},
	{contentPHPConfigPath, `{"directive":"memory_limit","limit":2}`},
}

// TestContentEntityPagesLatencyTable is the dockerfile-installs and
// php-config counterpart of TestContentPointReadsLatencyTable: the same
// cells, boundary, environment variables, and row format. It is a
// manual measurement, not a gate, and no CI lane runs it. Run:
//
//	ESHU_CONTENT_LATENCY_PG_DSN=postgres://... go test ./cmd/eshu-api/ \
//	  -run '^TestContentEntityPagesLatencyTable$' -count=1 -v
func TestContentEntityPagesLatencyTable(t *testing.T) {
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
	for _, op := range contentEntityPageLatencyOps {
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
