// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// Repositories L3 content-A canned worlds (epic #69,
// repositories wave, census
// docs/decisions/repositories-census.md L3): the L1 world plus
// the language/file/tree rows the by-language,
// language-inventory, and tree serves read. The fake PG
// dispatches live in api/repositories_content_fakes_test.go;
// the shaped graph is the shared L1 world.

// Content SHA fixtures: the tree's indexed ref is the first
// file's SHA in path order, and ref validation matches names
// and SHAs against the refs below.
const (
	repositoriesContentCurSHA    = "aaa000aaa000aaa000aaa000aaa000aaa000aaa0"
	repositoriesContentBillSHA   = "111aaa111aaa111aaa111aaa111aaa111aaa111a"
	repositoriesContentUnkSHA    = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	repositoriesContentStaleSHA  = "bbb111bbb111bbb111bbb111bbb111bbb111bbb1"
	repositoriesContentTagSHA    = "eee444eee444eee444eee444eee444eee444eee4"
	repositoriesContentHugeSHA   = "cc00cc00cc00cc00cc00cc00cc00cc00cc00cc00"
	repositoriesContentStaleName = "feature/a"
)

// repositoriesContentSeed is the canned PG world behind the
// shaped graph for the L3 corpora: language-diverse files with
// per-repo indexed times (language buckets, MAX(indexed_at),
// alias folding), catalog names for the by-language page
// decoration, and refs for the tree's ref validation
// (indexed main, stale branch, tag, and the ref-less
// repo-unknown 409). repo-notselected and repo-retired carry
// no files and no refs (empty-tree 200s).
func repositoriesContentSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	idx := seed.built.Add(-1 * time.Hour)
	file := func(repo, path, sha, lang string, lines int64) []any {
		return []any{repo, path, sha, "", "hash-" + path, lines, lang, ""}
	}
	seed.files = map[string][][]any{
		"repo-current": {
			file("repo-current", "README.md", repositoriesContentCurSHA, "markdown", 10),
			// Stored blank language: the pin filters the raw
			// column ('' never equals 'unknown'), while only
			// the inventory GROUP BY coalesces it into the
			// unknown bucket. The blank-fidelity test pins
			// both halves.
			file("repo-current", "LICENSE", repositoriesContentCurSHA, "", 5),
			file("repo-current", "cmd/api/main.go", repositoriesContentCurSHA, "go", 120),
			file("repo-current", "cmd/api/server.go", repositoriesContentCurSHA, "go", 200),
			file("repo-current", "infra/main.tf", repositoriesContentCurSHA, "terraform", 40),
			file("repo-current", "infra/vars.hcl", repositoriesContentCurSHA, "hcl", 12),
			file("repo-current", "web/app.tsx", repositoriesContentCurSHA, "tsx", 90),
			file("repo-current", "web/util.ts", repositoriesContentCurSHA, "typescript", 60),
		},
		"repo-billing": {
			file("repo-billing", "deploy/vars.tfvars", repositoriesContentBillSHA, "tfvars", 8),
			file("repo-billing", "lib/util.py", repositoriesContentBillSHA, "python", 70),
			file("repo-billing", "main.py", repositoriesContentBillSHA, "python", 110),
			file("repo-billing", "service.go", repositoriesContentBillSHA, "go", 95),
		},
		"repo-unknown": {
			file("repo-unknown", "app.js", repositoriesContentUnkSHA, "javascript", 30),
		},
	}
	seed.fileIndexedAt = map[string]any{
		"repo-current": idx,
		"repo-billing": idx.Add(30 * time.Minute),
		"repo-unknown": idx.Add(-30 * time.Minute),
	}
	// langCatalog decorates the by-language page the way the
	// pin's catalog CTE does; repos absent here coalesce to
	// their id, exactly like the SQL LEFT JOIN.
	seed.langCatalog = map[string][6]any{
		"repo-current": {"Current Svc", "/srv/acme/current", "/srv/acme/current", "https://example.com/acme/current", "acme/current", true},
		"repo-billing": {"billing-svc", "/srv/acme/billing", "/srv/acme/billing", "https://example.com/acme/billing", "acme/billing", true},
	}
	ref := func(name, kind, sha string, def bool, observed, indexed any) [6]any {
		return [6]any{name, kind, sha, def, observed, indexed}
	}
	obs := seed.built.Add(-2 * time.Hour)
	seed.refs = map[string][][6]any{
		"repo-current": {
			ref("main", "branch", repositoriesContentCurSHA, true, obs, idx),
			ref(repositoriesContentStaleName, "branch", repositoriesContentStaleSHA, false, obs, idx),
			ref("v1.0", "tag", repositoriesContentTagSHA, false, obs, time.Time{}),
		},
		"repo-billing": {
			ref("main", "branch", repositoriesContentBillSHA, true, obs, idx),
		},
	}
	return seed
}

// repositoriesContentGraph builds the shaped graph over repos
// plus extra rows (the cap seed's repo-huge), for corpora
// whose PG world references repositories outside the six
// canned graph rows.
func repositoriesContentGraph(t *testing.T, extra ...map[string]any) *repositoriesFakeGraph {
	t.Helper()
	fake := newRepositoriesFakeGraph(append(repositoriesSeedGraphRepos(), extra...))
	fake.edges = repositoriesSeedGraphEdges()
	return fake
}

// repositoriesContentMux builds the pinned library mux over
// seed and the shaped graph plus extra graph rows.
func repositoriesContentMux(t *testing.T, seed *repositoriesPGSeed, extra ...map[string]any) http.Handler {
	t.Helper()
	return repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), repositoriesContentGraph(t, extra...))
}

// repositoriesCapSeed is the dedicated cap-boundary world: one
// repository with 50,001 indexed files (50,000 go plus one
// python), so the 50,000-file tree cap is reachable
// hermetically. The python file sorts last, so a
// language-filtered read of the matching set stays far under
// the cap while the unfiltered read truncates — the honest
// cap-after-filter proof.
func repositoriesCapSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	idx := seed.built.Add(-1 * time.Hour)
	rows := make([][]any, 0, treeCapFileCount+1)
	for i := 0; i < treeCapFileCount; i++ {
		rows = append(rows, []any{
			"repo-huge", fmt.Sprintf("pkg/f%05d.go", i),
			repositoriesContentHugeSHA, "", "hash", int64(10), "go", "",
		})
	}
	rows = append(rows, []any{
		"repo-huge", "zzz/last.py",
		repositoriesContentHugeSHA, "", "hash", int64(10), "python", "",
	})
	seed.files = map[string][][]any{"repo-huge": rows}
	seed.fileIndexedAt = map[string]any{"repo-huge": idx}
	return seed
}

// repositoriesCapGraphRow is the graph row the cap seed's
// repository resolves through (selector and base ref legs).
func repositoriesCapGraphRow() map[string]any {
	return map[string]any{
		"id":              "repo-huge",
		"name":            "Huge Svc",
		"path":            "/srv/acme/huge",
		"local_path":      "/srv/acme/huge",
		"remote_url":      "https://example.com/acme/huge",
		"repo_slug":       "acme/huge",
		"has_remote":      true,
		"evidence_source": "projector/canonical",
	}
}

// treeCapFileCount is the per-language go file count in the
// cap seed; plus the one python file the world holds
// TreeFileLimit+1 files, one past the pin's 50,000-file cap.
const treeCapFileCount = 50000
