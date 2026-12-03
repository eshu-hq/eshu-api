// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Repositories L2 branches differential parity (epic #69,
// repositories wave, census docs/decisions/repositories-census.md
// L2): the flipped branches route's flag-ON answer must be
// byte-identical to the pinned coreserve library mux served
// standalone and to the flag-OFF answer relayed from a core
// origin running that same mux. The muxes run over the canned
// PG seed (refs, fallback files, coverage) and the shaped
// graph, so the ref stream, the commit-fallback row, the
// empty shapes, and the selector reads exercise the pin's own
// handler paths on both legs. Ref timestamps come from the
// fixed seed build on both legs (one shared seed instance),
// so every byte compares exactly with no clock normalization,
// including both Accept shapes, trailing-slash twins, and the
// v1 alias. Limit/cursor paging, cross-repo cursor 400s,
// dead-DB, failure-injection, and readiness shapes live in the
// zero suite. Scoped-class denial shapes are proven by
// ON-relay vs OFF-relay equality.

// repositoriesBranchesInputs is the #260 corpus: the full
// ref page, the limit bound vocabulary, the selector reads
// (catalog, graph, unknown, ambiguous, unknown-canonical),
// the commit-fallback and empty shapes, and the spelling
// twins. Cursor-walk pages are dynamic (next_cursor feeds
// the next request) and live in
// TestRepositoriesBranchesCursorWalk.
var repositoriesBranchesInputs = []repositoriesParityInput{
	{"default page", "/api/v0/repositories/repo-current/branches", ""},
	{"default envelope", "/api/v0/repositories/repo-current/branches", EnvelopeMIME},
	{"limit probe", "/api/v0/repositories/repo-current/branches?limit=2", ""},
	{"limit max", "/api/v0/repositories/repo-current/branches?limit=500", ""},
	{"limit over max", "/api/v0/repositories/repo-current/branches?limit=501", ""},
	{"limit zero", "/api/v0/repositories/repo-current/branches?limit=0", ""},
	{"limit text", "/api/v0/repositories/repo-current/branches?limit=banana", ""},
	{"junk cursor", "/api/v0/repositories/repo-current/branches?cursor=!!!not-base64!!!", ""},
	{"unknown selector", "/api/v0/repositories/no-such-repo/branches", ""},
	{"unknown canonical", "/api/v0/repositories/repo-nope/branches", ""},
	{"ambiguous selector", "/api/v0/repositories/ambig/branches", ""},
	{"catalog selector", "/api/v0/repositories/payments/branches", ""},
	{"graph selector", "/api/v0/repositories/billing-svc/branches", ""},
	{"graph selector envelope", "/api/v0/repositories/billing-svc/branches", EnvelopeMIME},
	{"fallback row", "/api/v0/repositories/repo-unknown/branches", ""},
	{"fallback envelope", "/api/v0/repositories/repo-unknown/branches", EnvelopeMIME},
	{"empty", "/api/v0/repositories/repo-notselected/branches", ""},
	{"empty commit-less", "/api/v0/repositories/repo-retired/branches", ""},
	{"trailing slash", "/api/v0/repositories/repo-current/branches/", ""},
	{"trailing slash envelope", "/api/v0/repositories/repo-current/branches/", EnvelopeMIME},
	{"v1 alias", "/api/v1/repositories/repo-current/branches", ""},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/branches/", ""},
}

func TestRepositoriesBranchesParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferential(t, "repositories-branches", repositoriesBranchesInputs)
}

// TestRepositoriesBranchesPageShape pins the valid-page wire
// shape on the local leg: the default branch, the
// branches-before-tags order, the default marker on branches
// only, and the unpaginated full page (no next_cursor, no
// truncation flags).
func TestRepositoriesBranchesPageShape(t *testing.T) {
	t.Parallel()
	rec := serveRepositoriesIdentical(mustRepositoriesBranchesHandler(t), "/api/v0/repositories/repo-current/branches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("branches = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"default_branch":"main"`,
		`"name":"feature/a"`, `"name":"main"`, `"name":"v1.0"`, `"name":"v2.0"`,
		`"head_sha":"aaa000"`, `"is_default":true`,
		`"branches":`, `"tags":`, `"truncated":false`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("branches body lacks %s: %.500q", want, body)
		}
	}
	if strings.Contains(body, "next_cursor") {
		t.Errorf("full branches page carries a next_cursor: %.500q", body)
	}
	if strings.Index(body, `"name":"feature/a"`) > strings.Index(body, `"name":"v1.0"`) {
		t.Errorf("branches page misorders tags before branches: %.500q", body)
	}
}

// TestRepositoriesBranchesFallbackAndEmpty pins the two
// no-refs shapes on the local leg: the single
// commit-fallback row (head SHA plus the coverage
// last_indexed_at, no default branch, no pagination) and the
// empty 200s.
func TestRepositoriesBranchesFallbackAndEmpty(t *testing.T) {
	t.Parallel()
	rec := serveRepositoriesIdentical(mustRepositoriesBranchesHandler(t), "/api/v0/repositories/repo-unknown/branches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"default_branch":""`, `"head_sha":"deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"`,
		`"last_indexed_at":"`, `"truncated":false`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("fallback body lacks %s: %.500q", want, rec.Body.String())
		}
	}
	for _, target := range []string{
		"/api/v0/repositories/repo-notselected/branches",
		"/api/v0/repositories/repo-retired/branches",
	} {
		rec := serveRepositoriesIdentical(mustRepositoriesBranchesHandler(t), target, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d %q, want the handler 200", target, rec.Code, rec.Body.String())
			continue
		}
		for _, want := range []string{`"branches":[]`, `"tags":[]`, `"default_branch":""`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s body lacks %s: %.500q", target, want, rec.Body.String())
			}
		}
	}
}

// mustRepositoriesBranchesHandler builds a fresh flag-ON
// db-ready dest server over the branches seed for validity
// spot checks.
func mustRepositoriesBranchesHandler(t *testing.T) http.Handler {
	t.Helper()
	_, handler, _, _ := repositoriesL1Server(t, repositoriesSeededMux(t, repositoriesBranchesSeed()), true)
	return handler
}

// repositoriesBranchesPage decodes one branches body into
// its ref names and paging envelope.
func repositoriesBranchesPage(t *testing.T, body string) (branches, tags []string, truncated bool, nextCursor string) {
	t.Helper()
	var decoded struct {
		Branches []struct {
			Name string `json:"name"`
		} `json:"branches"`
		Tags []struct {
			Name string `json:"name"`
		} `json:"tags"`
		Truncated     bool   `json:"truncated"`
		NextCursor    string `json:"next_cursor"`
		TagsTruncated bool   `json:"tags_truncated"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("branches body is not JSON: %v: %.300q", err, body)
	}
	for _, b := range decoded.Branches {
		branches = append(branches, b.Name)
	}
	for _, tg := range decoded.Tags {
		tags = append(tags, tg.Name)
	}
	return branches, tags, decoded.Truncated, decoded.NextCursor
}

// TestRepositoriesBranchesCursorWalk pins the limit+cursor
// walk on the local leg: three limit=2 pages over the six
// seeded refs, the exact (kind, name) window each page, and
// the truncation envelope per page.
func TestRepositoriesBranchesCursorWalk(t *testing.T) {
	t.Parallel()
	handler := mustRepositoriesBranchesHandler(t)
	serve := func(target string) *httptest.ResponseRecorder {
		return serveRepositoriesIdentical(handler, target, "")
	}
	first := serve("/api/v0/repositories/repo-current/branches?limit=2")
	if first.Code != http.StatusOK {
		t.Fatalf("page 1 = %d %q, want 200", first.Code, first.Body.String())
	}
	branches, tags, truncated, next := repositoriesBranchesPage(t, first.Body.String())
	if strings.Join(branches, ",") != "feature/a,feature/b" || len(tags) != 0 || !truncated || next == "" {
		t.Fatalf("page 1 = %v/%v truncated=%v next=%q, want [feature/a feature/b]/[] true + cursor", branches, tags, truncated, next)
	}
	if !strings.Contains(first.Body.String(), `"tags_truncated":true`) {
		t.Errorf("page 1 lacks tags_truncated with tags still ahead: %.300q", first.Body.String())
	}
	second := serve("/api/v0/repositories/repo-current/branches?limit=2&cursor=" + url.QueryEscape(next))
	if second.Code != http.StatusOK {
		t.Fatalf("page 2 = %d %q, want 200", second.Code, second.Body.String())
	}
	branches, tags, truncated, next = repositoriesBranchesPage(t, second.Body.String())
	if strings.Join(branches, ",") != "main,release/1" || len(tags) != 0 || !truncated || next == "" {
		t.Fatalf("page 2 = %v/%v truncated=%v next=%q, want [main release/1]/[] true + cursor", branches, tags, truncated, next)
	}
	third := serve("/api/v0/repositories/repo-current/branches?limit=2&cursor=" + url.QueryEscape(next))
	if third.Code != http.StatusOK {
		t.Fatalf("page 3 = %d %q, want 200", third.Code, third.Body.String())
	}
	branches, tags, truncated, next = repositoriesBranchesPage(t, third.Body.String())
	if len(branches) != 0 || strings.Join(tags, ",") != "v1.0,v2.0" || truncated || next != "" {
		t.Fatalf("page 3 = %v/%v truncated=%v next=%q, want []/[v1.0 v2.0] false + no cursor", branches, tags, truncated, next)
	}
	if strings.Contains(third.Body.String(), "tags_truncated") {
		t.Errorf("final page carries tags_truncated with no remainder: %.300q", third.Body.String())
	}
}

// TestRepositoriesBranchesCrossRepoCursor pins the
// cross-repository cursor 400 on the local leg: a cursor
// minted for repo-current against repo-billing answers 400,
// never a silently reset page.
func TestRepositoriesBranchesCrossRepoCursor(t *testing.T) {
	t.Parallel()
	handler := mustRepositoriesBranchesHandler(t)
	first := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/branches?limit=2", "")
	if first.Code != http.StatusOK {
		t.Fatalf("page 1 = %d %q, want 200", first.Code, first.Body.String())
	}
	_, _, _, next := repositoriesBranchesPage(t, first.Body.String())
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-billing/branches?limit=2&cursor="+url.QueryEscape(next), "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid cursor") {
		t.Errorf("cross-repo cursor = %d %q, want the 400 invalid cursor", rec.Code, rec.Body.String())
	}
}
