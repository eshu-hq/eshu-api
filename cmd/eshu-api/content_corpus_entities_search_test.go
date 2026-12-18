// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"testing"
)

// contentEntitiesSearchPrefix spells the route once for the corpus rows.
const contentEntitiesSearchPrefix = "/api/v0/content/entities/search"

// contentEntitiesSearchCorpus is the entities search corpus (#402):
// scoped and unscoped searches, selectors, repository sets, limit and
// offset bounds, truncation, the resume cursor, unscoped/scoped budget_ms, the
// rank_cursor start and its unsupported shapes, a long docstring and
// source_cache (clipped in Go), an out-of-int4 cursor line, store
// errors on a NUL byte, malformed bodies, and the trailing-slash
// twin. The rank walk resume and its 409 are in
// content_search_rank_live_test.go.
var contentEntitiesSearchCorpus = contentOpCorpus{
	route: contentEntitiesSearchPrefix,
	seed:  seedContentSearchEntities,
	cases: []contentDifferentialCase{
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-alpha","pattern":"main"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"pattern":"main"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"searchrepo","query":"zebraquartz"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_ids":["repo-search","searchrepo","repo-alpha"],"query":"zebraquartz"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":2}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":2,"offset":2}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":201}`, http.StatusOK},
		// Since coreserve v0.9.22 (bounded pagination) a limit below 1 is
		// refused with 400 ("limit must be >= 1"), no longer clamped.
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":-1,"offset":-5}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","offset":10000}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","offset":10001}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","limit":2}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","limit":2,"offset":2}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","limit":201,"offset":10000}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","limit":2,"cursor":{"repo_id":"repo-search","relative_path":"search/a.txt","start_line":1,"entity_id":"search-entity-1"}}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","cursor":{}}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","cursor":{"repo_id":"repo-search","relative_path":"search/a.txt"}}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","cursor":{"repo_id":"repo-search","relative_path":"search/a.txt","start_line":1,"entity_id":"search-entity-1"}}`, http.StatusBadRequest},
		// Since eshu#12975 (coreserve v0.9.23) unscoped entity search accepts
		// budget_ms, while scoped entity search and null budget_ms return 400.
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","budget_ms":500}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","budget_ms":500}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","budget_ms":null}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","limit":2,"rank_cursor":"start"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_ids":["repo-search"],"query":"zebraquartz","rank_cursor":"start"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"nothingmatchesthis","rank_cursor":"start"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","offset":1,"rank_cursor":"start"}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","cursor":{},"rank_cursor":"start"}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","rank_cursor":"start"}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_ids":["repo-search","repo-alpha"],"query":"zebraquartz","rank_cursor":"start"}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebraquartz","rank_cursor":"garbage"}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"repo_id":"no-such-repo","query":"zebraquartz","rank_cursor":"start"}`, http.StatusNotFound},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebra\u0000","rank_cursor":"start"}`, http.StatusInternalServerError},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"longdocstring"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"longdocstring"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"100%"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"under_score"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"query":"nothingmatchesthis"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"no-such-repo","query":"zebraquartz"}`, http.StatusNotFound},
		{contentEntitiesSearchPrefix, `{"repo_id":"twin","query":"zebraquartz"}`, http.StatusConflict},
		{contentEntitiesSearchPrefix, `{"repo_id":"alpha\u0000","query":"zebraquartz"}`, http.StatusInternalServerError},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search","query":"zebra\u0000"}`, http.StatusInternalServerError},
		{contentEntitiesSearchPrefix, `{"query":"zebra\u0000"}`, http.StatusInternalServerError},
		{contentEntitiesSearchPrefix, `{"query":"zebraquartz","cursor":{"repo_id":"r","relative_path":"p","start_line":9999999999,"entity_id":"e"}}`, http.StatusOK},
		{contentEntitiesSearchPrefix, `{"repo_id":"repo-search"}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"query":5}`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, `{"query":`, http.StatusBadRequest},
		{contentEntitiesSearchPrefix, ``, http.StatusBadRequest},
		{contentEntitiesSearchPrefix + "/", `{"repo_id":"repo-search","query":"zebraquartz"}`, http.StatusNotFound},
	},
	canary: []string{
		`{"query":"canary-selector-3a7c"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c","rank_cursor":"start"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c","rank_cursor":"entity-canary-c4d2"}`,
		`{"repo_id":"repo-canary-5e1d","query":"canary/path-9b2f.go"}`,
		`{"query":"canary/path-9b2f.go","cursor":{"repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go","start_line":424242,"entity_id":"entity-canary-c4d2"}}`,
		`{"query":"canary/path-9b2f.go","cursor":{"repo_id":"repo-canary-5e1d","relative_path":"canary/path-9b2f.go","start_line":4242424343,"entity_id":"entity-canary-c4d2"}}`,
		`{"query":"canary/path-9b2f.go","budget_ms":424242}`,
		`{"query":"canary-selector-3a7c\u0000"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c\u0000"}`,
		`{"repo_id":"repo-search","query":"canary-selector-3a7c\u0000","rank_cursor":"start"}`,
		`{"repo_id":"canary-selector-3a7c\u0000","query":"canary/path-9b2f.go"}`,
	},
}

// seedContentSearchEntities adds the search repository's entities (the
// repository scope and files are seedContentSearchFiles'): four rows
// carrying the paging token in three files, one with a long docstring
// and source_cache so both read-time clips run, one carrying LIKE
// metacharacters, and one carrying a canary value. No source_cache
// matches "main" or "payment refund".
func seedContentSearchEntities(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line,
    language, source_cache, metadata, indexed_at)
VALUES ('search-entity-1', 'repo-search', 'search/a.txt', 'function', 'quartzOne', 1, 1, 'go',
        'func quartzOne() {} // zebraquartz', '{}'::jsonb, now()),
       ('search-entity-2', 'repo-search', 'search/a.txt', 'function', 'quartzTwo', 2, 2, 'go',
        'func quartzTwo() {} // zebraquartz zebraquartz', '{}'::jsonb, now()),
       ('search-entity-3', 'repo-search', 'search/b.txt', 'function', 'zebraquartzThree', 2, 2, 'go',
        'func zebraquartzThree() {}', '{"signature":"func zebraquartzThree()"}'::jsonb, now()),
       ('search-entity-4', 'repo-search', 'search/c.txt', 'type', 'quartzFour', 1, 1, 'go',
        'type quartzFour struct{} // zebraquartz', '{}'::jsonb, now()),
       ('search-entity-long', 'repo-search', 'search/c.txt', 'function', 'longOne', 2, 2, 'go',
        'longdocstring ' || repeat('s', 20000), jsonb_build_object('docstring', repeat('d', 20000)), now()),
       ('search-entity-meta', 'repo-search', 'search/meta.txt', 'variable', 'metaOne', 1, 1, 'go',
        '100% under_score', '{}'::jsonb, now()),
       ('search-entity-note', 'repo-search', 'search/note.txt', 'function', 'noteOne', 2, 2, 'go',
        'canary-selector-3a7c canary/path-9b2f.go', '{}'::jsonb, now())`)
}
