// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"sort"
	"strings"
	"time"
)

// Repositories L5 mixed test fakes (epic #69, repositories
// wave): the hermetic Postgres legs the pinned coreserve
// context handler issues, dispatched from the shared L1 fake
// driver (api/repositories_pg_fakes_test.go) through
// queryContext. An unmatched L5 query fails closed with an
// error naming its fragment, never an empty success, so a
// missing dispatch shows up as a handler 500 (fatal legs) or
// an unexpected partial reason (degrading legs) on both
// parity legs instead of a silent pass.
//
// The fake models a cold read model: the resolved_relationships
// legs answer zero rows, so the handler exercises its graph
// fallbacks exactly as the pin does when the read model holds
// nothing. The deployment-evidence read-model leg never issues
// in this mux (observed across every serve: the pin's graph
// directions serve instead — the same construction serves
// production, so parity still proves the pin's bytes). The
// context coverage, entry-points, infrastructure,
// file-window, hydration, and manifest legs answer real rows
// from the L5 seed. The graph legs the context serve issues
// dispatch in the L1 graph fake
// (api/repositories_pg_graph_test.go) through the context arms
// ahead of the generic base-row arm.

// queryContext dispatches one pin SQL string from the L5
// context legs to its canned rows. It reports handled=false
// for every non-context query so the L1/L2/L3/L4 switches
// keep their shape. It runs first in query() because the
// list-window and entity fragments overlap the shared list
// reads the branches fallback and the type-filtered reads
// share.
func (s *repositoriesPGSeed) queryContext(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	switch {
	case strings.Contains(query, "config_kind' = 'dependency'"):
		return s.contextManifestFacts(args)
	case strings.Contains(query, "g.scope AS generation_source_scope_id"):
		return contextZeroCols("direction", "resolved_id", "generation_id", "source_repo_id", "source_name", "source_remote", "source_scope_id", "target_repo_id", "target_name", "target_remote", "target_scope_id", "relationship_type", "confidence", "details"), nil, true, nil
	case strings.Contains(query, "WITH scoped_relationships"):
		return contextZeroCols("direction", "relationship_type", "source_repo_id", "source_name", "target_repo_id", "target_name", "resolved_id", "generation_id", "confidence", "evidence_count", "rationale", "resolution_source", "details"), nil, true, nil
	case strings.Contains(query, "count(DISTINCT r.target_repo_id)"):
		// Cold read model: no resolved relationships, so the
		// dependency count reads 0 (one row, not no rows)
		// and the counts leg stays unavailable — the three
		// bounded graph counts serve instead.
		return []string{"count"}, [][]driver.Value{{int64(0)}}, true, nil
	case strings.Contains(query, "source_key = $1"):
		// Cold read model: the repository has no scope row,
		// so the scope lookup reads no rows and the counts
		// leg stays unavailable. The fragment is the scope
		// lookup's own source_key predicate, not the bare
		// scope_kind the catalog match shares: the catalog
		// match must keep reaching the L1 catalog arm.
		return []string{"scope_id"}, nil, true, nil
	case strings.Contains(query, "entity_type = 'Function'"):
		return s.contextEntryPoints(args)
	case strings.Contains(query, "entity_type = ANY($2::text[])"):
		return s.contextEntitiesByTypes(args)
	case strings.Contains(query, "btrim(content"):
		return s.contextNonBlankPaths(args)
	case strings.Contains(query, "relative_path = ANY($2::text[])"):
		return s.contextGetFiles(args)
	case strings.Contains(query, "COALESCE(scope.active_generation_id"):
		return s.contextManifestFreshness(args)
	case strings.Contains(query, "delta_union_base_commit_sha"):
		return contextZeroCols("scope_id", "generation_id", "baseline", "union_base", "candidates"), nil, true, nil
	}
	return nil, nil, false, nil
}

// contextZeroCols answers one cold-read-model leg with zero
// rows: the pin's loaders treat no rows as an unavailable
// read model and fall back to the graph, never as an error.
func contextZeroCols(cols ...string) []string { return cols }

// contextEntryPoints emulates the pin's RepositoryEntryPoints
// read: the (name, path, language) rows of the repo's
// Function entities filtered to the pin's known entry-point
// names and ordered by (entity_name, relative_path), exactly
// like the pin's SQL (internal/query/
// repository_entry_points.go at the v0.8.0 pin, ee2db95: the
// IN list plus ORDER BY entity_name, relative_path). The
// pin's Go scan re-applies the same name predicate
// (IsRepositoryEntryPointName) over the returned rows, so the
// filter itself stays exercised.
func (s *repositoriesPGSeed) contextEntryPoints(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"entity_name", "relative_path", "language"}
	repo := fakeArgString(args, 0)
	var out [][]driver.Value
	for _, row := range s.contextEntities[repo] {
		if typ, _ := row[2].(string); typ != "Function" {
			continue
		}
		name, _ := row[3].(string)
		if !isRepositoryEntryPointName(name) {
			continue
		}
		path, _ := row[1].(string)
		lang, _ := row[6].(string)
		out = append(out, []driver.Value{name, path, lang})
	}
	sort.Slice(out, func(i, j int) bool {
		ni, nj := out[i][0].(string), out[j][0].(string)
		if ni != nj {
			return ni < nj
		}
		return out[i][1].(string) < out[j][1].(string)
	})
	return cols, out, true, nil
}

// isRepositoryEntryPointName mirrors the pin's
// IsRepositoryEntryPointName predicate
// (internal/query/querycontract/repository/read_models.go at
// the v0.8.0 pin, ee2db95), which the pin applies both as the
// SQL IN list and as its Go scan filter. The fake cannot
// import the pin's internal package, so the ten names are
// repeated here; they must stay byte-identical to the pin's
// switch.
func isRepositoryEntryPointName(name string) bool {
	switch name {
	case "main", "handler", "app", "create_app", "lambda_handler",
		"Main", "Handler", "App", "CreateApp", "LambdaHandler":
		return true
	default:
		return false
	}
}

// contextEntitiesByTypes emulates the pin's
// ListRepoEntitiesByTypes read: the full 10-column entity
// rows of the repo filtered by the $2 type set, ordered by
// (relative_path, start_line, entity_id) exactly like the
// pin's SQL (internal/query/content_reader_by_type.go at the
// v0.8.0 pin, ee2db95), and capped at the $3 limit after the
// sort, so the truncated drop-set matches the pin's.
func (s *repositoriesPGSeed) contextEntitiesByTypes(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{
		"entity_id", "repo_id", "relative_path", "entity_type", "entity_name",
		"start_line", "end_line", "language", "source_cache", "metadata",
	}
	repo := fakeArgString(args, 0)
	want, _ := fakeArgStringSet(args, 1)
	limit := fakeArgInt(args, 2)
	var out [][]driver.Value
	for _, row := range s.contextEntities[repo] {
		typ, _ := row[2].(string)
		keep := false
		for _, t := range want {
			if t == typ {
				keep = true
				break
			}
		}
		if !keep {
			continue
		}
		id, _ := row[0].(string)
		path, _ := row[1].(string)
		name, _ := row[3].(string)
		start, _ := row[4].(int64)
		end, _ := row[5].(int64)
		lang, _ := row[6].(string)
		cache, _ := row[7].(string)
		meta, _ := row[8].(string)
		out = append(out, []driver.Value{id, repo, path, typ, name, start, end, lang, cache, []byte(meta)})
	}
	sort.Slice(out, func(i, j int) bool {
		pi, pj := out[i][2].(string), out[j][2].(string)
		if pi != pj {
			return pi < pj
		}
		si, sj := out[i][5].(int64), out[j][5].(int64)
		if si != sj {
			return si < sj
		}
		return out[i][0].(string) < out[j][0].(string)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return cols, out, true, nil
}

// contextGetFiles emulates the pin's GetFilesStatement (the
// plural hydration read): the ListStatement file rows whose
// path lands in the $2 set. Paths with no stored row keep no
// row, exactly like the pin's primary-key probe.
func (s *repositoriesPGSeed) contextGetFiles(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
	repo := fakeArgString(args, 0)
	want, _ := fakeArgStringSet(args, 1)
	set := map[string]bool{}
	for _, p := range want {
		set[p] = true
	}
	var out [][]driver.Value
	for _, row := range s.files[repo] {
		path, _ := row[1].(string)
		if !set[path] {
			continue
		}
		out = append(out, toDriverRows([][]any{row})[0])
	}
	return cols, out, true, nil
}

// contextNonBlankPaths emulates the pin's
// NonBlankPathsStatement: the single-column paths of the $2
// set whose stored content is non-blank. Blank content keeps
// no row, exactly like the pin's btrim predicate.
func (s *repositoriesPGSeed) contextNonBlankPaths(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"relative_path"}
	repo := fakeArgString(args, 0)
	want, _ := fakeArgStringSet(args, 1)
	set := map[string]bool{}
	for _, p := range want {
		set[p] = true
	}
	var out [][]driver.Value
	for _, row := range s.files[repo] {
		path, _ := row[1].(string)
		if !set[path] {
			continue
		}
		content, _ := row[3].(string)
		if strings.TrimSpace(content) == "" {
			continue
		}
		out = append(out, []driver.Value{path})
	}
	return cols, out, true, nil
}

// contextManifestFacts emulates the pin's repository-scoped
// manifest dependency page: the fact envelope rows of the
// scope ordered by (observed_at, fact_id), exactly like the
// pin's page SQL (internal/storage/postgres/
// manifest_dependency_read_sql.go at the v0.8.0 pin, ee2db95:
// ORDER BY observed_at ASC, fact_id ASC), and capped at the
// fetch bound after the sort. The context serve reads only
// the first page (no keyset cursor), so the fake answers the
// cursor-less read. The dev-inclusion flag is a SQL predicate
// the fake applies by reading the payload: facts whose
// payload marks development_dependency serve only when the
// flag is set. Zero rows is the honest empty-facts world,
// not an error: the section serves empty with an unknown
// scope.
func (s *repositoriesPGSeed) contextManifestFacts(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{
		"fact_id", "scope_id", "generation_id", "fact_kind", "stable_fact_key",
		"schema_version", "collector_kind", "fencing_token", "source_confidence", "source_system",
		"source_fact_key", "source_uri", "source_record_id", "observed_at", "is_tombstone", "payload",
	}
	scope, includeDev, fetch := contextManifestArgs(args)
	var out [][]driver.Value
	for _, row := range s.manifestFacts[scope] {
		payload, _ := row[14].(string)
		if !includeDev && strings.Contains(payload, `"development_dependency":true`) {
			continue
		}
		factID, _ := row[0].(string)
		generationID, _ := row[1].(string)
		factKind, _ := row[2].(string)
		staleKey, _ := row[3].(string)
		schemaVersion, _ := row[4].(string)
		collectorKind, _ := row[5].(string)
		fencingToken, _ := row[6].(int64)
		sourceConfidence, _ := row[7].(string)
		sourceSystem, _ := row[8].(string)
		sourceFactKey, _ := row[9].(string)
		sourceURI, _ := row[10].(string)
		sourceRecordID, _ := row[11].(string)
		observedAt, _ := row[12].(time.Time)
		isTombstone, _ := row[13].(bool)
		out = append(out, []driver.Value{
			factID, scope, generationID, factKind, staleKey,
			schemaVersion, collectorKind, fencingToken, sourceConfidence, sourceSystem,
			sourceFactKey, sourceURI, sourceRecordID, observedAt, isTombstone, []byte(payload),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := out[i][13].(time.Time), out[j][13].(time.Time)
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return out[i][0].(string) < out[j][0].(string)
	})
	if fetch > 0 && len(out) > fetch {
		out = out[:fetch]
	}
	return cols, out, true, nil
}

// skipManifestExecMode drops the pgx exec-mode lead argument
// the manifest store prepends (consumed by the pgx driver in
// production, never bound): a leading integer slot with more
// arguments behind it. Every other positional read below runs
// on the remaining args, so $1 is the scope exactly like the
// pin's SQL numbers it.
func skipManifestExecMode(args []driver.NamedValue) []driver.NamedValue {
	if len(args) > 1 {
		if _, ok := fakeArgValue(args, 0).(int64); ok {
			return args[1:]
		}
	}
	return args
}

// contextManifestArgs resolves the page query's scope,
// fetch bound, and dev-inclusion flag from its positional
// arguments past the exec-mode slot: the first string is the
// scope, the first integer the fetch bound, the first bool
// the dev flag.
func contextManifestArgs(args []driver.NamedValue) (scope string, includeDev bool, fetch int) {
	args = skipManifestExecMode(args)
	for i := range args {
		if s, ok := fakeArgValue(args, i).(string); ok && scope == "" {
			scope = s
		}
	}
	for i := range args {
		if b, ok := fakeArgValue(args, i).(bool); ok {
			includeDev = b
			break
		}
	}
	for i := range args {
		switch v := fakeArgValue(args, i).(type) {
		case int64:
			if fetch == 0 {
				fetch = int(v)
			}
		case int:
			if fetch == 0 {
				fetch = v
			}
		}
	}
	return scope, includeDev, fetch
}

func (s *repositoriesPGSeed) contextManifestFreshness(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"active_generation_id", "status", "observed_at"}
	args = skipManifestExecMode(args)
	var scope string
	for i := range args {
		if v, ok := fakeArgValue(args, i).(string); ok && scope == "" {
			scope = v
		}
	}
	row, ok := s.manifestFresh[scope]
	if !ok {
		return cols, nil, true, nil
	}
	gen, _ := row[0].(string)
	status, _ := row[1].(string)
	observedAt, _ := row[2].(time.Time)
	return cols, [][]driver.Value{{gen, status, observedAt}}, true, nil
}

// contextEndpointRows answers the pin's API surface detail
// read: the canned endpoint rows for one repository, capped at
// the caller's limit. The pin's row mapper lower-cases methods
// and derives frameworks from source kinds, so the canned rows
// carry real list values to exercise that mapping.
func contextEndpointRows(f *repositoriesFakeGraph, id string, limit int) []map[string]any {
	rows := f.apiEndpoints[id]
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}
