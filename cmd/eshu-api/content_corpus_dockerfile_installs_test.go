// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "net/http"

// contentDockerfileInstallsCorpus is the dockerfile-installs search
// corpus (#400): a missing package, a scoped hit, and an unscoped
// search.
var contentDockerfileInstallsCorpus = contentOpCorpus{
	route: "/api/v0/content/dockerfile-installs/search",
	cases: []contentDifferentialCase{
		{"/api/v0/content/dockerfile-installs/search", `{"repo_id":"repo-alpha"}`, http.StatusBadRequest},
		{"/api/v0/content/dockerfile-installs/search", `{"package":"curl","repo_id":"repo-alpha"}`, http.StatusOK},
		{"/api/v0/content/dockerfile-installs/search", `{"package":"curl"}`, http.StatusOK},
	},
}
