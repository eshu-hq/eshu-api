// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"reflect"
	"strings"
	"time"
)

// Repositories L3 content-A test fakes (epic #69, repositories
// wave): the hermetic Postgres legs the pinned coreserve
// by-language, language-inventory, and tree handlers issue,
// dispatched from the shared L1 fake driver
// (api/repositories_pg_fakes_test.go) through queryContentL3.
// An unmatched L3 query fails closed with an error naming its
// fragment, never an empty success, so a missing dispatch shows
// up as a handler 500 on both parity legs instead of a silent
// pass. The graph legs the tree serve issues — the selector
// match (Run and RunSingle over $repo_selector) and the
// repository base row (RunSingle over {id: $repo_id}) —
// already dispatch in the L1 graph fake
// (api/repositories_pg_graph_test.go); the L3 dispatch test
// pins that every issued statement on both stores resolves to
// a canned shape.

// queryContentL3 dispatches one pin SQL string from the L3
// content-A legs to its canned rows. It reports handled=false
// for every non-L3 query so the L1/L2 switches keep their
// shape. Fragments are mutually exclusive with the L1/L2 arms
// (verified by the still-green L1/L2 suites); the generic
// "ORDER BY relative_path" fallback arm below must stay last
// so the pushed-down ByLanguage/ByPath reads match first.
func (s *repositoriesPGSeed) queryContentL3(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	switch {
	case strings.Contains(query, "language_rows AS MATERIALIZED"):
		return s.readRepositoriesByLanguage(args)
	case strings.Contains(query, "COUNT(DISTINCT repo_id)"):
		return s.countRepositoriesByLanguage(args)
	case strings.Contains(query, "per_repo AS"):
		return s.repositoryLanguageInventory(args)
	case strings.Contains(query, "language = ANY($2::text[])"):
		return s.listRepoFilesByLanguage(args)
	case strings.Contains(query, "relative_path LIKE $2 ESCAPE"):
		return s.listRepoFilesByPath(args)
	case strings.Contains(query, "EXISTS ("):
		return s.repoFilePathContext(args)
	}
	return nil, nil, false, nil
}

// contentFile is one emulated content_files row: the positional
// seed file columns plus the repo's indexed_at.
type contentFile struct {
	repo      string
	path      string
	sha       string
	hash      string
	lines     int64
	lang      string
	artifact  string
	indexedAt any
}

// contentLanguage folds the blank label exactly like the pin's
// coalesce(NULLIF(language, ”), 'unknown'). It applies ONLY to
// the inventory/by-language group labelling AFTER the ANY-set
// match: the pin filters the raw column, where a blank/NULL
// value never equals 'unknown'.
func contentLanguage(raw string) string {
	if raw == "" {
		return "unknown"
	}
	return raw
}

// allContentFiles flattens the seed file rows with each repo's
// indexed_at (nil when the seed carries none, like a SQL NULL).
// Languages stay raw here: the pin's ANY filters compare the
// raw column, so folding the blank to 'unknown' before the
// match would serve rows core cannot produce.
func (s *repositoriesPGSeed) allContentFiles() []contentFile {
	var out []contentFile
	for repo, rows := range s.files {
		at := s.fileIndexedAt[repo]
		for _, row := range rows {
			lines, _ := row[5].(int64)
			lang, _ := row[6].(string)
			artifact, _ := row[7].(string)
			sha, _ := row[2].(string)
			hash, _ := row[4].(string)
			path, _ := row[1].(string)
			out = append(out, contentFile{
				repo: repo, path: path, sha: sha, hash: hash,
				lines: lines, lang: lang,
				artifact: artifact, indexedAt: at,
			})
		}
	}
	return out
}

// fakeArgValue resolves one positional fake argument: driver
// Valuer wrappers (array.Of renders *array.StringArray) resolve
// to their wire literal first, mirroring what database/sql
// hands the driver. Anything unresolvable stays as-is and fails
// closed downstream.
func fakeArgValue(args []driver.NamedValue, i int) driver.Value {
	if i < 0 || i >= len(args) {
		return nil
	}
	if _, ok := args[i].Value.(time.Time); ok {
		return args[i].Value
	}
	if valuer, ok := args[i].Value.(driver.Valuer); ok {
		resolved, err := valuer.Value()
		if err != nil {
			return args[i].Value
		}
		return resolved
	}
	return args[i].Value
}

// fakeNamedInt widens one named integer-kind argument (such
// as pgx.QueryExecMode, a defined int32) to int64, mirroring
// the unnamed widening above. Anything else reports false so
// the caller still fails closed.
func fakeNamedInt(v driver.Value) (int64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), true
	}
	return 0, false
}

// fakeArgString reads one positional string argument.
func fakeArgString(args []driver.NamedValue, i int) string {
	v, _ := fakeArgValue(args, i).(string)
	return v
}

// fakeArgInt reads one positional integer argument.
func fakeArgInt(args []driver.NamedValue, i int) int {
	switch v := fakeArgValue(args, i).(type) {
	case int64:
		return int(v)
	case int:
		return v
	default:
		return 0
	}
}

// fakeArgStringSet parses one positional Postgres text-array
// literal argument (array.Of renders {"a","b"}) into its
// element set. It reports nil when the argument is absent or
// not an array literal, so callers can tell "no grant filter"
// from "empty grant filter" exactly like the SQL ANY arms.
func fakeArgStringSet(args []driver.NamedValue, i int) ([]string, bool) {
	raw, ok := fakeArgValue(args, i).(string)
	if !ok {
		return nil, false
	}
	elems, ok := parsePGStringArrayLiteral(raw)
	if !ok {
		return nil, false
	}
	return elems, true
}

// parsePGStringArrayLiteral parses the Postgres text-array
// literal the array.Of Valuer renders: {"a","b"} with
// double-quoted elements and backslash escapes of `\"` and
// `\\`, per the array package's Value contract.
func parsePGStringArrayLiteral(s string) ([]string, bool) {
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return nil, false
	}
	inner := s[1 : len(s)-1]
	if inner == "" {
		return []string{}, true
	}
	var out []string
	var cur strings.Builder
	inQuotes := false
	escaped := false
	quoted := false
	flush := func() {
		out = append(out, cur.String())
		cur.Reset()
		quoted = false
	}
	for _, r := range inner {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && inQuotes:
			escaped = true
		case r == '"' && !inQuotes:
			inQuotes = true
			quoted = true
		case r == '"' && inQuotes:
			inQuotes = false
		case r == ',' && !inQuotes:
			if !quoted && cur.Len() == 0 {
				return nil, false
			}
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	if inQuotes || escaped {
		return nil, false
	}
	flush()
	return out, true
}

// grantFilter builds the pin's (repo_id = ANY($a) OR repo_id =
// ANY($b)) grant predicate over two positional array
// arguments: nil when the statement carries no grant arms
// (the shared-key AllScopes path), an empty set when both
// grant lists are empty (a scoped caller with no grants,
// matching nothing).
func grantFilter(args []driver.NamedValue, a, b int) map[string]bool {
	first, okFirst := fakeArgStringSet(args, a)
	second, okSecond := fakeArgStringSet(args, b)
	if !okFirst && !okSecond {
		return nil
	}
	allowed := map[string]bool{}
	for _, id := range first {
		allowed[id] = true
	}
	for _, id := range second {
		allowed[id] = true
	}
	return allowed
}
