// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"
)

// Repositories L4 content-B canned world (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L4): the L3
// content seed plus the content bytes the content serve reads
// (UTF-8 text, non-UTF-8 binary, the 1 MiB truncation boundary
// with a multibyte straddler), the coverage aggregates the
// coverage and stats serves read (file counts, language
// buckets, entity type distribution, indexed times), and the
// refs the ref-validation legs read. The L3 corpora never run
// over this seed, so the extra rows cannot move L3 bytes.

// contentBMaxBytes is the pin's per-file byte cap
// (repository ContentMaxBytes, 1 MiB): files at or under it
// serve whole, files over it truncate with truncated=true.
// The pin's truncateUTF8 cuts back to the last complete rune
// boundary, so the multibyte-boundary file below pins the
// cut-back, not just the byte cap.
const contentBMaxBytes = 1 << 20

// contentBMainGo is the served text file: the parity suite
// asserts its bytes round-trip with this exact size.
const contentBMainGo = "package api\n\n// served bytes\nfunc Main() {}\n"

// repositoriesContentBSeed is the canned PG world behind the
// shaped graph for the L4 corpora: every L3 row plus content
// bytes on the served files and coverage evidence per repo.
// repo-current carries the text, binary, huge, exact-cap, and
// multibyte-boundary files with refs (indexed main, stale
// branch, stale tag); repo-billing a small covered set;
// repo-unknown one file and no refs (ref-less 409 worlds);
// repo-notselected and repo-retired neither files nor refs
// (empty coverage and null-count stats worlds).
func repositoriesContentBSeed() *repositoriesPGSeed {
	seed := repositoriesContentSeed()
	setContent := func(repo, path, content string) {
		for i, row := range seed.files[repo] {
			if p, _ := row[1].(string); p == path {
				row[3] = content
				seed.files[repo][i] = row
			}
		}
	}
	addFile := func(repo, path, sha, content, lang string) {
		seed.files[repo] = append(seed.files[repo], []any{
			repo, path, sha, content, "hash-" + path, int64(10), lang, "",
		})
	}
	setContent("repo-current", "cmd/api/main.go", contentBMainGo)
	setContent("repo-current", "cmd/api/server.go", "package api\n\n// second served file\n")
	setContent("repo-billing", "main.py", "print(\"billing\")\n")
	// Non-UTF-8 bytes serve base64-encoded with the original
	// size, never truncated (the raw cut is tiny).
	addFile("repo-current", "bin/blob.bin", repositoriesContentCurSHA, "\x00\x01\x02\xff\xfe\xfd binary", "")
	// Over the cap: truncates with truncated=true and the
	// original size.
	addFile("repo-current", "data/huge.txt", repositoriesContentCurSHA, strings.Repeat("x", contentBMaxBytes+10), "text")
	// Exactly the cap: serves whole with truncated=false.
	addFile("repo-current", "data/exact.txt", repositoriesContentCurSHA, strings.Repeat("e", contentBMaxBytes), "text")
	// One byte over the cap landing mid-rune: the pin cuts
	// back over the incomplete trailing rune, so the served
	// text is one byte under the cap and still valid UTF-8.
	addFile("repo-current", "data/multi.txt", repositoriesContentCurSHA, strings.Repeat("a", contentBMaxBytes-1)+"é", "text")

	// Coverage evidence: honest per-repo file counts (the
	// pin's count leg reads these, not the list window), the
	// coalesced language buckets in pin order (count DESC,
	// language ASC), and the entity type distribution with
	// indexed times.
	seed.fileCount = map[string]int64{}
	seed.fileLanguages = map[string][][]any{}
	for repo, rows := range seed.files {
		seed.fileCount[repo] = int64(len(rows))
		counts := map[string]int64{}
		for _, row := range rows {
			lang, _ := row[6].(string)
			if lang == "" {
				lang = "unknown"
			}
			counts[lang]++
		}
		var buckets [][]any
		for lang, n := range counts {
			buckets = append(buckets, []any{lang, n})
		}
		sort.Slice(buckets, func(i, j int) bool {
			ni := buckets[i][1].(int64)
			nj := buckets[j][1].(int64)
			if ni != nj {
				return ni > nj
			}
			return buckets[i][0].(string) < buckets[j][0].(string)
		})
		seed.fileLanguages[repo] = buckets
	}
	idx := seed.built.Add(-1 * time.Hour)
	seed.entityRows = map[string][][]any{
		"repo-current": {
			{"function", int64(5), idx},
			{"type", int64(2), idx},
		},
		"repo-billing": {
			{"function", int64(1), idx},
		},
	}
	return seed
}

// repositoriesContentBMux builds the pinned library mux over
// the L4 seed and the shaped graph plus extra graph rows.
func repositoriesContentBMux(t *testing.T, seed *repositoriesPGSeed, extra ...map[string]any) http.Handler {
	t.Helper()
	return repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), repositoriesContentGraph(t, extra...))
}
