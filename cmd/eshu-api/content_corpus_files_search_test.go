// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "net/http"

// contentFilesSearchCorpus is the files search corpus (#405): scoped
// and unscoped searches (the unscoped walk runs the readiness
// functions as the role), selectors, and limit.
var contentFilesSearchCorpus = contentOpCorpus{
	route: "/api/v0/content/files/search",
	cases: []contentDifferentialCase{
		{"/api/v0/content/files/search", `{"repo_id":"repo-alpha","pattern":"hello"}`, http.StatusOK},
		{"/api/v0/content/files/search", `{"pattern":"hello"}`, http.StatusOK},
		{"/api/v0/content/files/search", `{"repo_id":"eshu/alpha","pattern":"hello"}`, http.StatusOK},
		{"/api/v0/content/files/search", `{"repo_id":"repo-alpha","pattern":"hello","limit":1}`, http.StatusOK},
	},
}
