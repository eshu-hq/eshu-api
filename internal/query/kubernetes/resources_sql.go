// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
)

// liveObjectsTable and liveOwnershipTable name the two read models a live
// object read joins. The ownership table (eshu migration 558) is the only
// source of owning_repo_id; the legacy kubernetes_live_objects_current column
// is never read, so a stale value there cannot reach a caller.
const (
	liveObjectsTable   = "kubernetes_live_objects_current"
	liveOwnershipTable = "kubernetes_live_object_ownership_current"
)

// liveObjectColumns is the fixed projection every live object read scans,
// in scanResourceRow order. owning_repo_id sits between lb_hostnames and
// workload_id but is not a column of the objects table, so the page fence
// selects every column here but it and the outer select projects it from the
// ownership table (outerLiveObjectColumns).
var liveObjectColumns = []string{
	"object_id", "cluster_id", "namespace", "kind", "api_version", "name",
	"labels", "desired_replicas", "ready_replicas", "pod_phase", "image_refs",
	"service_account", "node_name", "hostnames", "lb_hostnames",
	"workload_id", "argocd_app", "observed_at", "scope_id",
}

// owningRepoAfter is the column owning_repo_id follows in the scan order.
const owningRepoAfter = "lb_hostnames"

// sqlArgs numbers bound parameters as fragments are appended.
type sqlArgs struct{ values []any }

func (a *sqlArgs) add(v any) string {
	a.values = append(a.values, v)
	return fmt.Sprintf("$%d", len(a.values))
}

// grantPredicate binds the access-scoping bound on scope_id. It returns ""
// for an all-scopes caller.
func grantPredicate(g ResourceGrant, args *sqlArgs) string {
	if g.AllScopes {
		return ""
	}
	return fmt.Sprintf("(scope_id = ANY(%s) OR scope_id = ANY(%s))",
		args.add(array.Of(g.AllowedRepositoryIDs)), args.add(array.Of(g.AllowedScopeIDs)))
}

// pageColumns renders the objects-table select list for the page fence.
// labels is cast to text here so the outer select scans it unchanged.
func pageColumns() string {
	cols := make([]string, len(liveObjectColumns))
	for i, c := range liveObjectColumns {
		if c == "labels" {
			c = "labels::text AS labels"
		}
		cols[i] = c
	}
	return strings.Join(cols, ", ")
}

// outerLiveObjectColumns renders the final select list over the fenced rows
// (src) in scanResourceRow order, with owner as the owning_repo_id column.
func outerLiveObjectColumns(src, owner string) string {
	cols := make([]string, 0, len(liveObjectColumns)+1)
	for _, c := range liveObjectColumns {
		cols = append(cols, src+"."+c)
		if c == owningRepoAfter {
			cols = append(cols, owner)
		}
	}
	return strings.Join(cols, ", ")
}

// owningRepoProjection renders the owning_repo_id column from the ownership
// row joined as own. It is the SQL twin of ResourceGrant.allowsID: an
// all-scopes caller sees every owner, and a scoped caller sees only an owner
// inside its grant union (the $grant_ids set the graph reads bind), with every
// other owner redacted to "" so a row visible by scope never discloses a
// repository the caller holds no grant on. The comparison is exact; allowsID
// also trims the candidate, but the reducer only writes canonical ids, so the
// SQL form can only be stricter, never looser.
func owningRepoProjection(g ResourceGrant, args *sqlArgs) string {
	if g.AllScopes {
		return "COALESCE(own.owning_repo_id, '') AS owning_repo_id"
	}
	ids := args.add(array.Of(g.grantIDs()))
	return "CASE WHEN own.owning_repo_id IS NOT NULL AND own.owning_repo_id = ANY(" + ids +
		") THEN own.owning_repo_id ELSE '' END AS owning_repo_id"
}

// splitKeys returns the zipped cluster and object id arrays of keys.
func splitKeys(keys []ObjectKey) (clusters, objects []string) {
	clusters = make([]string, 0, len(keys))
	objects = make([]string, 0, len(keys))
	for _, k := range keys {
		clusters = append(clusters, k.ClusterID)
		objects = append(objects, k.ObjectID)
	}
	return clusters, objects
}

// unnestKeys renders the zipped (cluster_id, object_id) pairs of keys. UNNEST
// of two arrays pairs them by position, so a cluster and object from different
// pairs never cross-match.
func unnestKeys(keys []ObjectKey, args *sqlArgs) string {
	clusters, objects := splitKeys(keys)
	return "UNNEST(" + args.add(array.Of(clusters)) + "::text[], " + args.add(array.Of(objects)) +
		"::text[]) AS k(cluster_id, object_id)"
}

// repoKeysCTE renders the keys CTE a repo_id read probes the objects table
// with, one indexed lookup per key: every object the ownership table assigns to repo_id (served
// by the (owning_repo_id, cluster_id, object_id) index), plus the keys the
// graph GitOps binding resolved.
func repoKeysCTE(m ResourceMatch, args *sqlArgs) string {
	query := "keys AS (\nSELECT cluster_id, object_id FROM " + liveOwnershipTable +
		"\nWHERE owning_repo_id = " + args.add(m.RepoID)
	if len(m.RepoObjectKeys) > 0 {
		query += "\nUNION\nSELECT k.cluster_id, k.object_id FROM " + unnestKeys(m.RepoObjectKeys, args)
	}
	return query + "\n)"
}

// lookupKeysCTE renders the keys CTE of a keyed lookup. DISTINCT keeps a
// repeated key from repeating its row, as set membership never did.
func lookupKeysCTE(keys []ObjectKey, args *sqlArgs) string {
	return "keys AS (\nSELECT DISTINCT k.cluster_id, k.object_id FROM " + unnestKeys(keys, args) + "\n)"
}

// repoReadable reports whether the owning repo arm of m may run for grant.
// A repo_id the caller holds no grant on matches no owning rows: the handler
// short-circuits on the binding, and this gate keeps a direct store caller
// from reading another repository's rows through the owner arm.
func repoReadable(m ResourceMatch, g ResourceGrant) bool {
	return m.RepoID == "" || g.allowsID(m.RepoID)
}

// browseOrder is the ORDER BY of every live object page, unqualified.
const browseOrder = "ORDER BY cluster_id, namespace, kind, name, object_id"

// qualifiedBrowseOrder is browseOrder over the rows of src.
func qualifiedBrowseOrder(src string) string {
	return "ORDER BY " + src + ".cluster_id, " + src + ".namespace, " + src + ".kind, " + src + ".name, " + src + ".object_id"
}

// scanBody renders the page fence body of a plain scan: the browse or filter
// scan of the objects table, ordered and bounded.
func scanBody(preds []string, limit string) string {
	return "SELECT " + pageColumns() + "\nFROM " + liveObjectsTable + whereClause(preds) + "\n" + browseOrder + "\nLIMIT " + limit
}

// keyedBody renders the fence body of a keys-driven read: one indexed probe
// of the objects table per key (the primary key or object_idx), written as a
// LATERAL subquery with LIMIT 1 that the planner cannot flatten into a hash
// join, then the ordered, bounded sort of the probed rows. Without it the planner prefers hashing the whole
// objects table once the key set reaches a few hundred rows, which makes the
// read cost the table size instead of the key count. The primary key is
// unique, so LIMIT 1 drops nothing. preds filter inside the probe, so the
// objects-table predicates keep their unqualified names.
func keyedBody(preds []string, limit string) string {
	probe := append([]string{"cluster_id = keys.cluster_id", "object_id = keys.object_id"}, preds...)
	return "SELECT obj.*\nFROM keys\nCROSS JOIN LATERAL (\nSELECT " + pageColumns() + "\nFROM " + liveObjectsTable +
		whereClause(probe) + "\nLIMIT 1\n) AS obj\n" + qualifiedBrowseOrder("obj") + "\nLIMIT " + limit
}

// liveRowsQuery renders the shared two-stage live object read: the fenced
// page or bound CTE reads at most limit rows from the objects table in browse
// order, then the final select joins the ownership table to those rows only,
// one primary-key probe per row (a LATERAL subquery with LIMIT 1 again, so
// the planner cannot hash the whole ownership table for a 201-row page), and
// re-applies browse order.
func livePagedRowsQuery(body, owner string) string {
	return "WITH bound AS MATERIALIZED (\n" + body + "\n)\nSELECT " + outerLiveObjectColumns("bound", owner) +
		"\nFROM bound\nLEFT JOIN LATERAL (\nSELECT o.owning_repo_id FROM " + liveOwnershipTable +
		" AS o\nWHERE o.cluster_id = bound.cluster_id AND o.object_id = bound.object_id\nLIMIT 1\n) AS own ON true\n" +
		qualifiedBrowseOrder("bound")
}

func liveBoundRowsQuery(keysCTE, body, owner string) string {
	return "WITH " + keysCTE + ",\nbound AS MATERIALIZED (\n" + body + "\n)\nSELECT " + outerLiveObjectColumns("bound", owner) +
		"\nFROM bound\nLEFT JOIN LATERAL (\nSELECT o.owning_repo_id FROM " + liveOwnershipTable +
		" AS o\nWHERE o.cluster_id = bound.cluster_id AND o.object_id = bound.object_id\nLIMIT 1\n) AS own ON true\n" +
		qualifiedBrowseOrder("bound")
}

// matchPredicates returns one fixed, parameter-bound fragment per set filter.
// No caller value is ever formatted into SQL text. Each equality on a column
// with a partial "<> ”" index repeats that predicate, so a generic plan can
// still prove the partial-index implication.
func matchPredicates(m ResourceMatch, args *sqlArgs) ([]string, error) {
	var out []string
	if m.ClusterID != "" {
		out = append(out, "cluster_id = "+args.add(m.ClusterID))
	}
	if m.Namespace != "" {
		out = append(out, "namespace = "+args.add(m.Namespace))
	}
	if m.Kind != "" {
		out = append(out, "kind = "+args.add(m.Kind))
	}
	if m.Query != "" {
		out = append(out, "name ILIKE "+args.add("%"+escapeLikePattern(m.Query)+"%"))
	}
	if m.HasLabel {
		raw, err := json.Marshal(map[string]string{m.LabelKey: m.LabelValue})
		if err != nil {
			return nil, fmt.Errorf("encode label filter: %w", err)
		}
		out = append(out, "labels @> "+args.add(string(raw))+"::jsonb")
	}
	if m.ImageRef != "" {
		out = append(out, "image_refs @> ARRAY["+args.add(m.ImageRef)+"]::text[]")
	}
	if m.ServiceAccount != "" {
		out = append(out, "service_account = "+args.add(m.ServiceAccount)+" AND service_account <> ''")
	}
	if m.NodeName != "" {
		out = append(out, "node_name = "+args.add(m.NodeName)+" AND node_name <> ''")
	}
	if m.WorkloadID != "" {
		out = append(out, "workload_id = "+args.add(m.WorkloadID)+" AND workload_id <> ''")
	}
	if m.Environment != "" {
		out = append(out, "environment = "+args.add(m.Environment)+" AND environment <> ''")
	}
	return out, nil
}

func whereClause(preds []string) string {
	if len(preds) == 0 {
		return ""
	}
	return "\nWHERE " + strings.Join(preds, "\n  AND ")
}

// errRepoNotGranted marks a repo_id read the caller's grant excludes. The
// handler and store answer it with an empty result before building SQL, so
// reaching a builder with it is a caller bug, not a runtime state.
var errRepoNotGranted = errors.New("kubernetes resource repo_id is not granted")

// BuildListResourcesQuery returns the exact list statement and arguments the
// store runs, so live EXPLAIN proofs plan the shipped SQL. Rows come back in
// browse-index order (cluster_id, namespace, kind, name, object_id).
//
// The browse or filter scan stays on kubernetes_live_objects_current inside a
// MATERIALIZED page fence that carries the ORDER BY and LIMIT; the ownership
// table is joined only outside the fence, so the join costs at most Limit
// primary-key probes. A repo_id read first resolves its keys (the ownership
// rows of that repository plus the graph-bound keys) and joins them to the
// objects table by primary key inside the fence, instead of walking
// browse_idx in ORDER BY order and filtering until LIMIT, which costs the
// table size when the repository's rows are sparse.
func BuildListResourcesQuery(f ResourceFilter) (string, []any, error) {
	if !repoReadable(f.Match, f.Grant) {
		return "", nil, errRepoNotGranted
	}
	args := &sqlArgs{}
	preds, err := matchPredicates(f.Match, args)
	if err != nil {
		return "", nil, err
	}
	if g := grantPredicate(f.Grant, args); g != "" {
		preds = append(preds, g)
	}
	if f.After != nil {
		preds = append(preds, fmt.Sprintf("(cluster_id, namespace, kind, name, object_id) > (%s, %s, %s, %s, %s)",
			args.add(f.After.ClusterID), args.add(f.After.Namespace), args.add(f.After.Kind),
			args.add(f.After.Name), args.add(f.After.ObjectID)))
	}
	if f.Match.RepoID == "" {
		limit := args.add(f.Limit)
		return livePagedRowsQuery(scanBody(preds, limit), owningRepoProjection(f.Grant, args)), args.values, nil
	}
	keys := repoKeysCTE(f.Match, args)
	limit := args.add(f.Limit)
	return liveBoundRowsQuery(keys, keyedBody(preds, limit), owningRepoProjection(f.Grant, args)), args.values, nil
}

// summaryGroupColumn maps the closed group_by vocabulary to its column. The
// returned text is a compile-time constant per value, never caller input.
func summaryGroupColumn(g ResourceGroupBy) (string, bool) {
	switch g {
	case GroupByCluster:
		return "cluster_id", true
	case GroupByNamespace:
		return "namespace", true
	case GroupByKind:
		return "kind", true
	case GroupByEnvironment:
		return "environment", true
	case GroupByNodeInstanceType:
		return "node_instance_type", true
	default:
		return "", false
	}
}

// BuildResourceSummaryQuery returns the exact grouped count statement and
// arguments. The window aggregates report totals across every bucket before
// LIMIT cuts the page. The unbound "" bucket is kept, not filtered.
func BuildResourceSummaryQuery(f ResourceSummaryFilter) (string, []any, error) {
	column, ok := summaryGroupColumn(f.GroupBy)
	if !ok {
		return "", nil, fmt.Errorf("%w: unsupported group_by %q", errInvalidResourceFilter, f.GroupBy)
	}
	if f.Offset < 0 || f.Offset > resourceSummaryMaxOffset {
		return "", nil, fmt.Errorf("%w: offset must be between 0 and %d", errInvalidResourceFilter, resourceSummaryMaxOffset)
	}
	if !repoReadable(f.Match, f.Grant) {
		return "", nil, errRepoNotGranted
	}
	args := &sqlArgs{}
	preds, err := matchPredicates(f.Match, args)
	if err != nil {
		return "", nil, err
	}
	if g := grantPredicate(f.Grant, args); g != "" {
		preds = append(preds, g)
	}
	prefix, grouped := "", "SELECT "+column+" AS bucket, COUNT(*) AS object_count,\n"+
		"         MAX(observed_at) AS latest_observed_at, MIN(observed_at) AS earliest_observed_at\n"+
		"  FROM "+liveObjectsTable+whereClause(preds)+"\n  GROUP BY "+column
	if f.Match.RepoID != "" {
		// Only a repo_id summary joins the ownership keys; every other summary
		// reads the objects table alone and carries no ownership overhead. The
		// keys probe the objects table by primary key, as the list does.
		probe := append([]string{"cluster_id = keys.cluster_id", "object_id = keys.object_id"}, preds...)
		prefix = "WITH " + repoKeysCTE(f.Match, args) + "\n"
		grouped = "SELECT obj." + column + " AS bucket, COUNT(*) AS object_count,\n" +
			"         MAX(obj.observed_at) AS latest_observed_at, MIN(obj.observed_at) AS earliest_observed_at\n" +
			"  FROM keys\n  CROSS JOIN LATERAL (\n  SELECT " + column + ", observed_at\n  FROM " + liveObjectsTable +
			whereClause(probe) + "\n  LIMIT 1\n  ) AS obj\n  GROUP BY obj." + column
	}
	query := prefix + `SELECT bucket, object_count, latest_observed_at, earliest_observed_at,
       COUNT(*) OVER () AS total_buckets,
       SUM(object_count) OVER () AS total_objects,
       MAX(latest_observed_at) OVER () AS max_observed_at
FROM (
  ` + grouped + `
) AS grouped
ORDER BY bucket
LIMIT ` + args.add(f.Limit)
	if f.Offset > 0 {
		query += "\nOFFSET " + args.add(f.Offset)
	}
	return query, args.values, nil
}

// BuildLookupLiveObjectsQuery returns the exact identity lookup statement. An
// object id lookup reads its bounded rows from the objects table; a keyed
// lookup zips its (cluster_id, object_id) pairs through UNNEST and joins them
// to the objects table by primary key, so it reads at most len(Keys) rows. In
// both, the ownership table joins outside the fence.
func BuildLookupLiveObjectsQuery(l LiveObjectLookup) (string, []any, error) {
	args := &sqlArgs{}
	var preds []string
	if l.ObjectID == "" && len(l.Keys) == 0 {
		return "", nil, fmt.Errorf("%w: object_id or keys are required", errInvalidResourceFilter)
	}
	if l.ObjectID != "" {
		preds = append(preds, "object_id = "+args.add(l.ObjectID))
		if l.ClusterID != "" {
			preds = append(preds, "cluster_id = "+args.add(l.ClusterID))
		}
	}
	if g := grantPredicate(l.Grant, args); g != "" {
		preds = append(preds, g)
	}
	if l.ObjectID != "" {
		limit := args.add(l.Limit)
		return livePagedRowsQuery(scanBody(preds, limit), owningRepoProjection(l.Grant, args)), args.values, nil
	}
	keys := lookupKeysCTE(l.Keys, args)
	limit := args.add(l.Limit)
	return liveBoundRowsQuery(keys, keyedBody(preds, limit), owningRepoProjection(l.Grant, args)), args.values, nil
}
