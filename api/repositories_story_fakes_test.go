// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Repositories L6 story test fakes (epic #69, repositories
// wave): the hermetic Postgres legs the pinned coreserve
// story handler issues, dispatched from the shared L1 fake
// driver (api/repositories_pg_fakes_test.go) through
// queryStory. An unmatched story query fails closed with an
// error naming its fragment, never an empty success, so a
// missing dispatch shows up as a handler 500 (fatal legs) or
// an unexpected partial reason (degrading legs) on both
// parity legs instead of a silent pass.
//
// queryStory runs first in query(), ahead of the L1–L5 arms,
// and claims a fragment only for story-world repos: seeds
// without a story world (every earlier leaf) fall straight
// through, and cold story repos fall through on the
// warm-only legs (scope lookup, dependency count,
// deployment-evidence read model), so the shared arms keep
// their shape. The brand-new legs (workload names, platform
// count, run correlations, documentation, target support,
// full entity scan) claim unconditionally: no earlier lane
// issues those shapes.

// queryStory dispatches one pin SQL string from the L6 story
// legs to its canned rows. It reports handled=false for every
// non-story query (nil story world) and for the warm-only
// legs on cold repos, so the L1–L5 switches keep their
// shape.
func (s *repositoriesPGSeed) queryStory(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	if s.story == nil {
		return nil, nil, false, nil
	}
	switch {
	case strings.Contains(query, "target_facts.payload"):
		cols, vals, err := storyPayloadCols(s.storyDocFacts(args))
		return cols, vals, true, err
	case strings.Contains(query, "documentation_source_only_count"):
		return []string{
			"documentation_source_only_count", "documentation_source_fact_count",
			"documentation_document_fact_count", "documentation_section_fact_count",
			"documentation_link_fact_count",
		}, [][]driver.Value{{int64(0), int64(0), int64(0), int64(0), int64(0)}}, true, nil
	case strings.Contains(query, "documentation_finding"):
		cols, vals, err := storyPayloadCols(s.storyDocFindings(args))
		return cols, vals, true, err
	case strings.Contains(query, "support_source_only_count"):
		return []string{
			"support_source_only_count", "work_item_source_only_count",
			"incident_routing_source_only_count",
		}, [][]driver.Value{{int64(0), int64(0), int64(0)}}, true, nil
	case strings.Contains(query, "WITH correlated AS MATERIALIZED"):
		cols, vals, err := storyPayloadCols(s.story.incidentRoutes[storyArgRepo(args)])
		return cols, vals, true, err
	case strings.Contains(query, "WITH linked AS MATERIALIZED"):
		cols, vals, err := storyPayloadCols(s.story.jiraLinks[storyArgRepo(args)])
		return cols, vals, true, err
	case strings.Contains(query, "work_item.external_link"):
		cols, vals, err := storyPayloadCols(s.story.supportLinks[storyArgRepo(args)])
		return cols, vals, true, err
	case strings.Contains(query, "->>'run_id'"):
		return s.storyRunCorrelations(args)
	case strings.Contains(query, "SELECT DISTINCT repo.payload->>'name'"):
		return s.storyWorkloadNames(args)
	case strings.Contains(query, "count(DISTINCT entity_key)"):
		return s.storyPlatformCount(args)
	case strings.Contains(query, "WITH scoped_relationships") &&
		strings.Contains(query, "g.scope AS generation_source_scope_id"):
		// The generation_source_scope_id projection is the
		// deployment-evidence read model the story serve
		// issues; the L5 relationship read shares the WITH
		// scoped_relationships fragment but projects no
		// scope, so it falls through to the context cold
		// arm instead of landing in this 14-column scan.
		rows, ok := s.story.evidence[storyArgRepo(args)]
		if !ok {
			return nil, nil, false, nil
		}
		cols, vals, err := storyEvidenceCols(rows)
		return cols, vals, true, err
	case strings.Contains(query, "count(DISTINCT r.target_repo_id)"):
		rows, ok := s.story.deps[storyArgRepo(args)]
		if !ok {
			return nil, nil, false, nil
		}
		seen := map[string]bool{}
		for _, row := range rows {
			target, _ := row[3].(string)
			seen[target] = true
		}
		return []string{"count"}, [][]driver.Value{{int64(len(seen))}}, true, nil
	case strings.Contains(query, "source_key = $1"):
		scope, ok := s.story.scopes[storyArgRepo(args)]
		if !ok {
			return nil, nil, false, nil
		}
		return []string{"scope_id"}, [][]driver.Value{{scope}}, true, nil
	case strings.Contains(query, "ORDER BY relative_path, start_line") &&
		!strings.Contains(query, "entity_type = ANY"):
		// The untyped ListRepoEntities shape only ($1 repo,
		// $2 limit). The type-filtered ListRepoEntitiesByTypes
		// read shares the ORDER BY substring but binds $2 to
		// the type set and $3 to the limit with an entity_id
		// tiebreak, so it is excluded here and falls through
		// to queryContext's contextEntitiesByTypes arm, which
		// filters, sorts, and caps exactly like the pin.
		return s.storyListEntities(args)
	}
	return nil, nil, false, nil
}

// storyArgRepo is the repo id the pin binds as $1 on the
// story legs the fake keys per repo.
func storyArgRepo(args []driver.NamedValue) string {
	return fakeArgString(args, 0)
}

// storyPayloadCols answers one pin jsonb_build_object payload
// read: the single payload column, served as bytes the way
// the pin's scanJSONPayload reads it.
func storyPayloadCols(rows [][]any) ([]string, [][]driver.Value, error) {
	cols := []string{"payload"}
	var out [][]driver.Value
	for _, row := range rows {
		payload, _ := row[0].(string)
		out = append(out, []driver.Value{[]byte(payload)})
	}
	return cols, out, nil
}

// storyEvidenceCols answers the deployment-evidence
// read-model leg: the 14 scan columns in the pin's scan
// order, with the details JSON served as bytes. Rows are
// capped at the pin's artifact limit + 1, exactly like the
// pin's SQL LIMIT.
func storyEvidenceCols(rows [][]any) ([]string, [][]driver.Value, error) {
	cols := []string{
		"direction", "resolved_id", "generation_id",
		"source_repo_id", "source_name", "source_remote_url", "source_scope_id",
		"target_repo_id", "target_name", "target_remote_url", "target_scope_id",
		"relationship_type", "confidence", "details",
	}
	const limit = 50 + 1
	if len(rows) > limit {
		rows = rows[:limit]
	}
	var out [][]driver.Value
	for _, row := range rows {
		details, _ := row[13].(string)
		vals := make([]driver.Value, 0, len(cols))
		for _, v := range row[:13] {
			vals = append(vals, v)
		}
		out = append(out, append(vals, []byte(details)))
	}
	return cols, out, nil
}

// storyRunCorrelations emulates the pin's
// listRunCorrelationsQuery: the (fact_id, payload) rows of
// the repo, ordered by fact_id and capped at the caller's
// $12 limit, exactly like the pin's ORDER BY fact.fact_id
// ASC LIMIT $12.
func (s *repositoriesPGSeed) storyRunCorrelations(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"fact_id", "payload"}
	repo := fakeArgValue(args, 2)
	repoID, _ := repo.(string)
	limit := fakeArgInt(args, 11)
	rows := append([][]any(nil), s.story.runCorrelations[repoID]...)
	sort.Slice(rows, func(i, j int) bool {
		ai, _ := rows[i][0].(string)
		aj, _ := rows[j][0].(string)
		return ai < aj
	})
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	var out [][]driver.Value
	for _, row := range rows {
		factID, _ := row[0].(string)
		payload, _ := row[1].(string)
		out = append(out, []driver.Value{factID, []byte(payload)})
	}
	return cols, out, true, nil
}

// storyWorkloadNames emulates the pin's
// repositoryWorkloadNames read: the scope's workload names
// in the pin's ORDER BY 1.
func (s *repositoriesPGSeed) storyWorkloadNames(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"name"}
	scope := fakeArgString(args, 0)
	names := append([]string(nil), s.story.workloads[scope]...)
	sort.Strings(names)
	var out [][]driver.Value
	for _, name := range names {
		out = append(out, []driver.Value{name})
	}
	return cols, out, true, nil
}

// storyPlatformCount emulates the pin's
// repositoryPlatformMaterializationCount read: the scope's
// platform count.
func (s *repositoriesPGSeed) storyPlatformCount(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{"count"}
	scope := fakeArgString(args, 0)
	return cols, [][]driver.Value{{s.story.platformCounts[scope]}}, true, nil
}

// storyListEntities emulates the pin's ListRepoEntities
// read: the full 10-column entity rows of the repo ordered
// by (relative_path, start_line) with the caller's LIMIT,
// exactly like the pin's SQL.
func (s *repositoriesPGSeed) storyListEntities(args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	cols := []string{
		"entity_id", "repo_id", "relative_path", "entity_type", "entity_name",
		"start_line", "end_line", "language", "source_cache", "metadata",
	}
	repo := fakeArgString(args, 0)
	limit := fakeArgInt(args, 1)
	var out [][]driver.Value
	for _, row := range s.contextEntities[repo] {
		id, _ := row[0].(string)
		path, _ := row[1].(string)
		typ, _ := row[2].(string)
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
		return out[i][5].(int64) < out[j][5].(int64)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return cols, out, true, nil
}

// storyDocLess reports whether documentation payload a sorts
// before payload b in the pin's documentation SQL order
// (fact_records.observed_at DESC, fact_records.fact_id
// DESC). Timestamps compare as instants when they parse as
// RFC 3339, falling back to raw string order otherwise, so
// the comparison never depends on one seed's timestamp
// format. The tiebreak field is the payload-level id
// (fact_id on target-fact envelopes, finding_id on finding
// payloads): live SQL tiebreaks on the fact_id column, which
// the finding payload projection does not carry, so on
// observed_at ties the findings order is a documented
// deterministic fallback — the corpora keep observed_at
// distinct, where the fake order is exactly the live order.
func storyDocLess(a, b, tiebreakField string) bool {
	var da, db map[string]any
	_ = json.Unmarshal([]byte(a), &da)
	_ = json.Unmarshal([]byte(b), &db)
	oa, _ := da["observed_at"].(string)
	ob, _ := db["observed_at"].(string)
	if oa != ob {
		if ta, err := time.Parse(time.RFC3339Nano, oa); err == nil {
			if tb, err := time.Parse(time.RFC3339Nano, ob); err == nil {
				return ta.After(tb)
			}
		}
		return oa > ob
	}
	ta, _ := da[tiebreakField].(string)
	tb, _ := db[tiebreakField].(string)
	return ta > tb
}

// storyDocOrdered returns a copy of rows sorted into the
// pin's documentation SQL order, never mutating the seed.
func storyDocOrdered(rows [][]any, tiebreakField string) [][]any {
	out := append([][]any(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, _ := out[i][0].(string)
		pj, _ := out[j][0].(string)
		return storyDocLess(pi, pj, tiebreakField)
	})
	return out
}

// storyDocFindings answers the pin's DocumentationFindings
// read for the story target: the finding payloads of the
// repo named among the filter args. The pin orders in SQL
// (observed_at DESC, fact_id DESC) and applies no Go sort,
// so the fake serves the repo's rows in pin order — serving
// seed order would leak the seed arrangement into the body.
// The SQL page is limit+1 with the pin capping to limit in
// Go; the fake serves every sorted row and the pin caps, so
// the drop-set matches live SQL exactly.
func (s *repositoriesPGSeed) storyDocFindings(args []driver.NamedValue) [][]any {
	return storyDocOrdered(s.story.docFindings[storyDocRepo(s, args)], "finding_id")
}

// storyDocFacts answers the pin's documentation target-facts
// read for the story target: the related-fact payloads of
// the repo named among the filter args. Like the findings
// read the pin orders in SQL with no Go sort, so the fake
// serves pin order; the pin caps the limit+1 SQL page to
// limit in Go and reports truncation past limit, and serving
// every sorted row keeps both the drop-set and the
// truncation bit identical to live SQL.
func (s *repositoriesPGSeed) storyDocFacts(args []driver.NamedValue) [][]any {
	return storyDocOrdered(s.story.docFacts[storyDocRepo(s, args)], "fact_id")
}

// storyDocRepo resolves the story repo id from the
// documentation filter args. The Repository filter binds
// the repo id verbatim
// (ingestion_scopes.payload->>'repo' = $n), so exact
// matches win first; the JSON target-ref containment
// predicates of the target-facts read carry the repo id as
// a JSON string value, matched quoted so an arg like
// "prefix-repo-current-suffix" never resolves to
// repo-current. Keys union the findings and facts maps, so
// a facts-only repo resolves. Iteration is over sorted keys
// so multi-key matches stay deterministic.
func storyDocRepo(s *repositoriesPGSeed, args []driver.NamedValue) string {
	if s.story == nil {
		return ""
	}
	seen := map[string]bool{}
	for key := range s.story.docFindings {
		seen[key] = true
	}
	for key := range s.story.docFacts {
		seen[key] = true
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i := range args {
		if v, ok := fakeArgValue(args, i).(string); ok {
			for _, key := range keys {
				if v == key {
					return key
				}
			}
		}
	}
	for i := range args {
		if v, ok := fakeArgValue(args, i).(string); ok {
			for _, key := range keys {
				if strings.Contains(v, `"`+key+`"`) {
					return key
				}
			}
		}
	}
	return ""
}
