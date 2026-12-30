// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func itoa(n int) string { return strconv.Itoa(n) }

// Repositories L4 content-B differential parity, content
// (#261), coverage (#263), and stats (#265) (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L4): each flipped route's flag-ON answer must be
// byte-identical to the pinned coreserve library mux served
// standalone and to the flag-OFF answer relayed from a core
// origin running that same mux. The muxes run over the L4
// content-B seed (content bytes with the truncation boundary,
// coverage aggregates, entity rows, refs) and the shaped
// graph, so the byte envelope, the content-first coverage
// read, and the bounded stats read exercise the pin's own
// handler paths on both legs. The seed is fixed at build, so
// every byte compares exactly with no clock normalization,
// including both Accept shapes, trailing-slash twins, the v1
// alias, and the flipped-subtree garbage the local lane 404s
// exactly as the core forward does. Dead-DB,
// failure-injection (timeouts, 499 cancel), and readiness
// shapes live in the zero suite. Scoped-class denial shapes
// are proven by ON-relay vs OFF-relay equality.

// mustRepositoriesContentBHandler builds a fresh flag-ON
// db-ready dest server over the L4 content-B seed for
// validity spot checks.
func mustRepositoriesContentBHandler(t *testing.T) http.Handler {
	t.Helper()
	_, handler, _ := repositoriesL1Server(t, repositoriesContentBMux(t, repositoriesContentBSeed()), true)
	return handler
}

// repositoriesContentInputs is the #261 corpus: the text,
// binary, and boundary file reads, the missing/unknown path
// shapes, the ref verdict vocabulary (indexed, stale branch,
// stale tag, unknown, ref-less), the selector reads (unknown,
// ambiguous, unknown-canonical, catalog, graph), Accepts, and
// the spelling twins.
var repositoriesContentInputs = []repositoriesParityInput{
	{"default text", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", ""},
	{"default text envelope", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", EnvelopeMIME},
	{"second file", "/api/v0/repositories/repo-current/content?path=cmd/api/server.go", ""},
	{"binary", "/api/v0/repositories/repo-current/content?path=bin/blob.bin", ""},
	{"huge", "/api/v0/repositories/repo-current/content?path=data/huge.txt", ""},
	{"exact cap", "/api/v0/repositories/repo-current/content?path=data/exact.txt", ""},
	{"multibyte boundary", "/api/v0/repositories/repo-current/content?path=data/multi.txt", ""},
	{"missing path", "/api/v0/repositories/repo-current/content", ""},
	{"unknown path", "/api/v0/repositories/repo-current/content?path=nope", ""},
	{"indexed ref", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go&ref=" + repositoriesContentCurSHA, ""},
	{"stale branch ref", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go&ref=" + repositoriesContentStaleName, ""},
	{"stale tag ref", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go&ref=v1.0", ""},
	{"unknown ref", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go&ref=nosuchref", ""},
	{"refless unverifiable", "/api/v0/repositories/repo-unknown/content?path=app.js&ref=zzz", ""},
	{"refless indexed", "/api/v0/repositories/repo-unknown/content?path=app.js&ref=" + repositoriesContentUnkSHA, ""},
	{"empty repo", "/api/v0/repositories/repo-retired/content?path=README.md", ""},
	{"unknown selector", "/api/v0/repositories/no-such-repo/content?path=x", ""},
	{"unknown canonical", "/api/v0/repositories/repo-nope/content?path=x", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/content?path=x", ""},
	{"catalog selector", "/api/v0/repositories/payments/content?path=cmd/api/main.go", ""},
	{"graph selector", "/api/v0/repositories/billing-svc/content?path=main.py", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/content?path=main.py", EnvelopeMIME},
	{"trailing slash", "/api/v0/repositories/repo-current/content/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/content?path=cmd/api/main.go", ""},
	{"v1 alias envelope", "/api/v1/repositories/repo-current/content?path=cmd/api/main.go", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/content/", ""},
	{"deep garbage", "/api/v0/repositories/repo-current/content/extra/deep", ""},
}

// repositoriesCoverageInputs is the #263 corpus: the covered,
// covered-small, file-only, and empty worlds, the selector
// reads (unknown, ambiguous, unknown-canonical, catalog,
// graph), Accepts, and the spelling twins.
var repositoriesCoverageInputs = []repositoriesParityInput{
	{"default", "/api/v0/repositories/repo-current/coverage", ""},
	{"default envelope", "/api/v0/repositories/repo-current/coverage", EnvelopeMIME},
	{"small", "/api/v0/repositories/repo-billing/coverage", ""},
	{"file only", "/api/v0/repositories/repo-unknown/coverage", ""},
	{"empty", "/api/v0/repositories/repo-notselected/coverage", ""},
	{"unknown selector", "/api/v0/repositories/no-such-repo/coverage", ""},
	{"unknown canonical", "/api/v0/repositories/repo-nope/coverage", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/coverage", ""},
	{"catalog selector", "/api/v0/repositories/payments/coverage", ""},
	{"graph selector", "/api/v0/repositories/billing-svc/coverage", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/coverage", EnvelopeMIME},
	{"trailing slash", "/api/v0/repositories/repo-current/coverage/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/coverage", ""},
	{"v1 alias envelope", "/api/v1/repositories/repo-current/coverage", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/coverage/", ""},
	{"deep garbage", "/api/v0/repositories/repo-current/coverage/extra/deep", ""},
}

// repositoriesStatsInputs is the #265 corpus: the covered,
// covered-small, and empty (null-count partial) worlds, the
// selector reads, Accepts, and the spelling twins.
var repositoriesStatsInputs = []repositoriesParityInput{
	{"default", "/api/v0/repositories/repo-current/stats", ""},
	{"default envelope", "/api/v0/repositories/repo-current/stats", EnvelopeMIME},
	{"small", "/api/v0/repositories/repo-billing/stats", ""},
	{"empty", "/api/v0/repositories/repo-notselected/stats", ""},
	{"empty retired", "/api/v0/repositories/repo-retired/stats", ""},
	{"unknown selector", "/api/v0/repositories/no-such-repo/stats", ""},
	{"unknown canonical", "/api/v0/repositories/repo-nope/stats", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/stats", ""},
	{"catalog selector", "/api/v0/repositories/payments/stats", ""},
	{"graph selector", "/api/v0/repositories/billing-svc/stats", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/stats", EnvelopeMIME},
	{"trailing slash", "/api/v0/repositories/repo-current/stats/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/stats", ""},
	{"v1 alias envelope", "/api/v1/repositories/repo-current/stats", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/stats/", ""},
	{"deep garbage", "/api/v0/repositories/repo-current/stats/extra/deep", ""},
}

func TestRepositoriesContentParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-content", repositoriesContentInputs, repositoriesContentBSeed())

	handler := mustRepositoriesContentBHandler(t)
	// Non-vacuous: the text file round-trips its indexed
	// bytes with the original size. Over a seed with empty
	// content bytes this page would still 200 with empty
	// content, so the content assertion must fail if the seed
	// ever loses its bytes.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("content text = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"path":"cmd/api/main.go"`, `"ref":"` + repositoriesContentCurSHA + `"`,
		`"encoding":"utf-8"`, `"content":"package api`,
		`"truncated":false`, `"language":"go"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("content text lacks %s (empty-world parity?): %.500q", want, rec.Body.String())
		}
	}
	if want := `"size":` + itoa(len(contentBMainGo)); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("content text lacks the original %s: %.300q", want, rec.Body.String())
	}

	// Binary bytes are not valid UTF-8, so they serve
	// base64-encoded with the original size and no
	// truncation.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=bin/blob.bin", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("content binary = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	raw := "\x00\x01\x02\xff\xfe\xfd binary"
	for _, want := range []string{
		`"encoding":"base64"`,
		`"content":"` + base64.StdEncoding.EncodeToString([]byte(raw)) + `"`,
		`"truncated":false`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("content binary lacks %s: %.300q", want, rec.Body.String())
		}
	}

	// Over the 1 MiB cap: truncated with the original size
	// and exactly cap bytes served.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=data/huge.txt", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("content huge = %d, want the handler 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"truncated":true`) {
		t.Errorf("content huge lacks truncation: %.200q", body)
	}
	if !strings.Contains(body, `"size":1048586`) {
		t.Errorf("content huge lacks the original size: %.200q", body)
	}
	if got := contentPayload(t, body); len(got) != contentBMaxBytes {
		t.Errorf("content huge serves %d bytes, want the %d-byte cap", len(got), contentBMaxBytes)
	}

	// Exactly the cap: serves whole.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=data/exact.txt", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"truncated":false`) {
		t.Errorf("content exact = %d %q, want the untruncated 200", rec.Code, rec.Body.String())
	}
	if got := contentPayload(t, rec.Body.String()); len(got) != contentBMaxBytes {
		t.Errorf("content exact serves %d bytes, want the whole %d", len(got), contentBMaxBytes)
	}

	// One byte over the cap landing mid-rune: the pin cuts
	// back over the incomplete rune, so the served text is
	// one byte under the cap and still valid UTF-8.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=data/multi.txt", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"truncated":true`) {
		t.Errorf("content multi = %d %q, want the truncated 200", rec.Code, rec.Body.String())
	}
	got := contentPayload(t, rec.Body.String())
	if len(got) != contentBMaxBytes-1 || !utf8.ValidString(got) {
		t.Errorf("content multi serves %d valid=%v bytes, want %d valid UTF-8", len(got), utf8.ValidString(got), contentBMaxBytes-1)
	}

	// Ref verdict vocabulary on the local leg.
	for _, tc := range []struct {
		target string
		status int
		want   string
	}{
		{"?path=cmd/api/main.go&ref=" + repositoriesContentCurSHA, http.StatusOK, `"ref":"` + repositoriesContentCurSHA + `"`},
		{"?path=cmd/api/main.go&ref=" + repositoriesContentStaleName, http.StatusConflict, "selected ref is not indexed"},
		{"?path=cmd/api/main.go&ref=v1.0", http.StatusConflict, "selected ref is not indexed"},
		{"?path=cmd/api/main.go&ref=nosuchref", http.StatusNotFound, "ref not found"},
	} {
		rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content"+tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("content %s = %d %q, want %d containing %q", tc.target, rec.Code, rec.Body.String(), tc.status, tc.want)
		}
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-unknown/content?path=app.js&ref=zzz", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "repository branch metadata unavailable") {
		t.Errorf("content refless ref = %d %q, want the 409 metadata shape", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "path is required") {
		t.Errorf("content missing path = %d %q, want the 400 shape", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=nope", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "file not found") {
		t.Errorf("content unknown path = %d %q, want the 404 shape", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/payments/content?path=cmd/api/main.go", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ref":"`+repositoriesContentCurSHA+`"`) {
		t.Errorf("content catalog selector = %d %q, want repo-current's bytes", rec.Code, rec.Body.String())
	}
}

func TestRepositoriesCoverageParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-coverage", repositoriesCoverageInputs, repositoriesContentBSeed())

	handler := mustRepositoriesContentBHandler(t)
	// Non-vacuous: the covered repo carries real file and
	// entity counts with the content-first graph_stats_note, and —
	// the pin's fallback decision — the graph legs never ran.
	// Over a seed with no coverage rows this page would still
	// 200 with zero counts, so the count assertions must fail
	// if the seed ever loses its aggregates.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/coverage", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("coverage = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	seed := repositoriesContentBSeed()
	for _, want := range []string{
		`"repo_id":"repo-current"`,
		`"file_count":` + itoa(len(seed.files["repo-current"])),
		`"entity_count":7`,
		`"graph_available":false`,
		`"server_content_available":true`,
		`"last_error":""`, `"graph_stats_note":"graph coverage stats skipped because content store coverage is available"`,
		`"content_last_indexed_at":"`,
		`"language":"go"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("coverage lacks %s (empty-world parity?): %.600q", want, rec.Body.String())
		}
	}

	// The empty world answers zeros with the same
	// content-first graph_stats_note: content coverage is
	// technically available (the store answered), so the pin
	// does not fall back to the graph.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-notselected/coverage", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("coverage empty = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"file_count":0`, `"entity_count":0`,
		`"graph_available":false`, `"server_content_available":true`,
		`"last_error":""`, `"graph_stats_note":"graph coverage stats skipped because content store coverage is available"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("coverage empty lacks %s: %.400q", want, rec.Body.String())
		}
	}

	// Catalog-hit: payments resolves to repo-current and
	// serves its coverage, not a 404.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/payments/coverage", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"repo_id":"repo-current"`) {
		t.Errorf("coverage catalog selector = %d %q, want repo-current's coverage", rec.Code, rec.Body.String())
	}
}

func TestRepositoriesStatsParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-stats", repositoriesStatsInputs, repositoriesContentBSeed())

	handler := mustRepositoriesContentBHandler(t)
	// Non-vacuous: the covered repo carries counts from the
	// content store with no missing evidence and no graph
	// traversal. Over a seed with no coverage rows the stats
	// degrade to the null partial, so these assertions must
	// fail if the seed ever loses its aggregates.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/stats", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stats = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	seed := repositoriesContentBSeed()
	for _, want := range []string{
		`"file_count":` + itoa(len(seed.files["repo-current"])),
		`"entity_count":7`,
		`"counts_available":true`,
		`"whole_graph_traversal":false`,
		`"missing_evidence":[]`,
		`"source_backend":"content_store"`,
		`"query_shape":"content_store_repository_coverage"`,
		`"partial_reasons":[]`,
		`"content_last_indexed_at":"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("stats lacks %s (empty-world parity?): %.700q", want, rec.Body.String())
		}
	}

	// The empty world degrades to the null-count partial:
	// the handler answers 200 with null counts, the closed
	// missing-evidence vocabulary, and no graph traversal —
	// never a whole-graph fallback, never an error.
	for _, target := range []string{
		"/api/v0/repositories/repo-notselected/stats",
		"/api/v0/repositories/repo-retired/stats",
	} {
		rec := serveRepositoriesIdentical(handler, target, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d %q, want the degraded 200", target, rec.Code, rec.Body.String())
			continue
		}
		for _, want := range []string{
			`"file_count":null`, `"entity_count":null`,
			`"counts_available":false`,
			`"whole_graph_traversal":false`,
			`"missing_evidence":["content_store_coverage"]`,
			`"last_error":"content store coverage unavailable"`,
		} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s lacks %s: %.600q", target, want, rec.Body.String())
			}
		}
	}

	// Catalog-hit: payments resolves to repo-current and
	// serves its counts, not a 404.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/payments/stats", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"file_count":`+itoa(len(seed.files["repo-current"]))) {
		t.Errorf("stats catalog selector = %d %q, want repo-current's stats", rec.Code, rec.Body.String())
	}
}

// contentPayload decodes one content body into its served
// content string (utf-8 as-is, base64 decoded).
func contentPayload(t *testing.T, body string) string {
	t.Helper()
	const prefix = `"content":"`
	start := strings.Index(body, prefix)
	if start < 0 {
		t.Fatalf("content body lacks a payload: %.200q", body)
	}
	rest := body[start+len(prefix):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatalf("content payload unterminated: %.200q", body)
	}
	payload := rest[:end]
	if strings.Contains(body, `"encoding":"base64"`) {
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			t.Fatalf("base64 payload does not decode: %v", err)
		}
		return string(decoded)
	}
	return payload
}
