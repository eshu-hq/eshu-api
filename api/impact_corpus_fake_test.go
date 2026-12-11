// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Recording GraphQuery for the scanner corpus
// (impact_corpus_test.go). It records every statement with
// its call kind and bound-parameter keys, and answers shaped
// rows where the pinned resolvers need them (see shape), so
// data-conditional legs render instead of stopping at an
// unresolved anchor. Shaping is keyed on call kind and
// parameter signatures — the same evidence the per-leg gates
// assert on — never on hand-copied statement text; the one
// structural exception reads the anchor label out of a
// resolver probe so the shaped candidate carries the label
// that probe would return. Anything unshaped answers empty
// (nil rows; nil, nil for RunSingle, core's no-row shape).

import (
	"context"
	"slices"
	"strings"
	"sync"
)

// recordedStatement is one captured GraphQuery call: the
// rendered statement, whether it arrived through RunSingle,
// and its sorted bound-parameter keys (values are judged at
// call time by the shaping rules and never retained).
type recordedStatement struct {
	cypher string
	single bool
	keys   []string
}

// recordingGraphQuery is a coreserve.GraphQuery that records
// every rendered statement and answers shaped rows.
type recordingGraphQuery struct {
	mu    sync.Mutex
	stmts []recordedStatement
}

func (g *recordingGraphQuery) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.record(cypher, false, params)
	return shape(cypher, false, params), nil
}

func (g *recordingGraphQuery) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	g.record(cypher, true, params)
	rows := shape(cypher, true, params)
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

func (g *recordingGraphQuery) record(cypher string, single bool, params map[string]any) {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stmts = append(g.stmts, recordedStatement{cypher: cypher, single: single, keys: keys})
}

func (g *recordingGraphQuery) recorded() []recordedStatement {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]recordedStatement, len(g.stmts))
	copy(out, g.stmts)
	return out
}

// shape answers the minimal rows the pinned resolvers consume
// for one call, or nil for the empty answer. Rules key on call
// kind and bound-parameter signature; the shaped probes use
// the census bodies' own values ("payments", "res_1"), so a
// probe whose target the fake does not know stays unresolved
// and renders its full resolver ladder. Row fields mirror the
// projections the handlers decode, with fresh maps per call
// because handlers merge into the rows they are handed.
func shape(cypher string, single bool, params map[string]any) []map[string]any {
	has := func(key string) bool { _, ok := params[key]; return ok }
	str := func(key string) string { value, _ := params[key].(string); return value }
	switch {
	// blast-radius: every affected read binds target_name; a
	// non-empty affected set unlocks the tier lookup (repo_ids
	// alone), and terraform source repos unlock the dependents
	// traversal (repo_ids with a fresh limit).
	case !single && has("target_name"):
		return []map[string]any{{
			"repo": "corpus-affected", "repo_id": "repo_corpus_1",
			"hops": int64(1), "claim": "corpus-claim",
		}}
	case !single && has("repo_ids") && has("limit"):
		return []map[string]any{{
			"repo": "corpus-dependent", "repo_id": "repo_corpus_2", "hops": int64(2),
		}}
	case !single && has("repo_ids"):
		return []map[string]any{{
			"repo_id": "repo_corpus_1", "tier": "corpus-tier", "risk": "low",
		}}
	// By-id anchor resolves (explain-dependency-path,
	// trace-resource-to-code): bound id (+ <id>_normalized since #12368),
	// echoed back as the canonical anchor so the traversal statements
	// render. The two-id shortestPath call binds both source_id and
	// target_id, matches no rule, and answers the no-path nil row.
	case single && has("source_id") && !has("target_id"):
		return []map[string]any{anchorRow(str("source_id"), "Repository")}
	case single && has("target_id") && !has("source_id"):
		return []map[string]any{anchorRow(str("target_id"), "Repository")}
	case !single && has("start_id") && has("candidate_limit") && !has("limit"):
		return []map[string]any{anchorRow(str("start_id"), "CloudResource")}
	// Deployment pair: the workload selector's id lookup. The
	// row's own id must echo the selector or the pinned
	// guard discards it as a backend anchor mismatch.
	case single && has("service_name") && str("service_name") == "payments":
		return []map[string]any{{
			"id": "payments", "name": "payments",
			"repo_id": "repo_corpus_1", "defining": []any{},
		}}
	// Deployment pair, service-context leg: the workload
	// context id lookup (RunSingle on workload_id). The row's
	// id must echo the anchored selector or the pinned anchor
	// guard discards it; repo_id unlocks the context legs
	// (DEFINES repository resolve, deployment topology,
	// repository dependencies/infrastructure) and the
	// enrichment graph legs that precede the first PG facet.
	case single && has("workload_id") && str("workload_id") == "payments":
		return []map[string]any{{
			"id": "payments", "name": "payments", "kind": "service",
			"repo_id": "repo_corpus_1",
		}}
	// The DEFINES repository resolve behind the context lookup
	// binds workload_id with its candidate bound; one granted
	// repository row lets the context assemble.
	case !single && has("workload_id") && has("repository_limit"):
		return []map[string]any{{
			"repo_id": "repo_corpus_1", "repo_name": "payments",
		}}
	// Change-surface family: resolver probes bind target.
	// Only the Repository probe resolves, so the traversal
	// anchors a repository and renders the consumers leg too;
	// earlier ladder probes for other labels stay empty.
	case !single && has("target") && str("target") == "payments" && probeLabel(cypher) == "Repository":
		return []map[string]any{{
			"id": "repo_corpus_1", "name": "payments",
			"labels": []any{"Repository"}, "repo_id": "repo_corpus_1",
			"environment": "", "rank": int64(0),
		}}
	// Entity-map: resolver probes bind from. The candidate
	// carries the typed traversal anchor (label, property,
	// value) the neighborhood reads require.
	case !single && has("from") && str("from") == "payments":
		switch label := probeLabel(cypher); label {
		case "Repository", "Workload":
			return []map[string]any{entityMapCandidateRow(label)}
		}
		return nil
	// Resource-investigation: every selector-fanout label
	// query binds selector; the same candidate from each is
	// deduplicated to one resolved anchor, unlocking the
	// section reads. The workloads section binds environment
	// beside resource_id; one instance row unlocks the
	// INSTANCE_OF resolution on instance_ids.
	case !single && has("selector"):
		return []map[string]any{{
			"id": "res_1", "name": "corpus-resource",
			"labels": []any{"CloudResource"}, "resource_type": "corpus_type",
			"provider": "", "environment": "", "repo_id": "repo_corpus_1",
			"config_path": "", "source": "", "resource_id": "res_1",
			"arn": "", "resource_kind": "", "resource_class": "",
		}}
	case !single && has("resource_id") && has("environment"):
		return []map[string]any{{
			"instance_id": "inst_corpus_1", "environment": "",
			"workload_id_raw": "workload_corpus_1", "instance_name": "corpus-instance",
			"relationship_type": "USES", "relationship_reason": "",
		}}
	case !single && has("instance_ids"):
		return []map[string]any{{
			"instance_id": "inst_corpus_1", "workload_id": "workload_corpus_1",
			"workload_name": "corpus-workload", "workload_repo_id": "repo_corpus_1",
		}}
	}
	return nil
}

// anchorRow is the row shape the by-id anchor resolver decodes
// into a resolved single-label anchor.
func anchorRow(id, label string) map[string]any {
	return map[string]any{
		"label": label, "id": id, "name": "corpus-" + id,
		"labels": []any{label}, "uid": "", "repo_id": "",
	}
}

// entityMapCandidateRow is the resolver row the entity-map
// start resolution decodes, anchor fields included.
func entityMapCandidateRow(label string) map[string]any {
	id := "repo_corpus_1"
	if label == "Workload" {
		id = "workload_corpus_1"
	}
	return map[string]any{
		"id": id, "name": "payments", "labels": []any{label},
		"resource_type": "", "data_type": "",
		"repo_id": "repo_corpus_1", "environment": "",
		"anchor_label": label, "anchor_property": "id", "anchor_value": id,
		"rank": int64(0),
	}
}

// probeLabel reads the label a resolver probe anchors on —
// the (n:Label ...) head of its single MATCH — so a shaped
// candidate carries the label that probe would return. It is
// a routing discriminator only; no statement text is asserted
// on anywhere in the corpus.
func probeLabel(cypher string) string {
	index := strings.Index(cypher, "(n:")
	if index < 0 {
		return ""
	}
	rest := cypher[index+len("(n:"):]
	end := strings.IndexFunc(rest, func(r rune) bool { return !isLabelRune(r) })
	if end < 0 {
		return rest
	}
	return rest[:end]
}

// isLabelRune reports whether r can appear in a graph label.
func isLabelRune(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_'
}
