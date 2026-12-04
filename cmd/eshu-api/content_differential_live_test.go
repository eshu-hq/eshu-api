// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// contentDifferentialCase is one request the differential replays on
// both sides; want pins the reference status so the corpus exercises
// real hits, not only matching errors.
type contentDifferentialCase struct {
	path, body string
	want       int
}

// contentDifferentialCases covers every content route: hits, misses,
// malformed bodies, line ranges, scoped and unscoped searches (the
// unscoped walks run the readiness functions as the role), and the
// trailing-slash twin core's own mux answers.
var contentDifferentialCases = []contentDifferentialCase{
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`, http.StatusOK},
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"missing.go"}`, http.StatusNotFound},
	{"/api/v0/content/files/read", `{"repo_id":"alpha","relative_path":"src/main.go"}`, http.StatusOK},
	{"/api/v0/content/files/read", `{"repo_id":"no-such-repo","relative_path":"src/main.go"}`, http.StatusNotFound},
	{"/api/v0/content/files/read", `{"repo_id":`, http.StatusBadRequest},
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha"}`, http.StatusBadRequest},
	{"/api/v0/content/files/read/", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`, 0},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":2,"end_line":5}`, http.StatusOK},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":0,"end_line":999}`, 0},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main"}`, http.StatusOK},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-missing"}`, http.StatusNotFound},
	{"/api/v0/content/files/search", `{"repo_id":"repo-alpha","pattern":"hello"}`, http.StatusOK},
	{"/api/v0/content/files/search", `{"pattern":"hello"}`, 0},
	{"/api/v0/content/files/search", `{"repo_id":"eshu/alpha","pattern":"hello"}`, http.StatusOK},
	{"/api/v0/content/files/search", `{"repo_id":"repo-alpha","pattern":"hello","limit":1}`, http.StatusOK},
	{"/api/v0/content/entities/search", `{"repo_id":"repo-alpha","pattern":"main"}`, http.StatusOK},
	{"/api/v0/content/entities/search", `{"pattern":"main"}`, 0},
	{"/api/v0/content/dockerfile-installs/search", `{"repo_id":"repo-alpha"}`, 0},
	{"/api/v0/content/dockerfile-installs/search", `{"package":"curl","repo_id":"repo-alpha"}`, http.StatusOK},
	{"/api/v0/content/dockerfile-installs/search", `{"package":"curl"}`, 0},
	{"/api/v0/content/php-config/search", `{"repo_id":"repo-alpha"}`, 0},
	{"/api/v0/content/php-config/search", `{"directive":"memory_limit","repo_id":"repo-alpha","limit":10}`, http.StatusOK},
	{"/api/v0/content/php-config/search", `{"directive":"memory_limit","limit":10}`, 0},
}

// TestContentDifferentialLive is the content lane's live differential
// harness proof (epic eshu-hq/eshu-api#69 content section; ruling on
// #69, comment 7397169629). The dest library mux the real boot path
// builds over a role holding exactly contentread.Grants answers every
// case with the same status, headers, and body (timing values
// normalized) as a reference library mux wired like core-api over the
// superuser pool, so the manifest is sufficient for the corpus. Across
// the match and 401 subtests the dest side appends no governance-audit
// row while the reference appends one denied read_authorization row per
// 401 (core-api audits the denial; the local lane does not). That count
// is an observation over this corpus, not the guarantee: the manifest
// role holds no INSERT, so even a wired appender would write nothing
// here. The wiring guarantee that the dest mux carries no audit
// appender is TestContentMuxDepsCarryNoResolverOrAudit.
// Withholding any one
// manifest piece is named by the boot probe and, with the probe
// bypassed, fails a corpus request with 500 (the unscoped files search
// snippet re-read only omits its snippets). Libraries built with hash,
// local_hash, and auto_hash answer rerank and rank_cursor requests
// alike; unset answers lexical order and refuses rank_cursor. Through
// the dest server
// with every flag on, no route is flipped yet (PR-1), so each content
// POST still forwards to core exactly once and answers what core
// answers. Leaves extend the corpus and add the zero-core-hit check for
// the routes they flip. It needs ESHU_TEST_PG_DSN naming a superuser on
// a throwaway cluster; the live-postgres-content CI job selects it by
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

	// The audit window opens before the match subtest and closes after
	// the 401 subtest, so both the served and the refused calls fall
	// inside it. referenceRows counts what the reference appends around
	// its own 401 calls; every other row in the window would be dest's.
	auditBefore := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
	refusedAuth := []string{"", "Bearer wrong"}
	referenceRows := 0

	t.Run("library matches the reference", func(t *testing.T) {
		for _, tc := range contentDifferentialCases {
			got := contentAnswerOf(serveContentLive(h.library, contentLivePost(tc.path, tc.body)))
			want := h.libraryDifferential(t, tc.path, tc.body)
			if tc.want != 0 && want.status != tc.want {
				t.Errorf("POST %s %s: reference = %d, want %d (the corpus must exercise this outcome)", tc.path, tc.body, want.status, tc.want)
			}
			t.Logf("POST %s %s -> %d (dest %d)", tc.path, tc.body, want.status, got.status)
		}
	})

	t.Run("library enforces the shared key", func(t *testing.T) {
		for _, auth := range refusedAuth {
			req := contentLivePost("/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`)
			req.Header.Del("Authorization")
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			rowsBefore := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
			want := contentAnswerOf(serveContentLive(h.reference, req.Clone(req.Context())))
			referenceRows += h.db.count(t, `SELECT count(*) FROM governance_audit_events`) - rowsBefore
			req = contentLivePost("/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`)
			req.Header.Del("Authorization")
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			got := contentAnswerOf(serveContentLive(h.library, req))
			if got.status != http.StatusUnauthorized || diffContentAnswers(got, want) != "" {
				t.Errorf("auth %q: dest %d, reference %d, diff %q: want the same 401", auth, got.status, want.status, diffContentAnswers(got, want))
			}
		}
	})

	t.Run("dest appends no audit row across the match and 401 subtests (wiring guarantee: TestContentMuxDepsCarryNoResolverOrAudit)", func(t *testing.T) {
		after := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
		// The reference rows prove the count sees an appended row.
		if referenceRows != len(refusedAuth) {
			t.Errorf("reference appended %d audit rows on %d 401s, want one each", referenceRows, len(refusedAuth))
		}
		if dest := after - auditBefore - referenceRows; dest != 0 {
			t.Errorf("governance audit rows %d -> %d with %d from the reference: dest appended %d, want 0", auditBefore, after, referenceRows, dest)
		}
	})

	t.Run("each withheld piece is named by the probe and fails a request", func(t *testing.T) {
		assertContentRequestNecessity(t, h)
	})

	t.Run("rerank and rank_cursor agree across enabled embedders", func(t *testing.T) {
		assertContentRerankEquivalence(t, h)
	})

	t.Run("unflipped routes keep the forward with every flag on", func(t *testing.T) {
		for _, tc := range contentDifferentialCases {
			if strings.HasSuffix(tc.path, "/") {
				continue
			}
			hits := h.coreHits.Load()
			got := contentAnswerOf(serveContentLive(h.server, contentLivePost(tc.path, tc.body)))
			want := contentAnswerOf(serveContentLive(h.reference, contentLivePost(tc.path, tc.body)))
			if n := h.coreHits.Load() - hits; n != 1 {
				t.Errorf("POST %s: %d core hits, want exactly the one forward (no leaf has flipped it)", tc.path, n)
			}
			if got.status != want.status || got.body != want.body {
				t.Errorf("POST %s %s: server %d %q, core %d %q", tc.path, tc.body, got.status, got.body, want.status, want.body)
			}
		}
	})
}
