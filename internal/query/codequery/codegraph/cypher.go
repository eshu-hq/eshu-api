// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// codeSymbolLabels is the closed Neo4j label disjunction for code symbols.
const codeSymbolLabels = "Function|Class|Struct|Interface|TypeAlias"

// BuildChangedFileSymbolsCypher renders the parameterized Repository-anchored
// read that loads candidate enclosing symbols for the changed relative paths.
func BuildChangedFileSymbolsCypher(
	repoID string,
	changedPaths []string,
	access querycontract.RepositoryAccessFilter,
) (string, map[string]any) {
	params := map[string]any{
		"repo_id":           strings.TrimSpace(repoID),
		"changed_paths":     changedPaths,
		"symbol_scan_limit": changedFileSymbolScanLimit + 1,
	}
	predicates := []string{"f.relative_path IN $changed_paths"}
	if access.Scoped() {
		params = access.GraphParams(params)
		predicates = append(predicates, access.GraphConditionOnProperty("r", "id"))
	}
	cypher := `MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)-[:CONTAINS]->(e:` + codeSymbolLabels + `)
WHERE ` + strings.Join(predicates, " AND ") + `
RETURN coalesce(e.uid, e.id) AS uid,
       e.name AS name,
       e.qualified_name AS qualified_name,
       labels(e) AS labels,
       f.relative_path AS path,
       coalesce(e.language, f.language, '') AS language,
       e.start_line AS start_line,
       e.end_line AS end_line,
       coalesce(e.repo_id, r.id) AS repo_id,
       e.signature AS signature,
       e.receiver AS receiver,
       e.module_path AS module_path,
       e.extractor AS extractor,
       e.is_test AS is_test,
       e.exported AS exported,
       e.content_hash AS content_hash
ORDER BY path ASC, start_line ASC, uid ASC
LIMIT $symbol_scan_limit`
	return cypher, params
}

func upstreamPerTargetCap(targetCount, maxCallersPerSymbol int) int {
	if maxCallersPerSymbol < 1 {
		maxCallersPerSymbol = sdkcg.DefaultMaxCallersPerSymbol
	}
	capPerTarget := (maxCallersPerSymbol + 1) * 4
	if targetCount > 0 && capPerTarget*targetCount > maxUpstreamCallerScanLimit {
		capPerTarget = maxUpstreamCallerScanLimit / targetCount
		if capPerTarget < 1 {
			capPerTarget = 1
		}
	}
	if capPerTarget > maxUpstreamCallerScanLimit {
		capPerTarget = maxUpstreamCallerScanLimit
	}
	return capPerTarget
}

// BuildUpstreamCallersCypher renders the parameterized bounded-depth upstream
// CALLS traversal from target symbol UIDs using a per-target Neo4j 5.23+ scoped
// CALL (target) subquery so one high-fan-in target cannot starve sibling targets.
// Traversal depth is strictly clamped to [1, sdkcg.MaxDetectChangesDepth],
// every hop enforces repository grants when scoped, and per_target_limit probes
// cap + 1 rows for honest scan-cap truncation detection.
func BuildUpstreamCallersCypher(
	targetUIDs []string,
	maxDepth int,
	maxCallersPerSymbol int,
	access querycontract.RepositoryAccessFilter,
) (string, map[string]any) {
	if maxDepth < 1 {
		maxDepth = 1
	}
	if maxDepth > sdkcg.MaxDetectChangesDepth {
		maxDepth = sdkcg.MaxDetectChangesDepth
	}
	perTargetCap := upstreamPerTargetCap(len(targetUIDs), maxCallersPerSymbol)

	params := map[string]any{
		"target_uids":      targetUIDs,
		"per_target_limit": perTargetCap + 1,
	}
	pathPredicates := []string{"caller <> target"}
	if access.Scoped() {
		params = access.GraphParams(params)
		pathPredicates = append(pathPredicates, "all(node IN nodes(path) WHERE "+access.GraphConditionOnProperty("node", "repo_id")+")")
	}

	var b strings.Builder
	b.WriteString("UNWIND $target_uids AS target_uid\n")
	b.WriteString("MATCH (target:" + codeSymbolLabels + " {uid: target_uid})\n")
	b.WriteString("CALL (target) {\n")
	b.WriteString("  MATCH path = (caller:" + codeSymbolLabels + ")-[rels:CALLS*1..")
	fmt.Fprint(&b, maxDepth)
	b.WriteString("]->(target)\n")
	b.WriteString("  WHERE " + strings.Join(pathPredicates, " AND ") + "\n")
	b.WriteString(`  WITH caller, length(path) AS path_depth, head(rels) AS hop_rel
  ORDER BY path_depth ASC
  WITH caller,
       min(path_depth) AS depth,
       head(collect(hop_rel)) AS first_rel
  OPTIONAL MATCH (caller)<-[:CONTAINS]-(caller_file:File)
  WITH caller, depth, first_rel, head(collect(caller_file)) AS caller_file
  RETURN caller,
         coalesce(caller.uid, caller.id) AS caller_uid,
         caller_file,
         depth,
         first_rel
  ORDER BY depth ASC, caller_uid ASC
  LIMIT $per_target_limit
}
RETURN target_uid,
       caller_uid,
       caller.name AS name,
       caller.qualified_name AS qualified_name,
       labels(caller) AS labels,
       coalesce(caller.relative_path, caller_file.relative_path, '') AS path,
       coalesce(caller.language, caller_file.language, '') AS language,
       caller.start_line AS start_line,
       caller.end_line AS end_line,
       coalesce(caller.repo_id, '') AS repo_id,
       caller.signature AS signature,
       caller.receiver AS receiver,
       caller.module_path AS module_path,
       caller.extractor AS extractor,
       caller.is_test AS is_test,
       caller.exported AS exported,
       caller.content_hash AS content_hash,
       depth,
       first_rel.resolution_method AS resolution_method,
       first_rel.line_number AS call_line
ORDER BY target_uid ASC, depth ASC, caller_uid ASC`)
	return b.String(), params
}

// BuildAffectedServicesCypher resolves distinct workload/service names defined
// by impacted repositories, probing affectedServiceScanLimit + 1 rows under
// grant scope.
func BuildAffectedServicesCypher(
	repoIDs []string,
	access querycontract.RepositoryAccessFilter,
) (string, map[string]any) {
	params := map[string]any{
		"repo_ids":      repoIDs,
		"service_limit": affectedServiceScanLimit + 1,
	}
	predicates := []string{"r.id IN $repo_ids"}
	if access.Scoped() {
		params = access.GraphParams(params)
		predicates = append(predicates, access.GraphConditionOnProperty("r", "id"))
	}
	cypher := `MATCH (r:Repository)-[:DEFINES]->(w:Workload)
WHERE ` + strings.Join(predicates, " AND ") + `
RETURN DISTINCT w.name AS service_name
ORDER BY service_name ASC
LIMIT $service_limit`
	return cypher, params
}

// BuildRepoMapSummaryCypher counts files and collects distinct languages for
// one repository anchored on :Repository {id: $repo_id}.
func BuildRepoMapSummaryCypher(
	repoID string,
	access querycontract.RepositoryAccessFilter,
) (string, map[string]any) {
	params := map[string]any{"repo_id": strings.TrimSpace(repoID)}
	whereClause := ""
	if access.Scoped() {
		params = access.GraphParams(params)
		whereClause = "\nWHERE " + access.GraphConditionOnProperty("r", "id")
	}
	cypher := `MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)` + whereClause + `
RETURN count(DISTINCT f) AS file_count,
       collect(DISTINCT coalesce(f.language, f.lang, '')) AS languages`
	return cypher, params
}

// BuildRepoMapSymbolsCypher loads bounded repository symbols with incoming and
// outgoing CALLS degrees computed via scoped CALL subqueries.
func BuildRepoMapSymbolsCypher(
	repoID string,
	access querycontract.RepositoryAccessFilter,
) (string, map[string]any) {
	params := map[string]any{
		"repo_id":           strings.TrimSpace(repoID),
		"symbol_scan_limit": repoMapSymbolScanLimit + 1,
	}
	whereClause := ""
	if access.Scoped() {
		params = access.GraphParams(params)
		whereClause = "\nWHERE " + access.GraphConditionOnProperty("r", "id")
	}
	cypher := `MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)-[:CONTAINS]->(e:` + codeSymbolLabels + `)` + whereClause + `
CALL (e) {
  OPTIONAL MATCH (caller:` + codeSymbolLabels + ` {repo_id: $repo_id})-[:CALLS]->(e)
  RETURN count(caller) AS in_degree
}
CALL (e) {
  OPTIONAL MATCH (e)-[:CALLS]->(callee:` + codeSymbolLabels + ` {repo_id: $repo_id})
  RETURN count(callee) AS out_degree
}
RETURN coalesce(e.uid, e.id) AS uid,
       e.name AS name,
       e.qualified_name AS qualified_name,
       labels(e) AS labels,
       f.relative_path AS path,
       e.start_line AS start_line,
       coalesce(e.language, f.language, '') AS language,
       e.extractor AS extractor,
       e.module_path AS module_path,
       in_degree,
       out_degree
ORDER BY in_degree DESC, out_degree DESC, path ASC, start_line ASC, uid ASC
LIMIT $symbol_scan_limit`
	return cypher, params
}

// BuildRepoMapImportsCypher loads bounded file-to-module import edges for one
// repository to populate inter-cluster ImportsOut and IncomingRefs.
func BuildRepoMapImportsCypher(
	repoID string,
	access querycontract.RepositoryAccessFilter,
) (string, map[string]any) {
	params := map[string]any{
		"repo_id":           strings.TrimSpace(repoID),
		"import_scan_limit": repoMapImportScanLimit + 1,
	}
	whereClause := ""
	if access.Scoped() {
		params = access.GraphParams(params)
		whereClause = "\nWHERE " + access.GraphConditionOnProperty("r", "id")
	}
	cypher := `MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)-[rel:IMPORTS]->(m:Module)` + whereClause + `
RETURN f.relative_path AS source_path,
       m.name AS target_module
ORDER BY source_path ASC, target_module ASC
LIMIT $import_scan_limit`
	return cypher, params
}
