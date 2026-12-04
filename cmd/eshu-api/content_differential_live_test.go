// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// contentRefusedAuth are the Authorization values both sides refuse:
// none and a wrong bearer.
var contentRefusedAuth = []string{"", "Bearer wrong"}

// contentRefusedPost is one POST of tc carrying auth (none when empty)
// instead of the shared key.
func contentRefusedPost(tc contentDifferentialCase, auth string) *http.Request {
	req := contentLivePost(tc.path, tc.body)
	req.Header.Del("Authorization")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

// TestContentDifferentialLive is the content lane's live differential
// harness proof (epic eshu-hq/eshu-api#69 content section; ruling on
// #69, comment 7397169629). The dest library mux the real boot path
// builds over a role holding exactly contentread.Grants answers every
// corpus row (content_corpus_*_test.go, one file per operation) with
// the same status, headers, and body (timing values normalized) as a
// reference library mux wired like core-api over the superuser pool,
// so the manifest is sufficient for the corpus, and again with the
// envelope Accept. The audit subtest opens
// its own window over the whole corpus and the refused calls: the dest
// side appends no governance-audit row while the reference appends one
// denied read_authorization row per 401 (core-api audits the denial;
// the local lane does not). That count is an observation over this
// corpus, not the guarantee: the manifest role holds no INSERT, so even
// a wired appender would write nothing here. The wiring guarantee that
// the dest mux carries no audit appender is
// TestContentMuxDepsCarryNoResolverOrAudit. Withholding any one
// manifest piece is named by the boot probe and, with the probe
// bypassed, fails a corpus request with 500 (the unscoped files search
// snippet re-read only omits its snippets). Libraries built with hash,
// local_hash, and auto_hash answer rerank and rank_cursor requests
// alike; unset answers lexical order and refuses rank_cursor. Through
// the dest server with every flag on, a route flipped in
// contentLiveFlipped answers from the library with zero core hits and
// every other route forwards to core exactly once; both answer what
// core answers. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the live-postgres-content CI job selects it by
// name and fails on a skip.
func TestContentDifferentialLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content differential needs a live database")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	if h.library == nil || !strings.Contains(h.logs.String(), `"library_ready":true`) {
		t.Fatalf("the real boot path did not build the library over the manifest role:\n%s", h.logs.String())
	}

	t.Run("library matches the reference", func(t *testing.T) {
		for _, tc := range contentDifferentialCases {
			got := contentAnswerOf(serveContentLive(h.library, contentLivePost(tc.path, tc.body)))
			want := h.libraryDifferential(t, tc.path, tc.body)
			if want.status != tc.want {
				t.Errorf("POST %s %s: reference = %d, want %d (the corpus must exercise this outcome)", tc.path, tc.body, want.status, tc.want)
			}
			t.Logf("POST %s %s -> %d (dest %d)", tc.path, tc.body, want.status, got.status)
		}
	})

	t.Run("library matches the reference with the envelope Accept", func(t *testing.T) {
		for _, c := range contentCorpora {
			if contentLiveFlipped[c.route] {
				contentEnvelopeRows(t, c) // fails when a status the route owes has no row
			}
		}
		for _, tc := range contentDifferentialCases {
			want := h.envelopedDifferential(t, tc)
			if want.status != tc.want {
				t.Errorf("POST %s %s with the envelope Accept: reference = %d, want %d", tc.path, tc.body, want.status, tc.want)
			}
			if contentLiveFlipped[contentCaseRoute(tc)] {
				plain := contentAnswerOf(serveContentLive(h.reference, contentLivePost(tc.path, tc.body)))
				assertContentEnvelopeShape(t, tc, want, plain)
			}
		}
	})

	t.Run("library enforces the shared key on every route", func(t *testing.T) {
		for _, c := range contentCorpora {
			for _, auth := range contentRefusedAuth {
				want := contentAnswerOf(serveContentLive(h.reference, contentRefusedPost(c.cases[0], auth)))
				got := contentAnswerOf(serveContentLive(h.library, contentRefusedPost(c.cases[0], auth)))
				if got.status != http.StatusUnauthorized || diffContentAnswers(got, want) != "" {
					t.Errorf("%s auth %q: dest %d, reference %d, diff %q: want the same 401", c.route, auth, got.status, want.status, diffContentAnswers(got, want))
				}
			}
		}
	})

	t.Run("dest appends no audit row on served and refused calls (wiring guarantee: TestContentMuxDepsCarryNoResolverOrAudit)", func(t *testing.T) {
		// One window over the whole corpus and the refused calls on the
		// dest library; the reference's own 401s run inside it too and
		// are counted apart, so the count is shown to see a row.
		before := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
		referenceRows := 0
		for _, tc := range contentDifferentialCases {
			serveContentLive(h.library, contentLivePost(tc.path, tc.body))
		}
		refused := contentFilesReadCorpus.cases[0]
		for _, auth := range contentRefusedAuth {
			serveContentLive(h.library, contentRefusedPost(refused, auth))
			rowsBefore := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
			serveContentLive(h.reference, contentRefusedPost(refused, auth))
			referenceRows += h.db.count(t, `SELECT count(*) FROM governance_audit_events`) - rowsBefore
		}
		after := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
		if referenceRows != len(contentRefusedAuth) {
			t.Errorf("reference appended %d audit rows on %d 401s, want one each", referenceRows, len(contentRefusedAuth))
		}
		if dest := after - before - referenceRows; dest != 0 {
			t.Errorf("governance audit rows %d -> %d with %d from the reference: dest appended %d, want 0", before, after, referenceRows, dest)
		}
	})

	t.Run("each withheld piece is named by the probe and fails a request", func(t *testing.T) {
		assertContentRequestNecessity(t, h)
	})

	t.Run("rerank and rank_cursor agree across enabled embedders", func(t *testing.T) {
		assertContentRerankEquivalence(t, h)
	})

	t.Run("every flag on: flipped routes serve locally, unflipped routes forward", func(t *testing.T) {
		for _, tc := range contentDifferentialCases {
			hits := h.coreHits.Load()
			got := contentAnswerOf(serveContentLive(h.server, contentLivePost(tc.path, tc.body)))
			n := h.coreHits.Load() - hits
			want := contentAnswerOf(serveContentLive(h.reference, contentLivePost(tc.path, tc.body)))
			if contentLiveFlipped[contentCaseRoute(tc)] {
				if n != 0 {
					t.Errorf("POST %s: %d core hits, want 0 (the route is flipped)", tc.path, n)
				}
			} else if n != 1 {
				t.Errorf("POST %s: %d core hits, want exactly the one forward (no leaf has flipped it)", tc.path, n)
			}
			if got.status != tc.want || got.status != want.status || got.body != want.body {
				t.Errorf("POST %s %s: server %d %q, core %d %q, want %d", tc.path, tc.body, got.status, got.body, want.status, want.body, tc.want)
			}
		}
		// Subtree spellings of a flipped route reach the lane through
		// the twin pattern; it answers core's 404 with no core hit.
		for _, c := range contentCorpora {
			if !contentLiveFlipped[c.route] {
				continue
			}
			for _, path := range contentSubtreePaths(c.route) {
				hits := h.coreHits.Load()
				got := contentAnswerOf(serveContentLive(h.server, contentLivePost(path, c.cases[0].body)))
				want := contentAnswerOf(serveContentLive(h.reference, contentLivePost(path, c.cases[0].body)))
				if n := h.coreHits.Load() - hits; n != 0 || got.status != http.StatusNotFound || got.status != want.status || got.body != want.body {
					t.Errorf("POST %s: %d core hits, server %d %q, core %d %q; want core's 404 locally", path, n, got.status, got.body, want.status, want.body)
				}
			}
		}
	})
}
