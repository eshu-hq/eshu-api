// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "net/http"

// contentEntitiesSearchCorpus is the entities search corpus (#402):
// scoped and unscoped searches.
var contentEntitiesSearchCorpus = contentOpCorpus{
	route: "/api/v0/content/entities/search",
	cases: []contentDifferentialCase{
		{"/api/v0/content/entities/search", `{"repo_id":"repo-alpha","pattern":"main"}`, http.StatusOK},
		{"/api/v0/content/entities/search", `{"pattern":"main"}`, http.StatusOK},
	},
}
