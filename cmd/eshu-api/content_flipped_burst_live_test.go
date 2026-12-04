// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// contentBurstWorkers is the number of concurrent callers in the burst.
const contentBurstWorkers = 16

// contentBurstRow is one request of the burst with the answer the
// flag-off forward gave it.
type contentBurstRow struct {
	tc   contentDifferentialCase
	post func(path, body string) *http.Request
	want contentAnswer
}

// assertContentConcurrentBurst turns every flipped route on in one
// server (core unreachable, reader pool at its default ceiling) and has
// contentBurstWorkers callers replay every flipped corpus row, plain and
// enveloped, at once. Each starts at a different row, so the routes
// overlap. Every answer must match the forward's, taken serially; the
// run under -race is the data-race proof for the lane.
func assertContentConcurrentBurst(t *testing.T, h *contentLive) {
	t.Helper()
	offEnv := map[string]string{contentEmbedderEnv: "hash"}
	onEnv := map[string]string{contentEmbedderEnv: "hash"}
	for _, c := range contentCorpora {
		if contentLiveFlipped[c.route] {
			offEnv[contentFlagOf(c.route)] = "false"
			onEnv[contentFlagOf(c.route)] = "true"
		}
	}
	off := h.dest(t, contentDestOptions{env: offEnv})
	on := h.dest(t, contentDestOptions{env: onEnv, coreDown: true})
	if on.library == nil || on.rt.db == nil {
		t.Fatalf("the burst server built no library: %s", on.logs)
	}
	var rows []contentBurstRow
	for _, tc := range contentDifferentialCases {
		if !contentLiveFlipped[contentCaseRoute(tc)] {
			continue
		}
		for _, post := range []func(path, body string) *http.Request{contentLivePost, contentEnvelopePost} {
			want, _, _ := off.serve(post(tc.path, tc.body))
			if want.status != tc.want {
				t.Fatalf("forward POST %s %s = %d, want %d", tc.path, tc.body, want.status, tc.want)
			}
			rows = append(rows, contentBurstRow{tc: tc, post: post, want: want})
		}
	}
	before := on.rt.db.Stats()
	if before.MaxOpenConnections != contentread.DefaultMaxConns {
		t.Fatalf("reader pool ceiling = %d, want the default %d", before.MaxOpenConnections, contentread.DefaultMaxConns)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for worker := range contentBurstWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range rows {
				row := rows[(i+worker*len(rows)/contentBurstWorkers)%len(rows)]
				// Not on.serve: its hit deltas are only meaningful for
				// one caller at a time; the totals are checked below.
				req := row.post(row.tc.path, row.tc.body)
				req.Header.Set("X-Correlation-ID", contentDestCorrelationID)
				got := contentAnswerOf(serveContentLive(on.handler, req))
				if d := diffContentAnswers(got, row.want); d != "" {
					t.Errorf("concurrent POST %s %s (Accept %q) = %d, differs from the forward's %d: %s",
						row.tc.path, row.tc.body, req.Header.Get("Accept"), got.status, row.want.status, d)
				}
			}
		}()
	}
	close(start)
	wg.Wait()

	sent := int32(contentBurstWorkers * len(rows))
	if core, library := on.coreHits.Load(), on.libraryHits.Load(); core != 0 || library != sent {
		t.Errorf("burst of %d: core %d library %d, want the library only", sent, core, library)
	}
	// Callers outnumber the pool, so a burst that never waited did not
	// run concurrently.
	waits := on.rt.db.Stats().WaitCount - before.WaitCount
	if waits == 0 {
		t.Errorf("burst of %d on %d connections never waited for one: the calls did not overlap", sent, before.MaxOpenConnections)
	}
	t.Logf("burst: %d requests, %d callers, %d connections, %d pool waits", sent, contentBurstWorkers, before.MaxOpenConnections, waits)
}
