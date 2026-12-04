// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// searchOverflowNumber is a request integer past int4.
const searchOverflowNumber = "4242424242"

// searchOverflowExponent is the number as a float64 prints it, the form a
// sink holds when the value was decoded into any before being formatted.
const searchOverflowExponent = "4.242424242e+09"

// searchStoreErrorEvent names the bounded connector's log record, which
// carries raw driver text.
const searchStoreErrorEvent = "postgres.store.error"

// TestContentSearchCursorOverflowLive proves neither flipped search
// shares the content lane's past-int4 log leak: a request integer past
// int4 never fails driver encoding there. The files search refuses a
// cursor start_line with 400 before any statement, the entities search
// clamps it to the int32 range (the pinned library's
// saturateCursorStartLine), and limit and offset are bounded in Go. Each
// request answers the same flag off and flag on; flag on, none writes a
// postgres.store.error record and the number reaches no log line, metric,
// or exported span, as an integer or in exponent form; sinks are scanned
// as raw text, never decoded. A NUL byte then makes the same server write that
// record, so its absence above is not a blind sink. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentSearchCursorOverflowLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content search cursor overflow needs a live database")
	}
	canary := recordCanarySpans(t)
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
				before := len(canary.ended(t, on.rt.tel))
				on.serve(contentLivePost(c.route, body))
				spans := g6aSpanText(canary.ended(t, on.rt.tel)[before:])
				for sink, text := range map[string]string{"log": on.logs.String(), "metrics": on.metrics(t), "spans": spans} {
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
