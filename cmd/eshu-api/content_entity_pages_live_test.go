// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// contentEnvelopeAccept negotiates the library's response envelope.
const contentEnvelopeAccept = "application/eshu.envelope+json"

// contentPageWalk is one paged query: base is the request body without
// its closing brace, rows names the response's row list, and want is
// every entity id in keyset order across all pages.
type contentPageWalk struct {
	route, base, rows string
	want              []string
}

// contentPageWalks cover a page of one and a larger page, unscoped,
// scoped by name, and over two repositories.
var contentPageWalks = []contentPageWalk{
	{contentDockerfileInstallsPath, `{"package":"curl","limit":1`, "matches", []string{"df-curl-1", "df-curl-2", "df-curl-3", "df-curl-4", "df-curl-5"}},
	{contentDockerfileInstallsPath, `{"package":"curl","limit":2,"repo_ids":["repo-beta","alpha"]`, "matches", []string{"df-curl-1", "df-curl-2", "df-curl-3", "df-curl-4", "df-curl-5"}},
	{contentDockerfileInstallsPath, `{"package":"curl","limit":2,"repo_id":"alpha"`, "matches", []string{"df-curl-1", "df-curl-2", "df-curl-3"}},
	{contentPHPConfigPath, `{"directive":"memory_limit","limit":1`, "results", []string{"php-mem-1", "php-mem-2", "php-mem-3", "php-mem-4"}},
	{contentPHPConfigPath, `{"directive":"memory_limit","limit":2,"repo_id":"alpha"`, "results", []string{"php-mem-1", "php-mem-2", "php-mem-3"}},
	{contentPHPConfigPath, `{"mode":"php-fpm","limit":1`, "results", []string{"php-mode-fpm"}},
}

// TestContentEntityPagesLive is the paging and negotiation proof of the
// flipped dockerfile-installs and php-config searches (#400, #406),
// through dest servers built by the real boot path: following
// next_cursor page by page answers, on every page, the same status,
// headers, and body with the flag on (core unreachable) as the flag-off
// forward, with truncated true exactly while a next_cursor is present;
// a cursor presented to another query is refused alike on both sides;
// every corpus row agrees under the envelope Accept header too; and no
// resume cursor, in its opaque spelling, reaches a log line, a metric,
// or an exported span. It needs ESHU_TEST_PG_DSN naming a superuser on
// a throwaway cluster; the live-postgres-content CI job selects it by
// name and fails on a skip.
func TestContentEntityPagesLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content entity pages proof needs a live database")
	}
	canary := recordCanarySpans(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	flags := func(value string) map[string]string {
		return map[string]string{
			contentEmbedderEnv: "hash",
			api.ContentDockerfileInstallsSearchComputeEnvVar: value,
			api.ContentPHPConfigSearchComputeEnvVar:          value,
		}
	}
	off := h.dest(t, contentDestOptions{env: flags("false")})
	on := h.dest(t, contentDestOptions{env: flags("true"), coreDown: true})

	var cursors []string
	for _, walk := range contentPageWalks {
		cursors = append(cursors, assertContentPageWalk(t, off, on, h.reference, walk)...)
	}

	t.Run("a cursor does not carry to another query", func(t *testing.T) {
		dockerfile := firstContentCursor(t, on, contentPageWalks[0])
		php := firstContentCursor(t, on, contentPageWalks[3])
		for _, tc := range []struct{ route, body string }{
			{contentDockerfileInstallsPath, `{"package":"git","cursor":` + dockerfile + `}`},
			{contentDockerfileInstallsPath, `{"package":"curl","repo_id":"repo-alpha","cursor":` + dockerfile + `}`},
			{contentPHPConfigPath, `{"directive":"upload_max_filesize","cursor":` + php + `}`},
			{contentPHPConfigPath, `{"directive":"memory_limit","repo_id":"repo-alpha","cursor":` + php + `}`},
		} {
			assertContentSameAnswer(t, off, on, h.reference, tc.route, tc.body, "", http.StatusBadRequest)
		}
	})

	// Unpadded base64 is never 2049 bytes long, so that cursor is the
	// cap-length one plus one byte; without the cap it would be refused as
	// undecodable, so the refusal text is what pins the cap.
	t.Run("the php-config cursor cap is 2048 bytes", func(t *testing.T) {
		atCap := contentPHPLongCursor(2048)
		for _, tc := range []struct {
			cursor        string
			bytes, status int
			refusal       string
		}{
			{atCap, 2048, http.StatusOK, ""},
			{atCap + "a", 2049, http.StatusBadRequest, "cursor too long"},
			{contentPHPLongCursor(2050), 2050, http.StatusBadRequest, "cursor too long"},
		} {
			if len(tc.cursor) != tc.bytes {
				t.Fatalf("probe cursor is %d bytes, want %d", len(tc.cursor), tc.bytes)
			}
			got := assertContentSameAnswer(t, off, on, h.reference, contentPHPConfigPath,
				`{"directive":"memory_limit","cursor":"`+tc.cursor+`"}`, "", tc.status)
			if !strings.Contains(got.body, tc.refusal) {
				t.Errorf("%d-byte cursor: body %s, want %q", tc.bytes, got.body, tc.refusal)
			}
		}
	})

	t.Run("every corpus row agrees under the envelope Accept header", func(t *testing.T) {
		for _, c := range []contentOpCorpus{contentDockerfileInstallsCorpus, contentPHPConfigCorpus} {
			for _, tc := range c.cases {
				got := assertContentSameAnswer(t, off, on, h.reference, tc.path, tc.body, contentEnvelopeAccept, tc.want)
				if tc.want == http.StatusOK && !strings.Contains(got.body, `"truth":`) {
					t.Errorf("POST %s %s: body %s, want the envelope", tc.path, tc.body, got.body)
				}
			}
		}
	})

	t.Run("no resume cursor reaches logs, metrics, or spans", func(t *testing.T) {
		if len(cursors) == 0 {
			t.Fatal("the walks produced no cursor to scan for")
		}
		spans := g6aSpanText(canary.ended(t, on.rt.tel))
		for _, cursor := range cursors {
			opaque := strings.Trim(cursor, `"`)
			var object struct {
				Basis string `json:"basis"`
			}
			if json.Unmarshal([]byte(cursor), &object) == nil && object.Basis != "" {
				opaque = object.Basis
			}
			for sink, text := range map[string]string{"logs": on.logs.String(), "metrics": on.metrics(t), "spans": spans} {
				if strings.Contains(text, opaque) {
					t.Errorf("%s carry the resume cursor %q", sink, opaque)
				}
			}
		}
	})
}

// assertContentSameAnswer posts body to path on flag-off, flag-on, and
// reference sides, asserts fail-closed 503 unconfigured on flag-off with
// zero core calls, and requires the flag-on answer (zero core calls) to
// equal the reference mux on status, headers, and body.
func assertContentSameAnswer(t *testing.T, off, on *contentDest, reference http.Handler, path, body, accept string, status int) contentAnswer {
	t.Helper()
	makeReq := func() *http.Request {
		req := contentLivePost(path, body)
		req.Header.Set("X-Correlation-ID", contentDestCorrelationID)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		return req
	}
	want := contentAnswerOf(serveContentLive(coreAPIChain(reference, api.DefaultV0Sunset), makeReq()))
	offGot, offCore, offLib := off.serve(makeReq())
	got, onCore, _ := on.serve(makeReq())
	if offGot.status != http.StatusServiceUnavailable || offCore != 0 || offLib != 0 {
		t.Errorf("OFF POST %s %s = %d (core %d lib %d), want 503/0/0", path, body, offGot.status, offCore, offLib)
	}
	if onCore != 0 {
		t.Errorf("ON POST %s %s: core hits %d, want 0", path, body, onCore)
	}
	if d := diffContentAnswers(got, want); d != "" || got.status != status {
		t.Errorf("POST %s %s Accept %q = %d, want %d and reference answer: %s", path, body, accept, got.status, status, d)
	}
	return got
}

// contentPage is the part of a page the walk reads.
type contentPage struct {
	Truncated  bool             `json:"truncated"`
	NextCursor json.RawMessage  `json:"next_cursor"`
	Matches    []contentPageRow `json:"matches"`
	Results    []contentPageRow `json:"results"`
}

// contentPageRow is one row's identity.
type contentPageRow struct {
	EntityID string `json:"entity_id"`
}

// assertContentPageWalk follows walk to its last page on both sides and
// returns the cursors it used.
func assertContentPageWalk(t *testing.T, off, on *contentDest, reference http.Handler, walk contentPageWalk) []string {
	t.Helper()
	var ids, cursors []string
	body := walk.base + `}`
	for range len(walk.want) + 1 {
		got := assertContentSameAnswer(t, off, on, reference, walk.route, body, "", http.StatusOK)
		var page contentPage
		if err := json.Unmarshal([]byte(got.body), &page); err != nil {
			t.Fatalf("POST %s %s: %v in %s", walk.route, body, err, got.body)
		}
		rows := page.Matches
		if walk.rows == "results" {
			rows = page.Results
		}
		for _, row := range rows {
			ids = append(ids, row.EntityID)
		}
		if page.Truncated != (len(page.NextCursor) > 0) {
			t.Errorf("POST %s %s: truncated %v with next_cursor %s", walk.route, body, page.Truncated, page.NextCursor)
		}
		if len(page.NextCursor) == 0 {
			break
		}
		cursors = append(cursors, string(page.NextCursor))
		body = walk.base + `,"cursor":` + string(page.NextCursor) + `}`
	}
	if !slices.Equal(ids, walk.want) {
		t.Errorf("walk %s %s}: rows %v, want %v", walk.route, walk.base, ids, walk.want)
	}
	return cursors
}

// firstContentCursor is the raw next_cursor of walk's first page.
func firstContentCursor(t *testing.T, d *contentDest, walk contentPageWalk) string {
	t.Helper()
	got, _, _ := d.serve(contentLivePost(walk.route, walk.base+`}`))
	var page contentPage
	if err := json.Unmarshal([]byte(got.body), &page); err != nil || len(page.NextCursor) == 0 {
		t.Fatalf("POST %s %s}: no next_cursor in %d %s (%v)", walk.route, walk.base, got.status, got.body, err)
	}
	return string(page.NextCursor)
}
