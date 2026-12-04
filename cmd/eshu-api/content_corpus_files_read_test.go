// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"strings"
	"testing"
)

// contentFilesReadCorpus is the files read corpus (#404): hits through
// every selector form, misses, selector errors, malformed bodies, the
// seeded empty and unterminated files, and the trailing-slash twin.
// Its seed plants the point-read fixtures the files lines corpus reads
// too.
var contentFilesReadCorpus = contentOpCorpus{
	route: "/api/v0/content/files/read",
	seed:  seedContentPointReads,
	cases: []contentDifferentialCase{
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":" repo-alpha ","relative_path":"src/main.go"}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":"alpha","relative_path":"src/main.go"}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":"eshu/alpha","relative_path":"src/main.go"}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"Dockerfile","extra":1}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"notes/empty.txt"}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"notes/plain.txt"}`, http.StatusOK},
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"missing.go"}`, http.StatusNotFound},
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"./src/main.go"}`, http.StatusNotFound},
		{"/api/v0/content/files/read", `{"repo_id":"repository:alpha","relative_path":"src/main.go"}`, http.StatusNotFound},
		{"/api/v0/content/files/read", `{"repo_id":"no-such-repo","relative_path":"src/main.go"}`, http.StatusNotFound},
		{"/api/v0/content/files/read", `{"repo_id":"twin","relative_path":"src/main.go"}`, http.StatusConflict},
		{"/api/v0/content/files/read", `{"repo_id":`, http.StatusBadRequest},
		{"/api/v0/content/files/read", ``, http.StatusBadRequest},
		{"/api/v0/content/files/read", `{"repo_id":7,"relative_path":"src/main.go"}`, http.StatusBadRequest},
		{"/api/v0/content/files/read", `{"repo_id":"repo-alpha"}`, http.StatusBadRequest},
		{"/api/v0/content/files/read", `{"relative_path":"src/main.go"}`, http.StatusBadRequest},
		{"/api/v0/content/files/read", `{"repo_id":"   ","relative_path":"src/main.go"}`, http.StatusNotFound},
		{"/api/v0/content/files/read/", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`, http.StatusNotFound},
	},
	canary: []string{
		`{"repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go"}`,
		`{"repo_id":"canary-selector-3a7c","relative_path":"canary/path-9b2f.go"}`,
		`{"repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go\u0000"}`,
		`{"repo_id":"canary-selector-3a7c\u0000","relative_path":"canary/path-9b2f.go"}`,
	},
}

// contentPointFiles are the point-read fixtures beyond the base corpus:
// an empty file and one with no trailing newline (split count 3, stored
// line_count 2), next to the newline-terminated src/main.go.
var contentPointFiles = []struct{ path, content string }{
	{"notes/empty.txt", ""},
	{"notes/plain.txt", "alpha\nbeta\ngamma"},
}

// seedContentPointReads plants the point-read fixtures and two
// repository scopes that share the name "twin", so that selector is
// ambiguous (409). No fixture text matches a search corpus pattern or
// the rerank query.
func seedContentPointReads(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
    observed_at, ingested_at, status, payload)
VALUES ('repository:twin-a', 'repository', 'git', 'twin-a', 'git', 'twin-a', now(), now(), 'active',
        '{"repo_id":"repo-twin-a","name":"twin"}'::jsonb),
       ('repository:twin-b', 'repository', 'git', 'twin-b', 'git', 'twin-b', now(), now(), 'active',
        '{"repo_id":"repo-twin-b","name":"twin"}'::jsonb)`)
	for _, f := range contentPointFiles {
		db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language,
    indexed_at, artifact_type)
VALUES ('repo-alpha', $1, 'c0ffee', $2, md5($2), $3, 'text', now(), NULL)`, f.path, f.content, strings.Count(f.content, "\n"))
	}
}
