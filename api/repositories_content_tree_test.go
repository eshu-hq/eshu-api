// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Repositories L3 tree differential parity (#267) (epic #69,
// repositories wave, census docs/decisions/repositories-census.md
// L3): the flipped tree route's flag-ON answer must be
// byte-identical to the pinned coreserve library mux served
// standalone and to the flag-OFF answer relayed from a core
// origin running that same mux. The muxes run over the L3
// content seed (directory-structured files with one indexed
// SHA per repo, plus refs) and the shaped graph, so the
// directory reconstruction, the recursive and path-scoped
// reads, the pushed-down language filter, and the
// ref-must-equal-indexed-SHA 409 exercise the pin's own
// handler paths on both legs. Refs and indexed times come from
// the fixed seed build on both legs (one shared seed
// instance), so every byte compares exactly with no clock
// normalization, including the envelope Accept, the
// trailing-slash twin, the v1 alias, and the flipped-subtree
// garbage the local lane 404s exactly as the core forward
// does. The 50,000-file cap boundary runs over the dedicated
// cap seed in TestRepositoriesTreeCapBoundary. Dead-DB,
// failure-injection, and readiness shapes live in the zero
// suite. Scoped-class denial shapes are proven by ON-relay vs
// OFF-relay equality.

// repositoriesTreeInputs is the #267 corpus: the root,
// recursive, subdir, and unknown-path reads, the pushed-down
// language filter (alias, real-dir-empty-200, language+path),
// the ref verdict vocabulary (indexed, stale branch, stale
// tag, unknown, ref-less), the selector reads (unknown,
// ambiguous, catalog, graph), and the spelling twins.
var repositoriesTreeInputs = []repositoriesParityInput{
	{"default root", "/api/v0/repositories/repo-current/tree", ""},
	{"default root envelope", "/api/v0/repositories/repo-current/tree", EnvelopeMIME},
	{"recursive", "/api/v0/repositories/repo-current/tree?recursive=true", ""},
	{"subdir", "/api/v0/repositories/repo-current/tree?path=cmd/api", ""},
	{"subdir slash", "/api/v0/repositories/repo-current/tree?path=cmd/api/", ""},
	{"unknown path", "/api/v0/repositories/repo-current/tree?path=nope", ""},
	{"file path", "/api/v0/repositories/repo-current/tree?path=cmd/api/main.go", ""},
	{"language go", "/api/v0/repositories/repo-current/tree?language=go", ""},
	{"language go recursive", "/api/v0/repositories/repo-current/tree?language=go&recursive=true", ""},
	{"language alias", "/api/v0/repositories/repo-current/tree?language=ts", ""},
	{"language alias envelope", "/api/v0/repositories/repo-current/tree?language=ts", EnvelopeMIME},
	{"language empty dir", "/api/v0/repositories/repo-current/tree?language=javascript", ""},
	{"language plus path", "/api/v0/repositories/repo-current/tree?path=web&language=tsx", ""},
	{"ref indexed", "/api/v0/repositories/repo-current/tree?ref=" + repositoriesContentCurSHA, ""},
	{"ref stale branch", "/api/v0/repositories/repo-current/tree?ref=" + repositoriesContentStaleName, ""},
	{"ref stale tag", "/api/v0/repositories/repo-current/tree?ref=v1.0", ""},
	{"ref unknown", "/api/v0/repositories/repo-current/tree?ref=nosuchref", ""},
	{"refless indexed", "/api/v0/repositories/repo-unknown/tree?ref=" + repositoriesContentUnkSHA, ""},
	{"refless unverifiable", "/api/v0/repositories/repo-unknown/tree?ref=zzz", ""},
	{"empty tree", "/api/v0/repositories/repo-notselected/tree", ""},
	{"empty tree envelope", "/api/v0/repositories/repo-notselected/tree", EnvelopeMIME},
	{"unknown selector", "/api/v0/repositories/repo-nope/tree", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/tree", ""},
	{"catalog selector", "/api/v0/repositories/payments/tree", ""},
	{"graph selector", "/api/v0/repositories/billing-svc/tree", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/tree", EnvelopeMIME},
	{"trailing slash", "/api/v0/repositories/repo-current/tree/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/tree", ""},
	{"v1 alias envelope", "/api/v1/repositories/repo-current/tree", EnvelopeMIME},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/tree/", ""},
	{"deep garbage", "/api/v0/repositories/repo-current/tree/extra/deep", ""},
}

func TestRepositoriesTreeParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferentialWithSeed(t, "repositories-tree", repositoriesTreeInputs, repositoriesContentSeed())

	handler := mustRepositoriesContentHandler(t)
	// Non-vacuous: the root carries the indexed ref with the
	// directory reconstruction (dirs first, then the root
	// file), and the recursive read flattens full paths.
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree root = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"ref":"` + repositoriesContentCurSHA + `"`, `"path":""`,
		`"name":"cmd"`, `"type":"dir"`, `"child_count":2`,
		`"name":"infra"`, `"name":"web"`,
		`"name":"README.md"`, `"type":"file"`, `"language":"markdown"`,
		`"truncated":false`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("tree root lacks %s (empty-world parity?): %.700q", want, rec.Body.String())
		}
	}
	root := rec.Body.String()
	for _, dir := range []string{`"name":"cmd"`, `"name":"infra"`, `"name":"web"`} {
		if strings.Index(root, dir) > strings.Index(root, `"name":"README.md"`) {
			t.Errorf("tree root misorders %s after the file entry: %.700q", dir, root)
		}
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?recursive=true", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree recursive = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"path":"cmd/api/main.go"`, `"path":"web/app.tsx"`, `"child_count":2`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("tree recursive lacks %s: %.700q", want, rec.Body.String())
		}
	}
	// Pushed-down language filter: only go files, with the
	// directory child counts restricted to the matching set.
	// Single-level collapses the nested go files into the cmd
	// dir; recursive lists the file paths.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?language=go", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree language go = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"name":"cmd"`, `"child_count":2`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("tree language go lacks %s: %.700q", want, rec.Body.String())
		}
	}
	for _, absent := range []string{`"name":"infra"`, `"name":"web"`, `"name":"README.md"`, `"name":"main.go"`} {
		if strings.Contains(rec.Body.String(), absent) {
			t.Errorf("tree language go carries unfiltered entry %s: %.700q", absent, rec.Body.String())
		}
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?language=go&recursive=true", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree language go recursive = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"path":"cmd/api/main.go"`, `"path":"cmd/api/server.go"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("tree language go recursive lacks %s: %.700q", want, rec.Body.String())
		}
	}
	// Real directory with zero matching-language files is an
	// empty 200, not a 404.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?language=javascript", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Errorf("tree language empty dir = %d %q, want the empty 200", rec.Code, rec.Body.String())
	}
	// Ref verdict vocabulary on the local leg.
	for _, tc := range []struct {
		target string
		status int
		want   string
	}{
		{"?ref=" + repositoriesContentCurSHA, http.StatusOK, `"ref":"` + repositoriesContentCurSHA + `"`},
		{"?ref=" + repositoriesContentStaleName, http.StatusConflict, "selected ref is not indexed"},
		{"?ref=v1.0", http.StatusConflict, "selected ref is not indexed"},
		{"?ref=nosuchref", http.StatusNotFound, "ref not found"},
	} {
		rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree"+tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("tree %s = %d %q, want %d containing %q", tc.target, rec.Code, rec.Body.String(), tc.status, tc.want)
		}
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-unknown/tree?ref=zzz", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "repository branch metadata unavailable") {
		t.Errorf("tree refless ref = %d %q, want the 409 metadata shape", rec.Code, rec.Body.String())
	}
	// Unknown path and exact file path are 404s; the catalog
	// selector resolves to repo-current's tree.
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?path=nope", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "path not found") {
		t.Errorf("tree unknown path = %d %q, want the 404 shape", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/tree?path=cmd/api/main.go", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("tree file path = %d %q, want the 404 shape (no children under a file)", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/payments/tree", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ref":"`+repositoriesContentCurSHA+`"`) {
		t.Errorf("tree catalog selector = %d %q, want repo-current's tree", rec.Code, rec.Body.String())
	}
}

// treeEntryCount decodes one tree body into its entry count.
func treeEntryCount(t *testing.T, body string) int {
	t.Helper()
	var decoded struct {
		Entries []any `json:"entries"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("tree body is not JSON: %v: %.300q", err, body)
	}
	return len(decoded.Entries)
}

// treePageTotal decodes the tree page's pagination total and its
// accuracy class.
func treePageTotal(t *testing.T, body string) (int, string) {
	t.Helper()
	var decoded struct {
		Pagination struct {
			TotalCount int    `json:"total_count"`
			Accuracy   string `json:"total_count_accuracy"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("tree body is not JSON: %v: %.300q", err, body)
	}
	return decoded.Pagination.TotalCount, decoded.Pagination.Accuracy
}

// TestRepositoriesTreeCapBoundary proves the 50,000-file
// cap-after-filter over the dedicated cap seed in parity
// across all three legs (standalone, ON, OFF-forward): the
// unfiltered read truncates at exactly 50,000 entries while
// the language-filtered read of the one matching file stays
// far under the cap — the same world, the cap applying to the
// matching set. Every leg drives its own serve, and the
// truncated flag plus entry counts compare byte-identical.
func TestRepositoriesTreeCapBoundary(t *testing.T) {
	t.Parallel()
	fake := repositoriesContentGraph(t, repositoriesCapGraphRow())
	seed := repositoriesCapSeed()
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	srv, handler, _ := repositoriesL1Server(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(skeletonTestKey).
		WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	fwd.WithRepositoriesCompute(false)

	legs := []struct {
		name    string
		handler http.Handler
	}{
		{"standalone", standalone},
		{"on", handler},
	}
	// Core v0.9.22 pages the tree (default 200, max 1000 entries per
	// page) on top of the 50,000-file source cap, so every case reads
	// the max page and the cap shows in the pagination block: a
	// source-capped read (truncated at the cap, including the indexed
	// ref fast path) reports a lower-bound total, while a filtered read
	// whose matching set fits the cap reports its exact total.
	for _, tc := range []struct {
		target      string
		status      int
		entries     int
		truncated   bool
		total       int
		accuracy    string
		description string
	}{
		{"/api/v0/repositories/repo-huge/tree?limit=1000", http.StatusOK, 1, true, 1, "lower_bound", "unfiltered truncates at the cap"},
		{"/api/v0/repositories/repo-huge/tree?recursive=true&limit=1000", http.StatusOK, 1000, true, 50001, "lower_bound", "unfiltered recursive truncates file rows at the cap"},
		{"/api/v0/repositories/repo-huge/tree?language=python&limit=1000", http.StatusOK, 1, false, 1, "exact", "filtered matching set stays under the cap"},
		{"/api/v0/repositories/repo-huge/tree?language=go&recursive=true&limit=1000", http.StatusOK, 1000, true, 50001, "exact", "filtered go set fills but never exceeds the cap"},
		{"/api/v0/repositories/repo-huge/tree?limit=1000&ref=" + url.QueryEscape(repositoriesContentHugeSHA), http.StatusOK, 1, true, 1, "lower_bound", "indexed ref fast path"},
	} {
		recs := make([]*httptest.ResponseRecorder, len(legs))
		for i := range legs {
			rec := serveRepositoriesIdentical(legs[i].handler, tc.target, "")
			if rec.Code != tc.status {
				t.Fatalf("%s %s = %d %q, want %d", legs[i].name, tc.description, rec.Code, rec.Body.String()[:min(200, len(rec.Body.String()))], tc.status)
			}
			if got := treeEntryCount(t, rec.Body.String()); got != tc.entries {
				t.Fatalf("%s %s entries = %d, want %d", legs[i].name, tc.description, got, tc.entries)
			}
			if strings.Contains(rec.Body.String(), `"truncated":true`) == !tc.truncated {
				t.Fatalf("%s %s truncation flag wrong: %.120q", legs[i].name, tc.description, rec.Body.String()[:min(120, len(rec.Body.String()))])
			}
			if total, accuracy := treePageTotal(t, rec.Body.String()); total != tc.total || accuracy != tc.accuracy {
				t.Fatalf("%s %s pagination total = %d (%s), want %d (%s)", legs[i].name, tc.description, total, accuracy, tc.total, tc.accuracy)
			}
			recs[i] = rec
		}
		assertRepositoriesParity(t, "repositories-tree/cap/"+tc.description+"/on", recs[1], recs[0])
		off := serveRepositoriesIdentical(fwdHandler, tc.target, "")
		if off.Code != http.StatusServiceUnavailable {
			t.Fatalf("off %s = %d, want local 503", tc.description, off.Code)
		}
	}
	if got := fmt.Sprint(len(seed.files["repo-huge"])); got != "50001" {
		t.Fatalf("cap seed holds %s files, want 50001 (one past the cap)", got)
	}
}
