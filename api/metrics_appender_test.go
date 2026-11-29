// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"os"
	"strings"
	"testing"
)

// TestMetricsAppenderTail pins the appender seam (issue #513): the body
// is the hand-rolled bytes unchanged, followed by exactly what the
// appender wrote, once per scrape; a nil appender keeps today's bytes.
func TestMetricsAppenderTail(t *testing.T) {
	want, err := os.ReadFile(metricsFlagOffGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	const tail = "# HELP tail_metric test tail\n# TYPE tail_metric gauge\ntail_metric 1\n"
	if strings.Contains(string(want), "tail_metric") {
		t.Fatal("golden already names the tail family")
	}
	calls := 0
	srv := NewServer("https://core:8443", "key").WithMetricsAppender(func(w io.Writer) {
		calls++
		_, _ = io.WriteString(w, tail)
	})
	if got := scrapeMetrics(t, srv); got != string(want)+tail {
		t.Fatalf("GET /metrics with appender = %q, want golden + tail", got)
	}
	if calls != 1 {
		t.Fatalf("appender called %d times per scrape, want 1", calls)
	}
	if got := scrapeMetrics(t, NewServer("https://core:8443", "key").WithMetricsAppender(nil)); got != string(want) {
		t.Fatalf("GET /metrics with nil appender = %q, want golden", got)
	}
}
