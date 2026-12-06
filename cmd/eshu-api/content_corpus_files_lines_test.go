// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "net/http"

// contentFilesLinesCorpus is the files lines corpus (#403) over the
// newline-terminated src/main.go (stored line_count 7, split count 8),
// the unterminated notes/plain.txt (line_count 2, split count 3), and
// the empty notes/empty.txt (split count 1): ranges, both clamps, the
// empty-range branches (end_line == start_line - 1 and start_line >=
// split count + 1), start_line = line_count + 1 on the terminated file
// (inside the file: one empty segment), selector errors (a failed lookup
// 500 on a NUL byte included), malformed
// bodies, and the trailing-slash twin. Under coreserve v0.9.5
// (eshu-hq/eshu#12041), inverted ranges (1 <= end_line <= start_line - 2
// inside the file) no longer panic and return 200 OK with empty content
// and line_count 0, so those rows live in the differential corpus too.
var contentFilesLinesCorpus = contentOpCorpus{
	route: "/api/v0/content/files/lines",
	cases: []contentDifferentialCase{
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":2,"end_line":5}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go"}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":1,"end_line":1}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":5,"end_line":5}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":0,"end_line":999}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":-3,"end_line":2}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":3,"end_line":0}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":3,"end_line":-1}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":1,"end_line":9223372036854775807}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":5,"end_line":4}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":5,"end_line":2}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":0}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":8}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":7}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":6}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":1}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":9,"end_line":0}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":9,"end_line":2}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":100,"end_line":200}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":9223372036854775807}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"notes/plain.txt","start_line":3,"end_line":3}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"notes/plain.txt","start_line":2,"end_line":1}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"notes/plain.txt","start_line":3,"end_line":1}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"notes/plain.txt","start_line":4,"end_line":0}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"notes/empty.txt","start_line":1,"end_line":1}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"notes/empty.txt","start_line":2,"end_line":5}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"alpha","relative_path":"src/main.go","start_line":2,"end_line":3}`, http.StatusOK},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"missing.go","start_line":1,"end_line":2}`, http.StatusNotFound},
		{"/api/v0/content/files/lines", `{"repo_id":"no-such-repo","relative_path":"src/main.go","start_line":1,"end_line":2}`, http.StatusNotFound},
		{"/api/v0/content/files/lines", `{"repo_id":"twin","relative_path":"src/main.go","start_line":1,"end_line":2}`, http.StatusConflict},
		{"/api/v0/content/files/lines", `{"repo_id":"alpha\u0000","relative_path":"src/main.go","start_line":1,"end_line":2}`, http.StatusInternalServerError},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","start_line":1,"end_line":2}`, http.StatusBadRequest},
		{"/api/v0/content/files/lines", `{"relative_path":"src/main.go","start_line":1,"end_line":2}`, http.StatusBadRequest},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":"2"}`, http.StatusBadRequest},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":2.5}`, http.StatusBadRequest},
		{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","end_line":1e30}`, http.StatusBadRequest},
		{"/api/v0/content/files/lines", `[`, http.StatusBadRequest},
		{"/api/v0/content/files/lines/", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":2,"end_line":5}`, http.StatusNotFound},
	},
	canary: []string{
		`{"repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go","start_line":424242,"end_line":434343}`,
		`{"repo_id":"canary-selector-3a7c","relative_path":"canary/path-9b2f.go","start_line":424242,"end_line":434343}`,
		`{"repo_id":"repo-canary-5e1d\u0000","relative_path":"canary/path-9b2f.go","start_line":424242,"end_line":434343}`,
	},
}
