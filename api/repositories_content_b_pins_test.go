// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// Repositories L4 content-B error-over-fallback and fake-fidelity
// pins (epic #69, repositories wave, census
// docs/decisions/repositories-census.md L4): the failing
// coverage serve never reaches the graph on any of its four
// content-store sub-legs, graph failures on the
// coverage/stats/content graph legs answer their fixed 500s
// with zero core contact, the nil-store fallback serves
// seed-derived graph numbers, the content-fallback identity
// serves 200s, over-cap binary follows the pin's truncateUTF8,
// and stored-blank languages keep the pin's coalesce-only
// bucket. Red-first: each case below failed before its fake or
// seed arm existed.

// TestRepositoriesCoverageReadErrorIssuesNoGraphStatements
// pins the pin's error-over-fallback decision per failing
// sub-leg: with the content coverage read forced to fail at
// each of its four statements in turn, the local leg answers
// the 500 "repository coverage query failed" and issues zero
// graph statements on the failing serve — the fallback runs
// only when the store is absent, never on a read failure.
func TestRepositoriesCoverageReadErrorIssuesNoGraphStatements(t *testing.T) {
	t.Parallel()

	for _, frag := range []string{
		"SELECT count(*) FROM content_files",
		"max(indexed_at)",
		"coalesce(language, 'unknown') as language",
		"FROM content_entities",
	} {
		t.Run(frag, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesContentBSeed()
			seed.fail = map[string]error{frag: errors.New("repositories-l4-forced-read-failure")}
			fake := repositoriesContentGraph(t)
			_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake), true)
			before := len(fake.stmts)
			rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/coverage", "")
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "repository coverage query failed") {
				t.Fatalf("coverage read error at %q = %d %q, want the 500 shape, never the fallback", frag, rec.Code, rec.Body.String())
			}
			if got := len(fake.stmts) - before; got != 0 {
				t.Errorf("failing coverage serve issued %d graph statements, want 0 (fallback never runs on a read failure)", got)
			}
			seed.mu.Lock()
			joined := strings.Join(seed.stmts, "\n")
			seed.mu.Unlock()
			if !strings.Contains(joined, frag) {
				t.Errorf("failing coverage serve never issued its %q sub-leg; issued:\n%s", frag, joined)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "repositories l4 failing coverage "+frag)
		})
	}
}

// TestRepositoriesL4GraphErrorShapes pins the fixed 500s for
// graph failures on the three routes' graph legs: the content
// and stats base-row reads fail closed (never the content
// fallback), and the coverage selector and nil-store fallback
// graph reads fail closed too. Backend text never leaks.
func TestRepositoriesL4GraphErrorShapes(t *testing.T) {
	t.Parallel()

	const marker = "repositories-l4-forced-graph-failure"
	for _, tc := range []struct {
		name   string
		target string
		frag   string
		nilDB  bool
		status int
		want   string
	}{
		{"content base row", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", "{id: $repo_id}", false, http.StatusInternalServerError, "repository content lookup failed"},
		{"stats base row", "/api/v0/repositories/repo-current/stats", "{id: $repo_id}", false, http.StatusInternalServerError, "repository stats query failed"},
		// The selector stage maps a graph failure to the
		// selector contract's fixed 500 (pin
		// selector.WriteLookupFailure), not the coverage
		// message — the coverage message covers the
		// coverage-read stage below.
		{"coverage selector", "/api/v0/repositories/billing-svc/coverage", "$repo_selector", false, http.StatusInternalServerError, "repository selector lookup failed"},
		{"coverage graph stats", "/api/v0/repositories/repo-current/coverage", "REPO_CONTAINS", true, http.StatusInternalServerError, "repository coverage query failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesContentBSeed()
			fake := repositoriesContentGraph(t)
			fake.fail = map[string]error{tc.frag: errors.New(marker)}
			if tc.nilDB {
				mux := repositoriesNilDBMux(t, fake)
				got := serveRepositoriesIdentical(mux, tc.target, "")
				if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.want) {
					t.Fatalf("%s = %d %q, want %d containing %q", tc.name, got.Code, got.Body.String(), tc.status, tc.want)
				}
				if strings.Contains(got.Body.String(), marker) {
					t.Errorf("%s body leaks backend text: %q", tc.name, got.Body.String())
				}
				return
			}
			_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake), true)
			got := serveRepositoriesIdentical(handler, tc.target, "")
			if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.want) {
				t.Fatalf("%s = %d %q, want %d containing %q", tc.name, got.Code, got.Body.String(), tc.status, tc.want)
			}
			if strings.Contains(got.Body.String(), marker) {
				t.Errorf("%s body leaks backend text: %q", tc.name, got.Body.String())
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, "repositories l4 graph error "+tc.name)
		})
	}
}

// TestRepositoriesCoverageBlankLanguageBucket pins the pin's
// coalesce-only coverage semantics for stored-blank
// languages: the seed's blank rows serve the "" bucket (real
// PG groups the raw column, no NULLIF), while stats drops the
// blank from its language names.
func TestRepositoriesCoverageBlankLanguageBucket(t *testing.T) {
	t.Parallel()
	handler := mustRepositoriesContentBHandler(t)

	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/coverage", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("coverage = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	// Four stored-blank rows (LICENSE, the small binary, and
	// the two over-cap binaries) group into the "" bucket;
	// no row is folded into "unknown" (that fold is the
	// inventory SQL's NULLIF, a different statement).
	if !strings.Contains(rec.Body.String(), `{"file_count":4,"language":""}`) {
		t.Errorf("coverage lacks the blank bucket: %.600q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"language":"unknown"`) {
		t.Errorf("coverage folds blanks into unknown: %.600q", rec.Body.String())
	}

	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/stats", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stats = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"languages":["text","go","hcl","markdown","terraform","tsx","typescript"]`) {
		t.Errorf("stats languages carry the blank or wrong order: %.600q", rec.Body.String())
	}
}

// TestRepositoriesL4ContentFallbackIdentity pins the
// content-fallback identity success: with the canonical repo
// absent from the graph (no base row), content and stats
// resolve through the content catalog and answer the same 200
// shapes as the graph-pathed serves.
func TestRepositoriesL4ContentFallbackIdentity(t *testing.T) {
	t.Parallel()
	seed := repositoriesContentBFallbackSeed()
	fake := repositoriesContentGraph(t)

	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	pgBefore, graphBefore := repositoriesParityStmtCounts(seed, fake)
	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-fallback/content?path=notes.txt", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback content = %d %q, want the 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"path":"notes.txt"`, `"encoding":"utf-8"`, `"content":"fallback\n"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("fallback content lacks %s: %.500q", want, rec.Body.String())
		}
	}
	pgNew, graphNew := repositoriesParityNewStmts(t, seed, fake, pgBefore, graphBefore)
	if joined := strings.Join(pgNew, "\n"); !strings.Contains(joined, "local_path' = $1") || !strings.Contains(joined, "AND relative_path = $2") {
		t.Errorf("fallback content issued no catalog+file PG reads; pg:\n%s", strings.Join(pgNew, "\n"))
	}
	if len(graphNew) != 1 {
		t.Errorf("fallback content issued %d graph statements, want exactly the base-row miss", len(graphNew))
	}

	rec = serveRepositoriesIdentical(library, "/api/v0/repositories/repo-fallback/stats", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback stats = %d %q, want the 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"id":"repo-fallback"`, `"file_count":1`, `"entity_count":2`,
		`"source_backend":"content_store"`, `"whole_graph_traversal":false`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("fallback stats lacks %s: %.600q", want, rec.Body.String())
		}
	}

	runRepositoriesDualDifferentialWithSeed(t, "repositories-fallback-identity", []repositoriesParityInput{
		{"fallback content", "/api/v0/repositories/repo-fallback/content?path=notes.txt", ""},
		{"fallback stats", "/api/v0/repositories/repo-fallback/stats", ""},
	}, repositoriesContentBFallbackSeed())
}

// TestRepositoriesContentOverCapBinary pins the pin's
// truncateUTF8 for over-cap non-UTF-8: an all-0xFF file past
// the cap truncates to empty (the invalid suffix run strips
// entirely) and serves utf-8 with truncated=true, while a
// just-under-cap mixed binary serves whole base64 with
// truncated=false.
func TestRepositoriesContentOverCapBinary(t *testing.T) {
	t.Parallel()
	handler := mustRepositoriesContentBHandler(t)

	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=bin/overcap-ff.bin", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("over-cap binary = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"encoding":"utf-8"`, `"content":""`, `"truncated":true`, `"size":1048586`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("over-cap binary lacks %s: %.400q", want, rec.Body.String())
		}
	}

	rec = serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/content?path=bin/mixed-capminus1.bin", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mixed binary = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	raw := repositoriesContentMixedBinary()
	for _, want := range []string{
		`"encoding":"base64"`, `"truncated":false`, `"size":` + itoa(len(raw)),
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("mixed binary lacks %s: %.400q", want, rec.Body.String())
		}
	}
	if got := contentPayload(t, rec.Body.String()); got != raw {
		t.Errorf("mixed binary round-trips %d bytes, want the whole %d", len(got), len(raw))
	}
}
