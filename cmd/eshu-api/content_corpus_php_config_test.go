// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "net/http"

// contentPHPConfigCorpus is the php-config search corpus (#406): a
// missing directive, a scoped hit, and an unscoped search.
var contentPHPConfigCorpus = contentOpCorpus{
	route: "/api/v0/content/php-config/search",
	cases: []contentDifferentialCase{
		{"/api/v0/content/php-config/search", `{"repo_id":"repo-alpha"}`, http.StatusBadRequest},
		{"/api/v0/content/php-config/search", `{"directive":"memory_limit","repo_id":"repo-alpha","limit":10}`, http.StatusOK},
		{"/api/v0/content/php-config/search", `{"directive":"memory_limit","limit":10}`, http.StatusOK},
	},
}
