// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// The rank_cursor walk of the flipped entity search (#402) over a
// repository with more matches than the 200-row window: start, resume,
// cursors crossing the flag, and the 409 when the window changes. Its
// own database: the static corpus never sees these rows.

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// contentRankRows is the seeded match count: ten past the window.
const contentRankRows = 210

// contentRankPage is the decoded part of a ranked or offset page the
// walk assertions read.
type contentRankPage struct {
	Results []struct {
		EntityID string `json:"entity_id"`
	} `json:"results"`
	Truncated bool `json:"truncated"`
	RankWalk  struct {
		NextCursor       string `json:"next_cursor"`
		Order            string `json:"order"`
		Position         int    `json:"position"`
		WindowRows       int    `json:"window_rows"`
		WindowEnd        bool   `json:"window_end"`
		LexicalTruncated bool   `json:"lexical_truncated"`
	} `json:"rank_walk"`
}

// decodeContentRankPage decodes body.
func decodeContentRankPage(t *testing.T, body string) contentRankPage {
	t.Helper()
	var page contentRankPage
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return page
}

// seedContentRankRows plants contentRankRows entities of one file in
// repo-rank, all matching "rankwalk", with varying term counts so the
// hybrid order differs from the lexical one.
func seedContentRankRows(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line,
    language, source_cache, metadata, indexed_at)
SELECT 'rank-' || to_char(n, 'FM000'), 'repo-rank', 'rank/f.go', 'function', 'fn' || n, n, n, 'go',
       repeat('rankwalk ', 1 + (n % 7)) || repeat('filler ', n % 11) || n, '{}'::jsonb, now()
FROM generate_series(1, `+strconv.Itoa(contentRankRows)+`) AS n`)
}

// rankBody is one ranked request over repo-rank.
func rankBody(cursor string) string {
	return `{"repo_id":"repo-rank","query":"rankwalk","limit":50,"rank_cursor":"` + cursor + `"}`
}

// TestContentSearchRankWalkLive walks the whole ranked window through
// the dest server, alternating flag off (core's answer, relayed) and
// flag on (local, core unreachable) so every cursor is minted on one
// side and resumed on the other. Each page is first proven equal on
// both sides and the reference. The walk serves exactly the first 200
// lexical rows once each and reports lexical_truncated. A change inside
// the window answers 409 basis_changed on every side, plain and
// enveloped; a change past the window leaves the cursor valid. Offset
// paging over the same rows truncates and resumes the same way on both
// sides. With no embedder both sides answer lexical order and refuse the
// walk. It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway
// cluster; the live-postgres-content CI job selects it by name and
// fails on a skip.
func TestContentSearchRankWalkLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content rank walk needs a live database")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	seedContentRankRows(t, h.db)
	sides := newContentSearchSides(t, h, "hash")
	route := contentEntitiesSearchPrefix
	page := func(cursor string, want int) contentAnswer {
		t.Helper()
		return sides.same(t, route, rankBody(cursor), "", want)
	}

	t.Run("start and resume walk the window once, cursors crossing the flag", func(t *testing.T) {
		seen := map[string]bool{}
		cursor, pages := "start", 0
		for cursor != "" {
			// Both sides must mint the same cursor (page asserts equal
			// bodies); alternate issuing on reference vs ON standalone.
			sideHandler := sides.on[route].handler
			if pages%2 == 0 {
				sideHandler = coreAPIChain(h.reference, api.DefaultV0Sunset)
			}
			agreed := page(cursor, http.StatusOK)
			req := contentLivePost(route, rankBody(cursor))
			req.Header.Set("X-Correlation-ID", contentDestCorrelationID)
			alone := contentAnswerOf(serveContentLive(sideHandler, req))
			if alone.body != agreed.body {
				t.Fatalf("page %d: %s, want %s", pages, alone.body, agreed.body)
			}
			got := decodeContentRankPage(t, alone.body)
			if got.RankWalk.WindowRows != 200 || !got.RankWalk.LexicalTruncated || got.RankWalk.Order != "hybrid" || !got.Truncated {
				t.Fatalf("page %d walk %+v truncated %v: want a truncated 200-row hybrid window", pages, got.RankWalk, got.Truncated)
			}
			for _, r := range got.Results {
				if seen[r.EntityID] || r.EntityID > "rank-200" {
					t.Fatalf("page %d serves %s twice or past the window", pages, r.EntityID)
				}
				seen[r.EntityID] = true
			}
			cursor, pages = got.RankWalk.NextCursor, pages+1
			if (cursor == "") != got.RankWalk.WindowEnd || pages > 4 {
				t.Fatalf("page %d: next cursor %q window_end %v", pages, cursor, got.RankWalk.WindowEnd)
			}
		}
		if len(seen) != 200 || pages != 4 {
			t.Fatalf("walk served %d rows in %d pages, want 200 in 4", len(seen), pages)
		}
	})

	t.Run("a change past the window keeps the cursor; a change inside it answers 409", func(t *testing.T) {
		next := decodeContentRankPage(t, page("start", http.StatusOK).body).RankWalk.NextCursor
		second := page(next, http.StatusOK)
		h.db.exec(t, `UPDATE content_entities SET source_cache = source_cache || ' edited' WHERE entity_id = 'rank-209'`)
		if got := page(next, http.StatusOK); got.body != second.body {
			t.Errorf("after an edit past the window the page changed: %s", got.body)
		}
		h.db.exec(t, `UPDATE content_entities SET source_cache = source_cache || ' edited' WHERE entity_id = 'rank-007'`)
		for _, accept := range []string{"", contentSearchEnvelopeAccept} {
			got := sides.same(t, route, rankBody(next), accept, http.StatusConflict)
			if !strings.Contains(got.body, "basis_changed") {
				t.Errorf("accept %q: %s, want basis_changed", accept, got.body)
			}
			// The window 409 negotiates like the other rank refusals.
			if enveloped := strings.Contains(got.body, `"error":{"code":"rank_cursor_basis_mismatch"`); enveloped != (accept != "") {
				t.Errorf("accept %q: %s, want the envelope only when asked", accept, got.body)
			}
		}
		if got := decodeContentRankPage(t, page("start", http.StatusOK).body); got.RankWalk.NextCursor == next {
			t.Error("a restarted walk minted the refused cursor again")
		}
	})

	t.Run("rerank off answers lexical order and refuses the walk alike", func(t *testing.T) {
		assertContentSearchRerankOff(t, base, sides)
	})

	t.Run("offset paging truncates and resumes alike", func(t *testing.T) {
		for _, c := range []struct {
			body      string
			rows      int
			truncated bool
		}{
			{`{"repo_id":"repo-rank","query":"rankwalk","limit":201}`, 200, true},
			{`{"repo_id":"repo-rank","query":"rankwalk","limit":200,"offset":200}`, 10, false},
			{`{"query":"rankwalk","limit":201}`, 200, true},
			{`{"query":"rankwalk","limit":200,"offset":200}`, 10, false},
		} {
			got := decodeContentRankPage(t, sides.same(t, route, c.body, "", http.StatusOK).body)
			if len(got.Results) != c.rows || got.Truncated != c.truncated {
				t.Errorf("%s: %d rows truncated %v, want %d and %v", c.body, len(got.Results), got.Truncated, c.rows, c.truncated)
			}
		}
	})
}

// assertContentSearchRerankOff boots a second database with no local
// embedder: scoped files and entities searches answer the same lexical
// page flag off and flag on, without the hybrid marker reranked carries,
// and rank_cursor is the same 400 rank_cursor_unsupported.
func assertContentSearchRerankOff(t *testing.T, base string, reranked *contentSearchSides) {
	t.Helper()
	plain := newContentLive(t, base, contentBootEnv(nil))
	seedContentRankRows(t, plain.db)
	sides := newContentSearchSides(t, plain, "")
	const hybrid = `"search_backend":"hybrid"`
	for _, c := range []struct{ route, body string }{
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-rank","query":"rankwalk","limit":50}`},
		{contentFilesSearchPrefix, `{"repo_id":"repo-alpha","query":"payment refund"}`},
	} {
		off := sides.same(t, c.route, c.body, "", http.StatusOK)
		if strings.Contains(off.body, hybrid) {
			t.Errorf("POST %s %s with no embedder = %s, want no hybrid marker", c.route, c.body, off.body)
		}
	}
	on := reranked.same(t, contentEntitiesSearchPrefix, `{"repo_id":"repo-rank","query":"rankwalk","limit":50}`, "", http.StatusOK)
	if !strings.Contains(on.body, hybrid) {
		t.Errorf("reranked entity search = %s, want the hybrid marker", on.body)
	}
	got := sides.same(t, contentEntitiesSearchPrefix, rankBody("start"), "", http.StatusBadRequest)
	if !strings.Contains(got.body, "rank_cursor_unsupported") {
		t.Errorf("rank walk with no embedder = %s, want rank_cursor_unsupported", got.body)
	}
}
