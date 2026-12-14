// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"strings"
	"testing"
)

// contentFilesSearchPrefix spells the route once for the corpus rows.
const contentFilesSearchPrefix = "/api/v0/content/files/search"

// contentFilesSearchCorpus is the files search corpus (#405): scoped
// and unscoped searches (the unscoped walk runs the readiness
// functions as the role), selectors, repository sets, limit and offset
// bounds, truncation, the resume cursor, budget_ms validation, the
// refused rank_cursor, LIKE metacharacters, store errors on a NUL byte,
// malformed bodies, and the trailing-slash twin. Complete pages only:
// the deterministic budget partial, the 100 ms lower bound, and the
// index-not-ready answers are in content_search_degraded_live_test.go.
// Rows that set budget_ms use the 10000 ms maximum so a slow runner
// cannot turn them partial.
var contentFilesSearchCorpus = contentOpCorpus{
	route: contentFilesSearchPrefix,
	seed:  seedContentSearchFiles,
	cases: []contentDifferentialCase{
		{contentFilesSearchPrefix, `{"repo_id":"repo-alpha","pattern":"hello"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"pattern":"hello"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"eshu/alpha","pattern":"hello"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-alpha","pattern":"hello","limit":1}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"searchrepo","query":"zebraquartz"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_ids":["repo-search"],"query":"zebraquartz","limit":2}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_ids":["repo-search","searchrepo","repo-alpha",""],"query":"zebraquartz"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":2}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":2,"offset":2}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":201}`, http.StatusOK},
		// Since coreserve v0.9.22 (bounded pagination) a limit below 1 is
		// refused with 400 ("limit must be >= 1"), no longer clamped.
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":0,"offset":-5}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","offset":10000}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","offset":10001}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","offset":10001}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","limit":2}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","limit":2,"offset":2}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","limit":201,"offset":10000}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","limit":2,"cursor":{"repo_id":"repo-search","relative_path":"search/a.txt"}}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","cursor":{}}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":10000}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":99}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":10001}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":0}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":null}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":"500"}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","budget_ms":500.5}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","budget_ms":500}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_ids":["repo-search"],"query":"zebraquartz","budget_ms":500}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","cursor":{"repo_id":"repo-search","relative_path":"search/a.txt"}}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","cursor":{}}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","cursor":{"entity_id":"e"}}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"zebraquartz","cursor":{"start_line":3}}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","rank_cursor":"start"}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"100%"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"under_score"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"back\\slash"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"zq"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"query":"nothingmatchesthis"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"nothingmatchesthis"}`, http.StatusOK},
		{contentFilesSearchPrefix, `{"repo_id":"no-such-repo","query":"zebraquartz"}`, http.StatusNotFound},
		{contentFilesSearchPrefix, `{"repo_id":"twin","query":"zebraquartz"}`, http.StatusConflict},
		{contentFilesSearchPrefix, `{"repo_ids":["repo-search","twin"],"query":"zebraquartz"}`, http.StatusConflict},
		{contentFilesSearchPrefix, `{"repo_id":"alpha\u0000","query":"zebraquartz"}`, http.StatusInternalServerError},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search","query":"zebra\u0000"}`, http.StatusInternalServerError},
		{contentFilesSearchPrefix, `{"query":"zebra\u0000"}`, http.StatusInternalServerError},
		{contentFilesSearchPrefix, `{"repo_id":"repo-search"}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":""}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":5}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":"x","limit":"2"}`, http.StatusBadRequest},
		{contentFilesSearchPrefix, `{"query":`, http.StatusBadRequest},
		{contentFilesSearchPrefix, ``, http.StatusBadRequest},
		{contentFilesSearchPrefix + "/", `{"repo_id":"repo-search","query":"zebraquartz"}`, http.StatusNotFound},
	},
	canary: []string{
		`{"query":"canary-selector-3a7c"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c"}`,
		`{"query":"canary/path-9b2f.go","cursor":{"repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go"}}`,
		`{"repo_id":"repo-canary-5e1d","query":"canary/path-9b2f.go"}`,
		`{"repo_ids":["repo-search","repo-alpha"],"query":"entity-canary-c4d2","limit":424242}`,
		`{"query":"canary/path-9b2f.go","budget_ms":424242}`,
		`{"query":"canary/path-9b2f.go","offset":434343}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c","rank_cursor":"entity-canary-c4d2"}`,
		`{"query":"canary-selector-3a7c\u0000"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c\u0000"}`,
		`{"repo_id":"canary-selector-3a7c\u0000","query":"canary/path-9b2f.go"}`,
		`{"query":"canary-selector-3a7c","cursor":{"repo_id":"repo-canary-5e1d\u0000","relative_path":"canary/path-9b2f.go"}}`,
	},
}

// contentSearchFiles are the search fixtures, in their own repository
// so no other corpus row's result changes: three files carrying the
// paging token, one carrying LIKE metacharacters, and one carrying a
// canary value so the canary searches hit and re-read snippets. No text
// matches "hello", "main", or "payment refund".
var contentSearchFiles = []struct{ path, content string }{
	{"search/a.txt", "zebraquartz first\nsecond line\n"},
	{"search/b.txt", "intro\nmiddle zebraquartz zq\n"},
	{"search/c.txt", "zebraquartz third, no newline"},
	{"search/meta.txt", "100% under_score back\\slash\n"},
	{"search/note.txt", "header\ncanary-selector-3a7c canary/path-9b2f.go\n"},
}

// seedContentSearchFiles plants the search repository scope and files.
// The entities search seed adds entities to the same repository.
func seedContentSearchFiles(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
    observed_at, ingested_at, status, payload)
VALUES ('repository:search', 'repository', 'git', 'search', 'git', 'search', now(), now(), 'active',
    '{"repo_id":"repo-search","name":"searchrepo","repo_slug":"eshu/searchrepo"}'::jsonb)`)
	for _, f := range contentSearchFiles {
		db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language,
    indexed_at, artifact_type)
VALUES ('repo-search', $1, 'c0ffee', $2, md5($2), $3, 'text', now(), NULL)`, f.path, f.content, strings.Count(f.content, "\n"))
	}
}
