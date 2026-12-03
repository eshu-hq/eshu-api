// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Repositories L3 content-A fake statement emulations (epic
// #69, repositories wave): the per-statement row builders
// behind queryContentL3
// (api/repositories_content_fakes_test.go). Each emulation
// mirrors its pin SQL's filtering, ordering, and LIMIT/OFFSET
// over the seed file view in row-major order.

// readRepositoriesByLanguage emulates the pin's single
// aggregate-plus-page statement (allScopes and scoped shapes):
// language_rows over content_files, repo totals, the MAX
// aggregate, and the LIMIT/OFFSET page joined to the catalog
// names (missing repos coalesce to their id, like the SQL
// LEFT JOIN). It returns handled=false for a scoped shape it
// cannot parse, failing closed instead of half-matching.
func (s *repositoriesPGSeed) readRepositoriesByLanguage(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{
		"repository_count", "file_count", "aggregate_indexed_at",
		"repo_id", "repo_name", "path", "local_path", "remote_url",
		"repo_slug", "has_remote", "language", "language_file_count",
		"page_indexed_at",
	}
	langs, ok := fakeArgStringSet(args, 0)
	if !ok {
		return nil, nil, false, nil
	}
	want := map[string]bool{}
	for _, l := range langs {
		want[l] = true
	}
	limit, offset := fakeArgInt(args, 1), fakeArgInt(args, 2)
	var allowed map[string]bool
	if len(args) > 3 {
		allowed = grantFilter(args, 3, 4)
	}

	type bucket struct {
		count int
		maxAt any
	}
	byRepoLang := map[string]map[string]*bucket{}
	totals := map[string]*bucket{}
	maxAt := func(cur, next any) any {
		nextTime, ok := next.(time.Time)
		if !ok {
			return cur
		}
		curTime, ok := cur.(time.Time)
		if !ok || nextTime.After(curTime) {
			return nextTime
		}
		return cur
	}
	for _, f := range s.allContentFiles() {
		if !want[f.lang] {
			continue
		}
		if allowed != nil && !allowed[f.repo] {
			continue
		}
		// Group label folds AFTER the raw ANY match, like
		// the pin's coalesce in the SELECT/GROUP BY.
		label := contentLanguage(f.lang)
		langs := byRepoLang[f.repo]
		if langs == nil {
			langs = map[string]*bucket{}
			byRepoLang[f.repo] = langs
		}
		b := langs[label]
		if b == nil {
			b = &bucket{}
			langs[label] = b
		}
		b.count++
		b.maxAt = maxAt(b.maxAt, f.indexedAt)
		total := totals[f.repo]
		if total == nil {
			total = &bucket{}
			totals[f.repo] = total
		}
		total.count++
		total.maxAt = maxAt(total.maxAt, f.indexedAt)
	}

	var aggCount, aggFiles int64
	var aggAt any
	for _, total := range totals {
		aggCount++
		aggFiles += int64(total.count)
		aggAt = maxAt(aggAt, total.maxAt)
	}

	type pageRow struct {
		id    string
		name  string
		total int
		at    any
	}
	var page []pageRow
	for id, total := range totals {
		name := id
		if entry, ok := s.langCatalog[id]; ok {
			if n, _ := entry[0].(string); n != "" {
				name = n
			}
		}
		page = append(page, pageRow{id: id, name: name, total: total.count, at: total.maxAt})
	}
	sort.Slice(page, func(i, j int) bool {
		if page[i].total != page[j].total {
			return page[i].total > page[j].total
		}
		if page[i].name != page[j].name {
			return page[i].name < page[j].name
		}
		return page[i].id < page[j].id
	})
	if offset < 0 {
		offset = 0
	}
	if offset > len(page) {
		page = nil
	} else {
		page = page[offset:]
	}
	if limit >= 0 && len(page) > limit {
		page = page[:limit]
	}

	nullRow := func() []driver.Value {
		return []driver.Value{aggCount, aggFiles, aggAt, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil}
	}
	if len(page) == 0 {
		return cols, [][]driver.Value{nullRow()}, true, nil
	}
	var out [][]driver.Value
	for _, p := range page {
		var path, localPath, remoteURL, slug string
		var hasRemote bool
		if entry, ok := s.langCatalog[p.id]; ok {
			path, _ = entry[1].(string)
			localPath, _ = entry[2].(string)
			remoteURL, _ = entry[3].(string)
			slug, _ = entry[4].(string)
			hasRemote, _ = entry[5].(bool)
		}
		var langs []string
		for lang := range byRepoLang[p.id] {
			langs = append(langs, lang)
		}
		sort.Strings(langs)
		for _, lang := range langs {
			b := byRepoLang[p.id][lang]
			out = append(out, []driver.Value{
				aggCount, aggFiles, aggAt,
				p.id, p.name, path, localPath, remoteURL, slug, hasRemote,
				lang, int64(b.count), p.at,
			})
		}
	}
	return cols, out, true, nil
}

// countRepositoriesByLanguage emulates the pin's limit==0
// aggregate statement over content_files.
func (s *repositoriesPGSeed) countRepositoriesByLanguage(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"repository_count", "file_count", "last_indexed_at"}
	langs, ok := fakeArgStringSet(args, 0)
	if !ok {
		return nil, nil, false, nil
	}
	want := map[string]bool{}
	for _, l := range langs {
		want[l] = true
	}
	var allowed map[string]bool
	if len(args) > 1 {
		allowed = grantFilter(args, 1, 2)
	}
	repos := map[string]bool{}
	var files int64
	var at any
	for _, f := range s.allContentFiles() {
		if !want[f.lang] {
			continue
		}
		if allowed != nil && !allowed[f.repo] {
			continue
		}
		repos[f.repo] = true
		files++
		if next, ok := f.indexedAt.(time.Time); ok {
			if cur, ok := at.(time.Time); !ok || next.After(cur) {
				at = next
			}
		}
	}
	return cols, [][]driver.Value{{int64(len(repos)), files, at}}, true, nil
}

// repositoryLanguageInventory emulates the pin's per-language
// inventory statement, ordered by repository_count DESC,
// file_count DESC, language ASC with LIMIT/OFFSET.
func (s *repositoriesPGSeed) repositoryLanguageInventory(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"language", "repository_count", "file_count", "last_indexed_at"}
	limit, offset := fakeArgInt(args, 0), fakeArgInt(args, 1)
	var allowed map[string]bool
	if len(args) > 2 {
		allowed = grantFilter(args, 2, 3)
	}
	type bucket struct {
		repos map[string]int
		files int
		maxAt any
	}
	byLang := map[string]*bucket{}
	for _, f := range s.allContentFiles() {
		if allowed != nil && !allowed[f.repo] {
			continue
		}
		// No ANY filter on this leg; the pin coalesces in
		// the GROUP BY, so the blank file lands in unknown.
		label := contentLanguage(f.lang)
		b := byLang[label]
		if b == nil {
			b = &bucket{repos: map[string]int{}}
			byLang[label] = b
		}
		b.repos[f.repo]++
		b.files++
		if next, ok := f.indexedAt.(time.Time); ok {
			if cur, ok := b.maxAt.(time.Time); !ok || next.After(cur) {
				b.maxAt = next
			}
		}
	}
	type row struct {
		lang  string
		repos int
		files int
		at    any
	}
	var rows []row
	for lang, b := range byLang {
		rows = append(rows, row{lang: lang, repos: len(b.repos), files: b.files, at: b.maxAt})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].repos != rows[j].repos {
			return rows[i].repos > rows[j].repos
		}
		if rows[i].files != rows[j].files {
			return rows[i].files > rows[j].files
		}
		return rows[i].lang < rows[j].lang
	})
	if offset < 0 {
		offset = 0
	}
	if offset > len(rows) {
		rows = nil
	} else {
		rows = rows[offset:]
	}
	if limit >= 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	var out [][]driver.Value
	for _, r := range rows {
		out = append(out, []driver.Value{r.lang, int64(r.repos), int64(r.files), r.at})
	}
	return cols, out, true, nil
}

// listRepoFilesByLanguage emulates the pin's pushed-down
// language+path file read: repo, language set, directory
// prefix, path order, and the cap in SQL. Both the ANY match
// and the rendered language are the raw column — only the
// aggregate legs fold into labels.
func (s *repositoriesPGSeed) listRepoFilesByLanguage(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
	repo := fakeArgString(args, 0)
	langs, ok := fakeArgStringSet(args, 1)
	if !ok {
		return nil, nil, false, nil
	}
	prefix := fakeArgString(args, 2)
	limit := fakeArgInt(args, 3)
	if limit <= 0 {
		limit = 500
	}
	want := map[string]bool{}
	for _, l := range langs {
		want[l] = true
	}
	var files []contentFile
	for _, f := range s.allContentFiles() {
		if f.repo != repo || !want[f.lang] {
			continue
		}
		if prefix != "" && f.path != prefix && !strings.HasPrefix(f.path, prefix+"/") {
			continue
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	if len(files) > limit {
		files = files[:limit]
	}
	var out [][]driver.Value
	for _, f := range files {
		out = append(out, []driver.Value{f.repo, f.path, f.sha, "", f.hash, f.lines, f.lang, f.artifact})
	}
	return cols, out, true, nil
}

// repoFilePathContext emulates the pin's unfiltered
// path-existence plus indexed-ref read: existence is the
// directory-prefix match (the root always exists) and the ref
// is the first non-empty commit SHA in path order, exactly
// like the SQL ORDER BY relative_path LIMIT 1.
func (s *repositoriesPGSeed) repoFilePathContext(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	repo := fakeArgString(args, 0)
	requestPath := fakeArgString(args, 1)
	var files []contentFile
	for _, f := range s.allContentFiles() {
		if f.repo == repo {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	exists := requestPath == ""
	ref := ""
	for _, f := range files {
		if f.sha != "" && ref == "" {
			ref = f.sha
		}
		if requestPath != "" && strings.HasPrefix(f.path, requestPath+"/") {
			exists = true
		}
	}
	return []string{"exists", "ref"}, [][]driver.Value{{exists, ref}}, true, nil
}

// listRepoFilesByPath emulates the pin's path-scoped file
// read: the LIKE-escaped prefix matches strictly beneath the
// directory (an exact file path returns no rows, so the caller
// 404s), in path order and capped after the predicate.
func (s *repositoriesPGSeed) listRepoFilesByPath(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
	repo := fakeArgString(args, 0)
	pattern := fakeArgString(args, 1)
	limit := fakeArgInt(args, 2)
	if limit <= 0 {
		limit = 500
	}
	if !strings.HasSuffix(pattern, "/%") {
		return nil, nil, false, fmt.Errorf("repositories content fake: unexpected path pattern %q", pattern)
	}
	prefix := strings.NewReplacer("!!", "!", "!%", "%", "!_", "_").Replace(strings.TrimSuffix(pattern, "/%"))
	var files []contentFile
	for _, f := range s.allContentFiles() {
		if f.repo != repo {
			continue
		}
		if !strings.HasPrefix(f.path, prefix+"/") {
			continue
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	if len(files) > limit {
		files = files[:limit]
	}
	var out [][]driver.Value
	for _, f := range files {
		out = append(out, []driver.Value{f.repo, f.path, f.sha, "", f.hash, f.lines, f.lang, f.artifact})
	}
	return cols, out, true, nil
}
