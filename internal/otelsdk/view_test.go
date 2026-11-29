// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// TestReservedAttributeViewKeepsFamily pins the deny view: a data point
// that carries a resource label key (dotted or underscore spelling)
// would repeat a constant label and make client_golang reject the whole
// family. The view removes those point attributes, so the family is
// still exported, keeps its other attributes, and shows the resource's
// service labels, never the caller's.
func TestReservedAttributeViewKeepsFamily(t *testing.T) {
	p, logs := newTestProviders(t, nil, nil)
	counter, err := p.MeterProvider().Meter("view-test").Int64Counter("reserved_probe_total")
	if err != nil {
		t.Fatalf("Int64Counter() = %v", err)
	}
	counter.Add(context.Background(), 3, metric.WithAttributes(
		attribute.String("service.name", "caller-name"),
		attribute.String("service_name", "caller-name"),
		attribute.String("service.namespace", "caller-ns"),
		attribute.String("service_namespace", "caller-ns"),
		attribute.String("route", "/probe"),
	))
	body := scrape(t, p)
	if !strings.Contains(body, "# TYPE reserved_probe_total counter") {
		t.Fatalf("family reserved_probe_total dropped from the tail (logs %q):\n%s", logs.String(), body)
	}
	if got := sampleValue(t, body, "reserved_probe_total", `route="/probe"`, `service_name="eshu-api"`, `service_namespace="eshu"`); got != 3 {
		t.Fatalf("reserved_probe_total = %v, want 3", got)
	}
	if strings.Contains(body, "caller-name") || strings.Contains(body, "caller-ns") {
		t.Fatalf("a caller-supplied reserved attribute reached the exposition:\n%s", body)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("logs = %q, want no gather error", logs.String())
	}
}

// TestTruncateGatherErrorRuneSafe pins the log truncation: the cut
// never splits a multibyte rune, the marker follows, and short text is
// returned unchanged.
func TestTruncateGatherErrorRuneSafe(t *testing.T) {
	if got := truncateGatherError("short", 10); got != "short" {
		t.Fatalf("short text = %q, want it unchanged", got)
	}
	// Each rune is 3 bytes; a 10-byte limit lands inside the fourth.
	got := truncateGatherError(strings.Repeat("世", 20), 10)
	if !utf8.ValidString(got) {
		t.Fatalf("truncated text %q is not valid UTF-8", got)
	}
	if want := "世世世...(truncated)"; got != want {
		t.Fatalf("truncated text = %q, want %q", got, want)
	}
}

// multibyteBrokenCollector fails a gather with an oversized multibyte
// error text, so the log cut lands inside a rune.
type multibyteBrokenCollector struct{ desc *prometheus.Desc }

func (c multibyteBrokenCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

func (c multibyteBrokenCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.NewInvalidMetric(c.desc, errString("é"+strings.Repeat("世", gatherErrorLogLimit)))
}

type errString string

func (e errString) Error() string { return string(e) }

// TestWriteMetricsGatherErrorLogIsValidUTF8 pins the end-to-end log
// line: a multibyte gather error is cut on a rune boundary.
func TestWriteMetricsGatherErrorLogIsValidUTF8(t *testing.T) {
	p, logs := newTestProviders(t, nil, nil)
	p.registry.MustRegister(multibyteBrokenCollector{desc: prometheus.NewDesc("broken_utf8", "broken", nil, nil)})
	scrape(t, p)
	if !strings.Contains(logs.String(), "...(truncated)") {
		t.Fatalf("logs = %q, want a truncated error", logs.String())
	}
	// slog's text handler escapes an invalid byte as \xNN, so a split
	// rune shows as an escape rather than as invalid UTF-8.
	if !utf8.ValidString(logs.String()) || strings.Contains(logs.String(), `\x`) {
		t.Fatalf("log line holds a split rune: %q", logs.String())
	}
}
