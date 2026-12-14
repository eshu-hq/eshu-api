// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// mustRepositoriesContentHandler builds a fresh flag-ON
// db-ready dest server over the L3 content seed for validity
// spot checks.
func mustRepositoriesContentHandler(t *testing.T) http.Handler {
	t.Helper()
	_, handler, _ := repositoriesL1Server(t, repositoriesContentMux(t, repositoriesContentSeed()), true)
	return handler
}

// Repositories L3 content-A differential parity, by-language
// (#258) and language-inventory (#259) (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L3): each
// flipped route's flag-ON answer must be byte-identical to the
// pinned coreserve library mux served standalone and to the
// flag-OFF answer relayed from a core origin running that same
// mux. The muxes run over the L3 content seed (language-diverse
// files with per-repo indexed times, catalog names, and refs)
// and the shaped graph, so the alias folding, the aggregate
// plus page shapes, the count path, and the inventory buckets
// exercise the pin's own handler paths on both legs. The
// indexed times come from the fixed seed build on both legs
// (one shared seed instance), so every byte compares exactly
// with no clock normalization, including both Accept shapes,
// trailing-slash twins, the v1 alias, and the flipped-subtree
// garbage the local lane 404s exactly as the core forward
// does. Dead-DB, failure-injection, and readiness shapes live
// in the zero suite. Scoped-class denial shapes are proven by
// ON-relay vs OFF-relay equality.

// repositoriesByLanguageInputs is the #258 corpus: the
// language page, the ts/tsx and tf/hcl/tfvars alias families
// (plus the case fold), the unknown-language empty page, the
// limit==0 count path, paging, the required-language 400s,
// and the spelling twins.
var repositoriesByLanguageInputs = []repositoriesParityInput{
	{"default go", "/api/v0/repositories/by-language?language=go", ""},
	{"default go envelope", "/api/v0/repositories/by-language?language=go", EnvelopeMIME},
	{"alias ts", "/api/v0/repositories/by-language?language=ts", ""},
	{"alias ts envelope", "/api/v0/repositories/by-language?language=ts", EnvelopeMIME},
	{"alias ts upper", "/api/v0/repositories/by-language?language=TS", ""},
	{"alias terraform", "/api/v0/repositories/by-language?language=terraform", ""},
	{"javascript single", "/api/v0/repositories/by-language?language=javascript", ""},
	{"unknown language", "/api/v0/repositories/by-language?language=banana", ""},
	{"count shape", "/api/v0/repositories/by-language/count?language=go", ""},
	{"limit zero rejected", "/api/v0/repositories/by-language?language=go&limit=0", ""},
	{"limit probe", "/api/v0/repositories/by-language?language=go&limit=1", ""},
	{"offset page", "/api/v0/repositories/by-language?language=go&limit=1&offset=1", ""},
	{"past end page", "/api/v0/repositories/by-language?language=go&limit=1&offset=9", ""},
	{"missing language", "/api/v0/repositories/by-language", ""},
	{"blank language", "/api/v0/repositories/by-language?language=%20", ""},
	{"trailing slash", "/api/v0/repositories/by-language/", ""},
	{"v1 alias", "/api/v1/repositories/by-language?language=go", ""},
	{"v1 trailing slash", "/api/v1/repositories/by-language/", ""},
	{"deep garbage", "/api/v0/repositories/by-language/extra/deep", ""},
}

// repositoriesLanguageInventoryInputs is the #259 corpus: the
// inventory buckets, paging, the limit==0 default, and the
// spelling twins.
var repositoriesLanguageInventoryInputs = []repositoriesParityInput{
	{"default", "/api/v0/repositories/language-inventory", ""},
	{"default envelope", "/api/v0/repositories/language-inventory", EnvelopeMIME},
	{"limit probe", "/api/v0/repositories/language-inventory?limit=2", ""},
	{"offset page", "/api/v0/repositories/language-inventory?limit=2&offset=2", ""},
	{"past end page", "/api/v0/repositories/language-inventory?limit=2&offset=40", ""},
	{"limit zero defaults", "/api/v0/repositories/language-inventory?limit=0", ""},
	{"trailing slash", "/api/v0/repositories/language-inventory/", ""},
	{"v1 alias", "/api/v1/repositories/language-inventory", ""},
	{"v1 trailing slash", "/api/v1/repositories/language-inventory/", ""},
	{"deep garbage", "/api/v0/repositories/language-inventory/extra/deep", ""},
}

func TestRepositoriesByLanguageParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-by-language", repositoriesByLanguageInputs, repositoriesContentSeed())

	// Non-vacuous: the go page carries both seeded repos with
	// the catalog decoration, and the alias families fold.
	rec := serveRepositoriesIdentical(mustRepositoriesContentHandler(t), "/api/v0/repositories/by-language?language=go", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-language go = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"repository_count":2`, `"file_count":3`,
		`"name":"Current Svc"`, `"name":"billing-svc"`,
		`"language":"go"`, `"last_indexed_at":"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("by-language go body lacks %s (empty-world parity?): %.500q", want, rec.Body.String())
		}
	}
	rec = serveRepositoriesIdentical(mustRepositoriesContentHandler(t), "/api/v0/repositories/by-language?language=ts", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-language ts = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"normalized_languages":["typescript","tsx"]`, `"repository_count":1`, `"name":"Current Svc"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("by-language ts body lacks %s (alias folding?): %.500q", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), `"name":"billing-svc"`) {
		t.Errorf("by-language ts body carries billing-svc, which has no ts/tsx file: %.500q", rec.Body.String())
	}
	rec = serveRepositoriesIdentical(mustRepositoriesContentHandler(t), "/api/v0/repositories/by-language?language=terraform", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-language terraform = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"normalized_languages":["terraform","hcl","tfvars"]`, `"repository_count":2`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("by-language terraform body lacks %s: %.500q", want, rec.Body.String())
		}
	}
	rec = serveRepositoriesIdentical(mustRepositoriesContentHandler(t), "/api/v0/repositories/by-language/count?language=go", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-language count = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	// The count route (core v0.9.22) answers the aggregate only: no
	// per-repository page rides it.
	for _, want := range []string{`"repository_count":2`, `"file_count":3`, `"normalized_languages":["go"]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("by-language count body lacks %s: %.500q", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), `"repositories"`) {
		t.Errorf("by-language count body carries a repositories page: %.500q", rec.Body.String())
	}
	rec = serveRepositoriesIdentical(mustRepositoriesContentHandler(t), "/api/v0/repositories/by-language?language=go&limit=0", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "limit must be an integer >= 1") {
		t.Errorf("by-language limit=0 = %d %q, want the 400 that sends count reads to /by-language/count", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(mustRepositoriesContentHandler(t), "/api/v0/repositories/by-language", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "language is required") {
		t.Errorf("missing language = %d %q, want the 400 required shape", rec.Code, rec.Body.String())
	}
}

// TestRepositoriesByLanguageAliasCaseFold pins that the upper
// case selector serves the same bytes as the lower case one on
// the local leg: the family expansion lowercases before the
// store read.
func TestRepositoriesByLanguageAliasCaseFold(t *testing.T) {
	t.Parallel()
	handler := mustRepositoriesContentHandler(t)
	lower := serveRepositoriesIdentical(handler, "/api/v0/repositories/by-language?language=ts", "")
	upper := serveRepositoriesIdentical(handler, "/api/v0/repositories/by-language?language=TS", "")
	if lower.Code != http.StatusOK || upper.Code != http.StatusOK {
		t.Fatalf("ts = %d, TS = %d, want both handler 200", lower.Code, upper.Code)
	}
	if lower.Body.String() != upper.Body.String() {
		t.Errorf("case fold differs:\nlower %.300q\nupper %.300q", lower.Body.String(), upper.Body.String())
	}
}

func TestRepositoriesLanguageInventoryParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-language-inventory", repositoriesLanguageInventoryInputs, repositoriesContentSeed())

	// Non-vacuous: the go bucket leads with both seeded repos
	// and three files, and the single-repo buckets follow in
	// file-count then language order.
	handler := mustRepositoriesContentHandler(t)
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/language-inventory", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("inventory = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"language":"go"`, `"repository_count":2`, `"file_count":3`,
		`"language":"python"`, `"file_count":2`,
		`"language":"javascript"`,
		`"last_indexed_at":"`, `"truncated":false`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("inventory body lacks %s (empty-world parity?): %.600q", want, rec.Body.String())
		}
	}
	body := rec.Body.String()
	if strings.Index(body, `"language":"go"`) > strings.Index(body, `"language":"python"`) {
		t.Errorf("inventory misorders the go bucket after python: %.600q", body)
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/language-inventory?limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("inventory limit = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"truncated":true`) {
		t.Errorf("inventory limit body lacks truncation: %.400q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"language":"javascript"`) {
		t.Errorf("inventory limit page carries a third bucket past the limit: %.400q", rec.Body.String())
	}
}

// TestRepositoriesL3BlankLanguageFakeFidelity pins the pin's
// raw-column semantics for the stored blank language in
// repo-current (LICENSE): the by-language and tree ANY filters
// compare the raw column, where the blank never equals
// 'unknown', so both exclude the blank file — while only the
// inventory GROUP BY coalesces it, so the unknown bucket
// includes it. A fake that folds the blank to 'unknown' before
// the ANY match would serve the blank file on both filtered
// legs, a world core cannot produce.
func TestRepositoriesL3BlankLanguageFakeFidelity(t *testing.T) {
	t.Parallel()
	handler := mustRepositoriesContentHandler(t)

	// The blank row exists in the world: the unfiltered tree
	// root still lists LICENSE.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree root = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"name":"LICENSE"`) {
		t.Fatalf("tree root lacks LICENSE (blank-row world?): %.700q", rec.Body.String())
	}

	// by-language?language=unknown excludes the blank file:
	// '' never equals 'unknown' on the raw column.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/by-language?language=unknown", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-language unknown = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"repository_count":0`, `"repositories":[]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("by-language unknown body lacks %s (blank fold?): %.500q", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), "LICENSE") {
		t.Errorf("by-language unknown carries the blank-language file: %.500q", rec.Body.String())
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/by-language/count?language=unknown", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("by-language unknown count = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"repository_count":0`, `"file_count":0`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("by-language unknown count body lacks %s (blank fold?): %.500q", want, rec.Body.String())
		}
	}

	// tree?language=unknown is the empty 200, not the blank file.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?language=unknown", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Errorf("tree language unknown = %d %q, want the empty 200 (blank fold?)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "LICENSE") {
		t.Errorf("tree language unknown carries the blank-language file: %.500q", rec.Body.String())
	}

	// Inventory coalesces: the unknown bucket holds exactly the
	// one blank file in its one repo.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/language-inventory", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("inventory = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	var decoded struct {
		Buckets []struct {
			Language        string `json:"language"`
			RepositoryCount int    `json:"repository_count"`
			FileCount       int    `json:"file_count"`
		} `json:"languages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("inventory body is not JSON: %v: %.500q", err, rec.Body.String())
	}
	found := false
	for _, b := range decoded.Buckets {
		if b.Language == "unknown" {
			found = true
			if b.RepositoryCount != 1 || b.FileCount != 1 {
				t.Errorf("unknown bucket = %+v, want one repo and one file", b)
			}
		}
	}
	if !found {
		t.Errorf("inventory lacks the unknown bucket for the blank file: %.600q", rec.Body.String())
	}
}
