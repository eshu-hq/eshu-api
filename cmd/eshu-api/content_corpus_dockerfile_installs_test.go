// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const contentDockerfileInstallsPath = "/api/v0/content/dockerfile-installs/search"

// contentDockerfileInstallsCorpus is the dockerfile-installs search
// corpus (#400): hits scoped, unscoped, and over two repositories;
// selector forms; the default, smallest, and largest limit; a truncated
// page and a keyset resume; the 256-byte package cap, spaces, and
// control characters; cursor shape, scope-hash mismatch, and store
// errors; selector misses, ambiguity, and a failed lookup; and the
// trailing-slash twin.
var contentDockerfileInstallsCorpus = contentOpCorpus{
	route:  contentDockerfileInstallsPath,
	seed:   seedContentDockerfileInstalls,
	cases:  contentDockerfileCases(),
	canary: contentDockerfileCanary(),
}

// contentDockerfileBasis is the cursor scope hash the pinned library
// computes over the package and the sorted repository ids
// (dockerfileInstallCursorBasis, contentread/dockerfile_install_search.go).
// A cursor must carry it, so the corpus computes it; a library that
// hashes differently turns the 200 resume rows into 400 and fails.
func contentDockerfileBasis(name string, repoIDs ...string) string {
	ids := slices.Clone(repoIDs)
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(name + "\x00" + strings.Join(ids, "\x00")))
	return fmt.Sprintf("%x", sum)
}

// contentDockerfileCursorBody is a request body for name scoped to
// repoID ("" is unscoped) resuming after the given sort key. The path
// and entity id are inserted as JSON string content, so a \u0000 escape
// reaches the library as a NUL byte.
func contentDockerfileCursorBody(name, repoID, afterRepo, afterPath string, afterLine int64, afterID string) string {
	scope, ids := "", []string(nil)
	if repoID != "" {
		scope, ids = `"repo_id":"`+repoID+`",`, []string{repoID}
	}
	return fmt.Sprintf(`{"package":"%s",%s"limit":2,"cursor":{"basis":"%s","repo_id":"%s","relative_path":"%s","start_line":%d,"entity_id":"%s"}}`,
		name, scope, contentDockerfileBasis(name, ids...), afterRepo, afterPath, afterLine, afterID)
}

// contentDockerfileCases are the differential rows.
func contentDockerfileCases() []contentDifferentialCase {
	row := func(want int, body string) contentDifferentialCase {
		return contentDifferentialCase{contentDockerfileInstallsPath, body, want}
	}
	ok := func(body string) contentDifferentialCase { return row(http.StatusOK, body) }
	bad := func(body string) contentDifferentialCase { return row(http.StatusBadRequest, body) }
	return []contentDifferentialCase{
		bad(`{"repo_id":"repo-alpha"}`),
		ok(`{"package":"curl","repo_id":"repo-alpha"}`),
		ok(`{"package":"curl"}`),
		ok(`{"package":"  curl\t","repo_id":"repo-alpha"}`),
		ok(`{"package":"curl","repo_id":"alpha"}`),
		ok(`{"package":"curl","repo_id":"eshu/alpha"}`),
		ok(`{"package":"curl","repo_ids":["repo-alpha","repo-beta"]}`),
		ok(`{"package":"curl","repo_ids":["repo-beta","alpha","repo-alpha"]}`),
		ok(`{"package":"curl","repo_ids":[]}`),
		ok(`{"package":"curl","repo_id":"repo-alpha","limit":0}`),
		ok(`{"package":"curl","limit":1}`),
		ok(`{"package":"curl","limit":50}`),
		ok(`{"package":"curl","repo_id":"repo-alpha","extra":true}`),
		ok(`{"package":"no-such-package","repo_id":"repo-alpha"}`),
		ok(`{"package":"` + strings.Repeat("p", 256) + `"}`),
		ok(`{"package":"` + strings.Repeat("é", 128) + `"}`),
		ok(contentDockerfileCursorBody("curl", "", "repo-alpha", "Dockerfile", 2, "df-curl-1")),
		ok(contentDockerfileCursorBody("curl", "repo-alpha", "repo-alpha", "Dockerfile", 2, "df-curl-1")),
		ok(contentDockerfileCursorBody("curl", "", "repo-zzz", "Dockerfile", 1, "df-none")),
		bad(`{"package":""}`),
		bad(`{"package":"   "}`),
		bad(`{"package":"` + strings.Repeat("p", 257) + `"}`),
		bad(`{"package":"` + strings.Repeat("é", 129) + `"}`),
		bad(`{"package":"two words"}`),
		bad(`{"package":"tab\there"}`),
		bad(`{"package":"nbsp here"}`),
		bad(`{"package":"bell\u0007"}`),
		bad(`{"package":"nul\u0000"}`),
		bad(`{"package":"curl","limit":-1}`),
		bad(`{"package":"curl","limit":51}`),
		bad(`{"package":"curl","limit":"10"}`),
		bad(`{"package":"curl","limit":99999999999999999999}`),
		bad(`{"package":"curl","repo_id":"repo-alpha","repo_ids":["repo-beta"]}`),
		bad(`{"package":"curl","cursor":{}}`),
		bad(`{"package":"curl","cursor":"opaque"}`),
		bad(strings.Replace(contentDockerfileCursorBody("curl", "", "repo-alpha", "Dockerfile", 2, "df-curl-1"), `"start_line":2`, `"start_line":0`, 1)),
		// The basis binds the cursor to the package and the scope.
		bad(strings.Replace(contentDockerfileCursorBody("curl", "", "repo-alpha", "Dockerfile", 2, "df-curl-1"), `"package":"curl"`, `"package":"git"`, 1)),
		bad(strings.Replace(contentDockerfileCursorBody("curl", "repo-alpha", "repo-alpha", "Dockerfile", 2, "df-curl-1"), `"repo_id":"repo-alpha",`, `"repo_id":"repo-beta",`, 1)),
		bad(`{"package":`),
		bad(``),
		row(http.StatusNotFound, `{"package":"curl","repo_id":"no-such-repo"}`),
		row(http.StatusNotFound, `{"package":"curl","repo_ids":["repo-alpha","no-such-repo"]}`),
		row(http.StatusNotFound, `{"package":"curl","repo_id":"https://git.example.invalid/eshu/alpha.git"}`),
		row(http.StatusConflict, `{"package":"curl","repo_id":"twin"}`),
		row(http.StatusConflict, `{"package":"curl","repo_ids":["twin"]}`),
		row(http.StatusInternalServerError, `{"package":"curl","repo_id":"alpha\u0000"}`),
		// A canonical id runs no lookup, so the NUL reaches the page query.
		row(http.StatusInternalServerError, `{"package":"curl","repo_ids":["repo-alpha\u0000"]}`),
		row(http.StatusInternalServerError, contentDockerfileCursorBody("curl", "", "repo-alpha", `Dockerfile\u0000`, 2, "df-curl-1")),
		// start_line past int4: pgx refuses to encode the argument.
		row(http.StatusInternalServerError, contentDockerfileCursorBody("curl", "", "repo-alpha", "Dockerfile", 4294967296, "df-curl-1")),
		{contentDockerfileInstallsPath + "/", `{"package":"curl","repo_id":"repo-alpha"}`, http.StatusNotFound},
	}
}

// contentDockerfileCanary are the telemetry-proof bodies: every answer
// class (hit, 404, 400, selector 500, store 500) with request-body
// canary values, the cursor fields included. A cursor start_line past
// int4 fails pgx argument encoding; since the v0.8.2 parent
// (eshu-hq/eshu#12068) the connector's postgres.store.error record
// withholds the driver text that quoted it, so that body is a plain
// canary here and the former log carve-out is gone.
func contentDockerfileCanary() []string {
	return []string{
		`{"package":"canary/path-9b2f.go","repo_id":"repo-canary-5e1d"}`,
		`{"package":"entity-canary-c4d2","repo_id":"canary-selector-3a7c"}`,
		`{"package":"canary/path-9b2f.go","repo_id":"canary-selector-3a7c\u0000"}`,
		`{"package":"canary/path-9b2f.go","repo_ids":["repo-canary-5e1d\u0000"]}`,
		contentDockerfileCursorBody("canary/path-9b2f.go", "repo-canary-5e1d", "repo-canary-5e1d", `canary/path-9b2f.go\u0000`, 424242, "entity-canary-c4d2"),
		contentDockerfileCursorBody("canary/path-9b2f.go", "repo-canary-5e1d", "repo-canary-5e1d", "canary/path-9b2f.go", 4242424242, "entity-canary-c4d2"),
		`{"package":"canary-selector-3a7c","limit":424242}`,
		`{"package":"canary/path-9b2f.go with spaces","repo_id":"repo-canary-5e1d"}`,
		`{"package":"canary/path-9b2f.go","cursor":{"basis":"canary-selector-3a7c","repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go","start_line":434343,"entity_id":"entity-canary-c4d2"}}`,
		`{"package":"entity-canary-c4d2","limit":"434343"}`,
		`{"package":"canary-selector-3a7c",`,
	}
}

// contentDockerfileInstalls are the seeded install entities: three curl
// rows in repo-alpha and two in repo-beta, so a page of one truncates
// and the keyset crosses a repository boundary, and one git row.
var contentDockerfileInstalls = []struct {
	id, repo, path, name, metadata string
	line                           int
}{
	{"df-curl-1", "repo-alpha", "Dockerfile", "curl", `{"manager":"apk","category":"system","stage":"build"}`, 2},
	{"df-curl-2", "repo-alpha", "Dockerfile", "curl", `{"manager":"apk","category":"system","stage":"runtime","version":"8.5.0-r0"}`, 7},
	{"df-curl-3", "repo-alpha", "build/Dockerfile.ci", "curl", `{}`, 3},
	{"df-curl-4", "repo-beta", "Dockerfile", "curl", `{"manager":"apt","category":"system","stage":""}`, 2},
	{"df-curl-5", "repo-beta", "tools/Dockerfile", "curl", `{"manager":"apt","version":null}`, 4},
	{"df-git-1", "repo-alpha", "Dockerfile", "git", `{"manager":"apk"}`, 2},
}

// seedContentDockerfileInstalls plants the install entities and the
// repo-beta scope. The rows carry no source text, so no other
// operation's content pattern matches them.
func seedContentDockerfileInstalls(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
    observed_at, ingested_at, status, payload)
VALUES ('repository:beta', 'repository', 'git', 'beta', 'git', 'beta', now(), now(), 'active',
    '{"repo_id":"repo-beta","name":"beta"}'::jsonb)`)
	for _, e := range contentDockerfileInstalls {
		db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line,
    language, source_cache, metadata, indexed_at)
VALUES ($1, $2, $3, 'DockerfileInstall', $4, $5, $5, 'dockerfile', '', $6::jsonb, now())`, e.id, e.repo, e.path, e.name, e.line, e.metadata)
	}
}
