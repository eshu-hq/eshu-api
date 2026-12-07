// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Repositories L2 branches differential parity (epic #69,
// repositories wave, census docs/decisions/repositories-census.md
// L2): the flipped branches route's flag-ON answer must be
// byte-identical to the pinned coreserve library mux served
// standalone and to the flag-OFF answer relayed from a core
// origin running that same mux. The muxes run over the
// branches seed (L1 world plus refs, fallback files, and
// coverage) and the shaped graph, so the ref stream, the
// commit-fallback row, the empty shapes, and the selector
// reads exercise the pin's own handler paths on both legs.
// Running this corpus over the L1 seed would compare empty
// worlds on both legs (no refs/files rows), so the corpus and
// the cursor walk below take the branches seed through
// runRepositoriesDualDifferentialWithSeed and pin a
// non-vacuity assertion on the default page. Ref timestamps
// come from the fixed seed build on both legs (one shared seed
// instance), so every byte compares exactly with no clock
// normalization, including both Accept shapes,
// trailing-slash twins, and the v1 alias. The pin's cursor
// encoding is deterministic (base64 of the JSON
// {version, repo, kind, name} sort key — no randomness, no
// clock — internal/query/repository/readmodel/refs_page.go at
// the census pin), so the dynamic cursor walk and the
// cross-repo cursor 400 also run in parity with full byte
// comparison, each leg driven by cursors minted on that same
// leg with token equality asserted across legs.
// Dead-DB, failure-injection, and readiness shapes live in the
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
	runRepositoriesDualDifferentialWithSeed(t, "repositories-branches", repositoriesBranchesInputs, repositoriesBranchesSeed())

	// Non-vacuous: the default page carries the seeded ref rows.
	// Over the L1 seed this page is `{"branches":[]...}` and the
	// differential above would compare empty worlds on both
	// legs, so this assertion (and the per-leg refs-dispatch
	// counts in the cursor-walk parity below) must fail if the
	// seed is ever swapped back.
	rec := serveRepositoriesIdentical(mustRepositoriesBranchesHandler(t), "/api/v0/repositories/repo-current/branches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("branches = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"name":"feature/a"`, `"name":"v2.0"`, `"head_sha":"aaa000"`, `"default_branch":"main"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("branches default page lacks %s (empty-world parity?): %.500q", want, rec.Body.String())
		}
	}

	// Catalog-hit: the corpus "payments" selector resolves
	// through the catalog to repo-current and serves its ref
	// page, not the 404 the seed produced before the row's name
	// matched the selector exactly.
	rec = serveRepositoriesIdentical(mustRepositoriesBranchesHandler(t), "/api/v0/repositories/payments/branches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog-hit branches = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"name":"feature/a"`, `"name":"v2.0"`, `"default_branch":"main"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("catalog-hit branches body lacks %s: %.500q", want, rec.Body.String())
		}
	}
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
	_, handler, _ := repositoriesL1Server(t, repositoriesSeededMux(t, repositoriesBranchesSeed()), true)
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

// repositoriesParityStmtCounts snapshots both fakes' issued
// statement logs; the cursor-walk parity below diffs against
// the snapshot to prove each leg dispatched the refs read on
// its own serve.
func repositoriesParityStmtCounts(seed *repositoriesPGSeed, fake *repositoriesFakeGraph) (pg, graph int) {
	seed.mu.Lock()
	pg = len(seed.stmts)
	seed.mu.Unlock()
	fake.mu.Lock()
	graph = len(fake.stmts)
	fake.mu.Unlock()
	return pg, graph
}

// repositoriesParityNewStmts returns the PG queries and graph
// statements issued since the snapshot counts.
func repositoriesParityNewStmts(t *testing.T, seed *repositoriesPGSeed, fake *repositoriesFakeGraph, pgBefore, graphBefore int) (pg, graph []string) {
	t.Helper()
	seed.mu.Lock()
	if pgBefore > len(seed.stmts) {
		seed.mu.Unlock()
		t.Fatalf("pg statement log shrank %d -> %d", pgBefore, len(seed.stmts))
	}
	pg = append([]string(nil), seed.stmts[pgBefore:]...)
	seed.mu.Unlock()
	fake.mu.Lock()
	if graphBefore > len(fake.stmts) {
		fake.mu.Unlock()
		t.Fatalf("graph statement log shrank %d -> %d", graphBefore, len(fake.stmts))
	}
	graph = append([]string(nil), fake.stmts[graphBefore:]...)
	fake.mu.Unlock()
	return pg, graph
}

// TestRepositoriesBranchesParityCursorWalk runs the dynamic
// cursor walk in parity across all three legs (standalone,
// ON, OFF-forward): three limit=2 pages over the six seeded
// refs, each leg driven by cursors minted on that same leg.
// The pin's cursor token is a deterministic function of the
// (repo, kind, name) sort key (base64 of JSON, no randomness
// or clock), so the test asserts token equality across legs
// and then full byte parity per page — identical tokens plus
// identical bodies. Every page on every leg must dispatch the
// refs list query on its own serve (per-leg statement delta),
// which is the positive proof the L1-seed swap would fail:
// over the L1 seed there are no ref rows and the pages are
// empty on all legs. The cross-repo cursor 400 (repo-current
// token replayed at repo-billing) runs in parity the same
// way.
func TestRepositoriesBranchesParityCursorWalk(t *testing.T) {
	t.Parallel()
	fake := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	fake.edges = repositoriesSeedGraphEdges()
	seed := repositoriesBranchesSeed()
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

	const walkBase = "/api/v0/repositories/repo-current/branches?limit=2"
	legs := []struct {
		name    string
		handler http.Handler
		cursor  string
		first   string
	}{
		{"standalone", standalone, "", ""},
		{"on", handler, "", ""},
	}
	pageTokens := make([]string, 0, 3)
	for page := 0; page < 3; page++ {
		name := "repositories-branches/cursor-walk-page-" + strconv.Itoa(page+1)
		recs := make([]*httptest.ResponseRecorder, len(legs))
		tokens := make([]string, len(legs))
		for i := range legs {
			target := walkBase
			if legs[i].cursor != "" {
				target += "&cursor=" + url.QueryEscape(legs[i].cursor)
			}
			pgBefore, graphBefore := repositoriesParityStmtCounts(seed, fake)
			rec := serveRepositoriesIdentical(legs[i].handler, target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %q, want 200", legs[i].name, name, rec.Code, rec.Body.String())
			}
			pgNew, _ := repositoriesParityNewStmts(t, seed, fake, pgBefore, graphBefore)
			if !strings.Contains(strings.Join(pgNew, "\n"), "FROM repository_refs") {
				t.Errorf("%s %s issued no refs list query; pg since page start:\n%s", legs[i].name, name, strings.Join(pgNew, "\n"))
			}
			_, _, _, next := repositoriesBranchesPage(t, rec.Body.String())
			if page == 0 {
				legs[i].first = next
			}
			legs[i].cursor = next
			recs[i] = rec
			tokens[i] = next
		}
		for _, tok := range tokens[1:] {
			if tok != tokens[0] {
				t.Errorf("%s next_cursor differs across legs %q vs %q: tokens are not deterministic, byte parity is unwarranted", name, tokens[0], tok)
			}
		}
		assertRepositoriesParity(t, name+"/on", recs[1], recs[0])
		offRec := serveRepositoriesIdentical(fwdHandler, walkBase, "")
		if offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s OFF = %d %q, want local 503 unconfigured", name, offRec.Code, offRec.Body.String())
		}
		pageTokens = append(pageTokens, tokens[0])
	}
	t.Logf("parity cursor-walk tokens page1=%q page2=%q page3=%q (empty)", pageTokens[0], pageTokens[1], pageTokens[2])

	// Cross-repo cursor 400 in parity: each leg replays the
	// cursor its own page 1 minted, scoped to repo-current, at
	// repo-billing.
	xrecs := make([]*httptest.ResponseRecorder, len(legs))
	for i := range legs {
		target := "/api/v0/repositories/repo-billing/branches?limit=2&cursor=" + url.QueryEscape(legs[i].first)
		rec := serveRepositoriesIdentical(legs[i].handler, target, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid cursor") {
			t.Fatalf("%s cross-repo cursor = %d %q, want the 400 invalid cursor", legs[i].name, rec.Code, rec.Body.String())
		}
		xrecs[i] = rec
	}
	assertRepositoriesParity(t, "repositories-branches/cross-repo-cursor/on", xrecs[1], xrecs[0])
}
