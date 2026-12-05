// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// searchOverflowNumber is a request integer past int4, the one the
// entities corpus carries as a cursor start_line canary.
const searchOverflowNumber = "4242424343"

// searchOverflowExponent is the number as a float64 prints it, the form a
// sink holds when the value was decoded into any before being formatted.
const searchOverflowExponent = "4.242424343e+09"

// searchStoreErrorEvent names the bounded connector's log record. From
// coreserve v0.8.2 its error attribute withholds the driver text of data
// exceptions and of client-side encoding failures.
const searchStoreErrorEvent = "postgres.store.error"

// TestContentSearchCursorOverflowLive proves a request integer past
// int4 never fails driver encoding on the files and entities searches,
// so neither writes a store-error record for it (dockerfile-installs and
// php-config do: TestContentOverflowStoreRecordLive). The files search
// refuses a cursor start_line with 400 before any statement, the entities search
// clamps it to the int32 range (the pinned library's
// saturateCursorStartLine), and limit and offset are bounded in Go. Each
// request answers the same flag off and flag on; flag on, none writes a
// postgres.store.error record and the number reaches no dest log line,
// slog.Default line, metric, or exported span, as an integer or in
// exponent form; sinks are scanned as raw text, never decoded, and each
// span window must hold the call's own eshu-api.content.local span. A
// NUL byte then makes the same server write that record, so its absence
// above is not a blind sink. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres-content CI job
// selects it by name and fails on a skip.
func TestContentSearchCursorOverflowLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content search cursor overflow needs a live database")
	}
	canary := recordCanarySpans(t)
	defaultLog := captureDefaultLog(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	sides := newContentSearchSides(t, h, "hash")

	cursor := func(startLine string) string {
		return `{"query":"canary-selector-3a7c","cursor":{"repo_id":"repo-search","relative_path":"search/a.txt","start_line":` +
			startLine + `,"entity_id":"e"}}`
	}
	for _, c := range []struct {
		route  string
		bodies []string
		status []int
	}{
		{
			contentFilesSearchPrefix,
			[]string{
				cursor(searchOverflowNumber), cursor("-" + searchOverflowNumber),
				`{"query":"canary-selector-3a7c","limit":` + searchOverflowNumber + `}`,
				`{"query":"canary-selector-3a7c","offset":` + searchOverflowNumber + `}`,
				`{"query":"canary-selector-3a7c","budget_ms":` + searchOverflowNumber + `}`,
			},
			[]int{http.StatusBadRequest, http.StatusBadRequest, http.StatusOK, http.StatusBadRequest, http.StatusBadRequest},
		},
		{
			contentEntitiesSearchPrefix,
			[]string{
				cursor(searchOverflowNumber), cursor("-" + searchOverflowNumber),
				`{"query":"canary-selector-3a7c","limit":` + searchOverflowNumber + `}`,
				`{"query":"canary-selector-3a7c","offset":` + searchOverflowNumber + `}`,
				`{"repo_id":"repo-search","query":"canary-selector-3a7c","limit":` + searchOverflowNumber + `,"rank_cursor":"start"}`,
			},
			[]int{http.StatusOK, http.StatusOK, http.StatusOK, http.StatusBadRequest, http.StatusOK},
		},
	} {
		t.Run(c.route, func(t *testing.T) {
			on := sides.on[c.route]
			for i, body := range c.bodies {
				sides.same(t, c.route, body, "", c.status[i])
				before := len(sides.ended(t, canary))
				logBefore := defaultLog.Len()
				on.serve(contentLivePost(c.route, body))
				window := sides.ended(t, canary)[before:]
				if got := contentSpanCounts(window, c.route).local; got != 1 {
					t.Errorf("POST %s %s: %d eshu-api.content.local spans in the scanned window, want 1", c.route, body, got)
				}
				spans := g6aSpanText(window)
				sinks := map[string]string{
					"dest log": on.logs.String(), "default log": defaultLog.String()[logBefore:],
					"metrics": on.metrics(t), "spans": spans,
				}
				for sink, text := range sinks {
					if strings.Contains(text, searchOverflowNumber) || strings.Contains(text, searchOverflowExponent) ||
						strings.Contains(text, searchStoreErrorEvent) {
						t.Errorf("POST %s %s: %s carries the number or a store-error record\n%s", c.route, body, sink, text)
					}
				}
			}

			on.serve(contentLivePost(c.route, `{"query":"zebra\u0000"}`))
			if !strings.Contains(on.logs.String(), searchStoreErrorEvent) {
				t.Errorf("POST %s with a NUL byte wrote no %s record: the absence checks above prove nothing\n%s", c.route, searchStoreErrorEvent, on.logs)
			}
		})
	}
}

// ended flushes every flag-on dest's providers and returns every span
// recorded so far. Each boot sets the otel global tracer provider and the
// lane span takes it at call time, so one route's span can sit in the
// batcher of another dest, the last one booted.
func (s *contentSearchSides) ended(t *testing.T, canary *spanCanary) tracetest.SpanStubs {
	t.Helper()
	var spans tracetest.SpanStubs
	for _, on := range s.on {
		spans = canary.ended(t, on.rt.tel)
	}
	return spans
}
