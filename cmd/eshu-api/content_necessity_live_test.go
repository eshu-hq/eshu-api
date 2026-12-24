// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Request-time necessity and rerank equivalence for the content lane
// (epic eshu-hq/eshu-api#69 content section; arbiter addendum and
// ruling amendment on #69). Both run inside TestContentDifferentialLive
// over its seeded scratch database.

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// contentWithheldPiece is one manifest piece withheld from a role:
// probeName is how the probe names it.
type contentWithheldPiece struct {
	probeName string
	short     []coreserve.AdminMutationGrant
}

// contentWithheldPieces lists every column, function, and the schema
// USAGE, each with the manifest minus exactly that piece.
func contentWithheldPieces(t *testing.T) []contentWithheldPiece {
	t.Helper()
	grants := pgpools.ReadGrants()
	var out []contentWithheldPiece
	for _, g := range laneGrants(t, "content") {
		switch g.Kind {
		case coreserve.AdminMutationObjectTable:
			for _, column := range g.Columns {
				out = append(out, contentWithheldPiece{g.Table + "." + column + " SELECT", withoutColumn(grants, g.Table, coreserve.AdminMutationPrivilegeSelect, column)})
			}
		case coreserve.AdminMutationObjectFunction:
			out = append(out, contentWithheldPiece{"function " + g.Table, withoutGrantRow(grants, g)})
		case coreserve.AdminMutationObjectSchema:
			out = append(out, contentWithheldPiece{"schema " + g.Schema, withoutGrantRow(grants, g)})
		}
	}
	return out
}

// assertContentRequestNecessity withholds each piece in turn. The boot
// probe names it (so a flipped ON route answers the local 503), and with the
// probe bypassed a library over that role answers at least one corpus
// request 500 where the reference does not. Every other difference
// must be the best-effort snippet re-read of an unscoped files search
// (content_reader_search_snippets.go at the pin): 200 with
// match_snippet and match_line omitted. Withholding content must show
// that omission.
func assertContentRequestNecessity(t *testing.T, h *contentLive) {
	t.Helper()
	want := make([]contentAnswer, len(contentDifferentialCases))
	for i, tc := range contentDifferentialCases {
		want[i] = contentAnswerOf(serveContentLive(h.reference, contentLivePost(tc.path, tc.body)))
	}
	for _, piece := range contentWithheldPieces(t) {
		role := h.db.createLoginRole(t, "cq", piece.short)
		pool := h.rolePool(t, role)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		report, err := pgpools.ProbeRead(ctx, pool)
		cancel()
		if err != nil || report.Verdict != pgpools.VerdictIncompatible || !slices.Contains(report.Missing, piece.probeName) {
			t.Errorf("without %s: Probe = (%+v, %v), want incompatible naming it", piece.probeName, report, err)
		}
		library := libraryOver(t, pool, "hash")
		fatal, omitted := 0, 0
		for i, tc := range contentDifferentialCases {
			got := contentAnswerOf(serveContentLive(library, contentLivePost(tc.path, tc.body)))
			if diffContentAnswers(got, want[i]) == "" {
				continue
			}
			switch {
			case got.status == http.StatusInternalServerError && want[i].status != http.StatusInternalServerError:
				fatal++
			case tc.path == "/api/v0/content/files/search" && got.status == http.StatusOK && snippetsOmitted(got.body, want[i].body):
				omitted++
			default:
				t.Errorf("without %s: POST %s %s = %d %q, reference %d %q: want a 500 or the snippet omission",
					piece.probeName, tc.path, tc.body, got.status, got.body, want[i].status, want[i].body)
			}
		}
		if fatal == 0 {
			t.Errorf("without %s: no corpus request failed at request time (the corpus does not exercise it)", piece.probeName)
		}
		if piece.probeName == "content_files.content SELECT" && omitted == 0 {
			t.Errorf("without %s: the unscoped files search did not omit its snippets", piece.probeName)
		}
	}
}

// snippetsOmitted reports whether got equals want with match_snippet
// and match_line dropped from every result, and something was dropped.
func snippetsOmitted(got, want string) bool {
	var g, w map[string]any
	if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil {
		return false
	}
	results, _ := w["results"].([]any)
	dropped := false
	for _, r := range results {
		row, _ := r.(map[string]any)
		for _, key := range []string{"match_snippet", "match_line"} {
			if _, ok := row[key]; ok {
				delete(row, key)
				dropped = true
			}
		}
	}
	return dropped && reflect.DeepEqual(g, w)
}

// contentRerankCases are the rerank-sensitive requests: an entity and a
// file query whose weak match sorts first lexically, and a rank walk
// start.
var contentRerankCases = []struct{ path, body string }{
	{"/api/v0/content/entities/search", `{"query":"payment refund","repo_id":"repo-alpha","limit":5}`},
	{"/api/v0/content/files/search", `{"query":"payment refund","repo_id":"repo-alpha","limit":5}`},
	{"/api/v0/content/entities/search", `{"query":"payment refund","repo_id":"repo-alpha","limit":1,"rank_cursor":"start"}`},
}

// assertContentRerankEquivalence builds one library per embedder value.
// hash, local_hash, and auto_hash answer every rerank case and the
// rank-walk resume byte for byte alike, with the strong entity first.
// Unset answers lexical order and refuses rank_cursor as unsupported.
func assertContentRerankEquivalence(t *testing.T, h *contentLive) {
	t.Helper()
	pool := h.readerPool(t)
	answers := map[string][]contentAnswer{}
	for _, embedder := range []string{"hash", "local_hash", "auto_hash", ""} {
		library := libraryOver(t, pool, embedder)
		for _, tc := range contentRerankCases {
			answers[embedder] = append(answers[embedder], contentAnswerOf(serveContentLive(library, contentLivePost(tc.path, tc.body))))
		}
		if embedder == "" {
			continue
		}
		next := jsonPath(t, answers[embedder][2].body, "rank_walk", "next_cursor")
		resume := `{"query":"payment refund","repo_id":"repo-alpha","limit":1,"rank_cursor":"` + next + `"}`
		answers[embedder] = append(answers[embedder], contentAnswerOf(serveContentLive(library, contentLivePost("/api/v0/content/entities/search", resume))))
	}
	for _, embedder := range []string{"local_hash", "auto_hash"} {
		for i := range answers["hash"] {
			if d := diffContentAnswers(answers[embedder][i], answers["hash"][i]); d != "" {
				t.Errorf("embedder %s case %d differs from hash: %s", embedder, i, d)
			}
		}
	}
	if first := firstEntityID(t, answers["hash"][0].body); first != "content-entity-strong" {
		t.Errorf("hash entity order starts %q, want the hybrid rerank to lift content-entity-strong", first)
	}
	if first := firstEntityID(t, answers["hash"][3].body); first != "content-entity-weak" {
		t.Errorf("hash rank walk resume starts %q, want the second-ranked content-entity-weak", first)
	}
	if first := firstEntityID(t, answers[""][0].body); first != "content-entity-weak" || strings.Contains(answers[""][0].body, `"search_backend"`) {
		t.Errorf("unset entity search = %s, want lexical order with no hybrid marker", answers[""][0].body)
	}
	if got := answers[""][2]; got.status != http.StatusBadRequest || !strings.Contains(got.body, "rank_cursor_unsupported") {
		t.Errorf("unset rank walk = %d %s, want 400 rank_cursor_unsupported", got.status, got.body)
	}
}

// firstEntityID returns results[0].entity_id of a search body.
func firstEntityID(t *testing.T, body string) string {
	t.Helper()
	var resp struct {
		Results []struct {
			EntityID string `json:"entity_id"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil || len(resp.Results) == 0 {
		t.Fatalf("decode %s: %v", body, err)
	}
	return resp.Results[0].EntityID
}

// jsonPath returns the string at keys in body.
func jsonPath(t *testing.T, body string, keys ...string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	s, ok := v.(string)
	if !ok || s == "" {
		t.Fatalf("%s at %v missing in %s", strings.Join(keys, "."), keys, body)
	}
	return s
}
