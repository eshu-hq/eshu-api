// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const contentPHPConfigPath = "/api/v0/content/php-config/search"

// contentPHPConfigCorpus is the php-config search corpus (#406): the
// directive and mode forms, scoped and unscoped, selector forms, the
// default, smallest, and largest limit, a truncated page and a cursor
// resume; the exactly-one rule, name and mode validation (credential
// names included); the opaque cursor's length cap, encoding, shape, and
// binding to the query; selector misses, ambiguity, and a failed
// lookup; store errors; and the trailing-slash twin.
var contentPHPConfigCorpus = contentOpCorpus{
	route:  contentPHPConfigPath,
	seed:   seedContentPHPConfig,
	cases:  contentPHPConfigCases(),
	canary: contentPHPConfigCanary(),
}

// contentPHPCursor is the opaque cursor spelling of the pinned library
// (querycontract.PHPConfigCursor as unpadded URL base64). The string
// fields are inserted as JSON string content, so a \u0000 escape
// reaches the library as a NUL byte.
func contentPHPCursor(name, filterRepo, repo, path string, line int64, id string) string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil,
		`{"name":"%s","filter_repo_id":"%s","repo_id":"%s","relative_path":"%s","start_line":%d,"entity_id":"%s"}`,
		name, filterRepo, repo, path, line, id))
}

// contentPHPLongCursor is a well-formed unscoped memory_limit cursor of
// exactly encoded bytes (its path is padded). It panics on a length
// unpadded base64 cannot have (one past a multiple of four).
func contentPHPLongCursor(encoded int) string {
	for pad := 1; ; pad++ {
		c := contentPHPCursor("php_directive:memory_limit", "", "repo-alpha", strings.Repeat("p", pad), 1, "php-mem-1")
		switch {
		case len(c) == encoded:
			return c
		case len(c) > encoded:
			panic(fmt.Sprintf("no %d-byte cursor", encoded))
		}
	}
}

// contentPHPConfigCases are the differential rows.
func contentPHPConfigCases() []contentDifferentialCase {
	row := func(want int, body string) contentDifferentialCase {
		return contentDifferentialCase{contentPHPConfigPath, body, want}
	}
	ok := func(body string) contentDifferentialCase { return row(http.StatusOK, body) }
	bad := func(body string) contentDifferentialCase { return row(http.StatusBadRequest, body) }
	mem := `"directive":"memory_limit"`
	after := contentPHPCursor("php_directive:memory_limit", "", "repo-alpha", "config/php.ini", 1, "php-mem-1")
	scoped := contentPHPCursor("php_directive:memory_limit", "repo-alpha", "repo-alpha", "config/php.ini", 1, "php-mem-1")
	withCursor := func(rest, cursor string) string { return `{` + rest + `,"cursor":"` + cursor + `"}` }
	return []contentDifferentialCase{
		bad(`{"repo_id":"repo-alpha"}`),
		ok(`{` + mem + `,"repo_id":"repo-alpha","limit":10}`),
		ok(`{` + mem + `,"limit":10}`),
		ok(`{"directive":"Memory_Limit"}`),
		ok(`{` + mem + `,"repo_id":"alpha"}`),
		ok(`{` + mem + `,"repo_id":"eshu/alpha"}`),
		ok(`{` + mem + `,"limit":0}`),
		ok(`{` + mem + `,"limit":1}`),
		ok(`{` + mem + `,"limit":200}`),
		ok(`{` + mem + `,"extra":true}`),
		ok(`{"directive":"no_such_directive"}`),
		ok(`{"directive":"` + strings.Repeat("d", 128) + `"}`),
		ok(`{"mode":"mod_php"}`),
		ok(`{"mode":"php-fpm","repo_id":"repo-alpha"}`),
		ok(withCursor(mem+`,"limit":2`, after)),
		ok(withCursor(mem+`,"repo_id":"repo-alpha"`, scoped)),
		// The bound cursor holds when a name selector resolves to its repository.
		ok(withCursor(mem+`,"repo_id":"alpha"`, scoped)),
		ok(withCursor(mem, contentPHPLongCursor(2048))),
		bad(`{}`),
		bad(`{` + mem + `,"mode":"mod_php"}`),
		bad(`{` + mem + `,"limit":-1}`),
		bad(`{` + mem + `,"limit":201}`),
		bad(`{` + mem + `,"limit":"10"}`),
		bad(`{"directive":"two words"}`),
		bad(`{"directive":"memory_limit\u0000"}`),
		bad(`{"directive":"` + strings.Repeat("d", 129) + `"}`),
		bad(`{"directive":"db_password"}`),
		bad(`{"directive":"session.token"}`),
		bad(`{"mode":"cgi"}`),
		bad(`{"mode":"MOD_PHP"}`),
		bad(withCursor(mem, "not base64!")),
		bad(withCursor(mem, base64.RawURLEncoding.EncodeToString([]byte("not json")))),
		bad(withCursor(mem, base64.RawURLEncoding.EncodeToString([]byte(`{}`)))),
		bad(withCursor(mem, contentPHPCursor("php_directive:memory_limit", "", "repo-alpha", "config/php.ini", -1, "php-mem-1"))),
		bad(withCursor(mem, contentPHPLongCursor(2048)+"a")),
		bad(withCursor(mem, contentPHPLongCursor(2050))),
		bad(withCursor(`"directive":"upload_max_filesize"`, after)),
		bad(withCursor(`"mode":"mod_php"`, after)),
		bad(withCursor(mem+`,"repo_id":"repo-alpha"`, after)),
		bad(withCursor(mem+`,"repo_id":"repo-beta"`, scoped)),
		bad(withCursor(mem, scoped)),
		bad(withCursor(mem+`,"repo_id":"repo-alpha"`, contentPHPCursor("php_directive:memory_limit", "repo-alpha", "repo-beta", "config/php.ini", 1, "php-mem-1"))),
		bad(`{"directive":`),
		bad(``),
		row(http.StatusNotFound, `{`+mem+`,"repo_id":"no-such-repo"}`),
		row(http.StatusNotFound, `{`+mem+`,"repo_id":"https://git.example.invalid/eshu/alpha.git"}`),
		row(http.StatusConflict, `{`+mem+`,"repo_id":"twin"}`),
		row(http.StatusInternalServerError, `{`+mem+`,"repo_id":"alpha\u0000"}`),
		// A canonical id runs no lookup, so the NUL reaches the page query.
		row(http.StatusInternalServerError, `{`+mem+`,"repo_id":"repo-alpha\u0000"}`),
		row(http.StatusInternalServerError, withCursor(mem, contentPHPCursor("php_directive:memory_limit", "", "repo-alpha", `config\u0000`, 1, "php-mem-1"))),
		// start_line past int4: pgx refuses to encode the argument.
		row(http.StatusInternalServerError, withCursor(mem, contentPHPCursor("php_directive:memory_limit", "", "repo-alpha", "config/php.ini", 4294967296, "php-mem-1"))),
		{contentPHPConfigPath + "/", `{` + mem + `,"repo_id":"repo-alpha"}`, http.StatusNotFound},
	}
}

// contentPHPConfigCanary are the telemetry-proof bodies: every answer
// class with request-body canary values, the decoded cursor fields
// included, and a cursor start_line past int4 that fails pgx argument
// encoding: since the v0.8.2 parent (eshu-hq/eshu#12068) the
// connector's postgres.store.error record withholds the driver text
// that quoted it, so the former log carve-out is gone.
func contentPHPConfigCanary() []string {
	const name = "php_directive:canary-selector-3a7c"
	body := func(rest, repo, path string, line int64) string {
		filter := ""
		if repo != "" {
			filter = `,"repo_id":"` + repo + `"`
		}
		return `{"directive":"canary-selector-3a7c"` + filter + rest + `,"cursor":"` +
			contentPHPCursor(name, repo, "repo-canary-5e1d", path, line, "entity-canary-c4d2") + `"}`
	}
	return []string{
		`{"directive":"canary-selector-3a7c","repo_id":"repo-canary-5e1d"}`,
		`{"directive":"canary-selector-3a7c","repo_id":"canary-selector-3a7c"}`,
		`{"directive":"canary-selector-3a7c","repo_id":"canary-selector-3a7c\u0000"}`,
		`{"directive":"canary-selector-3a7c","repo_id":"repo-canary-5e1d\u0000"}`,
		body("", "", `canary/path-9b2f.go\u0000`, 424242),
		body(`,"limit":2`, "repo-canary-5e1d", "canary/path-9b2f.go", 434343),
		body(`,"limit":2`, "repo-canary-5e1d", "canary/path-9b2f.go", 4242424242),
		`{"directive":"canary/path-9b2f.go"}`,
		`{"mode":"entity-canary-c4d2"}`,
		`{"directive":"canary-selector-3a7c","limit":424242}`,
		`{"directive":"canary-selector-3a7c","cursor":"canary/path-9b2f.go"}`,
		`{"directive":"canary-selector-3a7c","limit":"434343"}`,
		`{"directive":"canary-selector-3a7c",`,
	}
}

// contentPHPEntities are the seeded PHP evidence rows: three
// memory_limit declarations in repo-alpha and one in repo-beta, one
// upload_max_filesize, and one row per server mode.
var contentPHPEntities = []struct {
	id, repo, path, name, metadata string
	line                           int
}{
	{"php-mem-1", "repo-alpha", "config/php.ini", "php_directive:memory_limit", `{"value":"256M","scope":"global"}`, 1},
	{"php-mem-2", "repo-alpha", "config/php.ini", "php_directive:memory_limit", `{"value":"512M"}`, 9},
	{"php-mem-3", "repo-alpha", "public/.user.ini", "php_directive:memory_limit", `{}`, 2},
	{"php-mem-4", "repo-beta", "php.ini", "php_directive:memory_limit", `{"value":"128M"}`, 3},
	{"php-upload-1", "repo-alpha", "config/php.ini", "php_directive:upload_max_filesize", `{"value":"8M"}`, 2},
	{"php-mode-fpm", "repo-alpha", "config/www.conf", "php_server_mode:php-fpm", `{"mode":"php-fpm"}`, 1},
	{"php-mode-mod", "repo-beta", "apache/site.conf", "php_server_mode:mod_php", `{"mode":"mod_php"}`, 4},
}

// seedContentPHPConfig plants the PHP evidence rows. They carry no
// source text, so no other operation's content pattern matches them.
func seedContentPHPConfig(t *testing.T, db *retireLiveDB) {
	t.Helper()
	for _, e := range contentPHPEntities {
		db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line,
    language, source_cache, metadata, indexed_at)
VALUES ($1, $2, $3, 'Variable', $4, $5, $5, 'ini', '', $6::jsonb, now())`, e.id, e.repo, e.path, e.name, e.line, e.metadata)
	}
}
