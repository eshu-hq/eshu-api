// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/api"
)

// TestContentFlippedTelemetryLive is the signals proof every flipped
// content route owes (census proof checklist: spans, metrics, logs, with
// a canary proving no body values leak). For each route
// contentLiveFlipped marks, a dest server built by the real boot path
// (span sink: recordCanarySpans) serves one corpus hit and the route's
// canary bodies, error paths included, from the library with the core
// origin unreachable.
// Each call opens one eshu-api.content.local span labeled with the
// route, the library exports its postgres.query spans through dest's
// providers, the reader pool records its "content read" store spans
// (internal/storespans, through the request context), the native
// local_ok dispatch series counts the calls, and no
// contentCanaryValues value reaches a log line, a metric, or any span
// exported while the route served, the library's own RecordError spans
// included (store errors reach them bounded to a fixed message by
// core's connector). It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentFlippedTelemetryLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content telemetry proof needs a live database")
	}
	canary := recordCanarySpans(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	flipped := 0
	for _, c := range contentCorpora {
		if !contentLiveFlipped[c.route] {
			continue
		}
		flipped++
		t.Run(c.route, func(t *testing.T) {
			on := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, coreDown: true})
			earlier := canary.ended(t, on.rt.tel)
			before := contentSpanCounts(earlier, c.route)
			bodies := append([]string{firstContentCase(t, c, http.StatusOK).body}, c.canary...)
			recorder := &api.RecordingStoreSpans{}
			for _, body := range bodies {
				req := contentLivePost(c.route, body)
				req = req.WithContext(api.WithStoreSpanRecorder(req.Context(), recorder))
				if _, core, library := on.serve(req); core != 0 || library != 1 {
					t.Fatalf("POST %s %s: core %d library %d, want the library only", c.route, body, core, library)
				}
			}
			spans := canary.ended(t, on.rt.tel)
			after := contentSpanCounts(spans, c.route)
			// Every span exported while this route served, the library's
			// own included: its error paths call span.RecordError.
			window := spans[len(earlier):]
			if !strings.Contains(g6aSpanText(window), "exception.message=") {
				t.Errorf("no canary body took a store error path for %s: the RecordError spans went unscanned", c.route)
			}
			if got := after.local - before.local; got != len(bodies) {
				t.Errorf("eshu-api.content.local spans for %s = %d, want one per call (%d)", c.route, got, len(bodies))
			}
			if after.query <= before.query {
				t.Errorf("no library postgres.query span was exported for %s", c.route)
			}
			stored := 0
			for _, span := range recorder.Snapshot() {
				if span.Name == "content read" && span.System == api.StoreSystemPostgreSQL && span.Operation == api.StoreOpRead {
					stored++
				}
			}
			if stored == 0 {
				t.Errorf("the reader pool recorded no content read store span for %s: %+v", c.route, recorder.Snapshot())
			}
			metrics := on.metrics(t)
			if !strings.Contains(metrics, `eshu_api_dispatch_total{family="content",via="native",outcome="local_ok"}`) {
				t.Errorf("metrics lack the native local_ok series\n%s", metrics)
			}
			exported := g6aSpanText(window)
			for _, value := range contentCanaryValues {
				for sink, text := range map[string]string{"logs": on.logs.String(), "metrics": metrics, "spans": exported} {
					if strings.Contains(text, value) {
						t.Errorf("%s carry the request-body value %q\n%s", sink, value, text)
					}
				}
			}
		})
	}
	if flipped == 0 {
		t.Fatal("no content route is flipped: this proof covers nothing")
	}
}

// contentSpanCount is how many content lane spans one route has and
// how many library store-query spans exist overall.
type contentSpanCount struct{ local, query int }

// contentSpanCounts counts the eshu-api.content.local spans labeled
// with route and every library postgres.query span in spans.
func contentSpanCounts(spans tracetest.SpanStubs, route string) contentSpanCount {
	var n contentSpanCount
	for _, s := range spans {
		switch s.Name {
		case "eshu-api.content.local":
			for _, kv := range s.Attributes {
				if kv.Key == "eshu.content.route" && kv.Value.AsString() == route {
					n.local++
				}
			}
		case "postgres.query":
			n.query++
		}
	}
	return n
}
