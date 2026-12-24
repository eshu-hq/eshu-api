// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

// contentContainmentEdgeType is CONTAINS: written for every content-entity
// label (including every SQL entity label) by the generic File-to-entity
// containment writer.
const contentContainmentEdgeType = "CONTAINS"

// contentContainmentEdgeReason is the human-readable reason recorded for
// contentContainmentEdgeType in the materialized-edge registry.
const contentContainmentEdgeReason = "generic File->entity containment writer (cypher.buildEntityStatementsWithContainment)"

// sqlRelationshipMaterializedEdgeTypes records the SQL-domain relationship
// types materialized by the canonical SQL edge writer (Seam 5: hoisted from
// storage/cypher/edge/writer so querycontract carries zero cypher deps).
var sqlRelationshipMaterializedEdgeTypes = map[string]string{
	"QUERIES_TABLE":    "Parser embedded SQL evidence resolved a function table query edge",
	"REFERENCES_TABLE": "SQL table metadata resolved a foreign-key table reference edge",
	"READS_FROM":       "SQL view/function metadata resolved a table read edge",
	"WRITES_TO":        "SQL routine metadata resolved a table write edge",
	"HAS_COLUMN":       "SQL entity metadata resolved a table-column containment edge",
	"TRIGGERS":         "SQL entity metadata resolved a trigger edge",
	"EXECUTES":         "SQL trigger metadata resolved a routine execution edge",
	"INDEXES":          "SQL entity metadata resolved an index-to-table edge",
	"MIGRATES":         "SQL migration metadata resolved a migration-to-target edge",
}

// crossplaneMaterializedEdgeTypes records Crossplane canonical edge types
// materialized by the Crossplane edge writer (Seam 5).
var crossplaneMaterializedEdgeTypes = map[string]string{
	"SATISFIED_BY": "Crossplane Claim or direct Composite Resource (K8sResource) resolved against exactly one CrossplaneXRD by (group, kind) == (spec.group, spec.claimNames.kind) or (spec.group, spec.names.kind)",
}

// fluxMaterializedEdgeTypes records Flux canonical edge types materialized by
// the Flux edge writer (Seam 5).
var fluxMaterializedEdgeTypes = map[string]string{
	"RECONCILES_FROM": "FluxKustomization spec.sourceRef or FluxHelmRelease spec.chart.spec.sourceRef/spec.chartRef resolved against exactly one source CR (FluxGitRepository/FluxOCIRepository/FluxBucket/FluxHelmRepository) via the shared deterministic same-repo namespace/name tiers (T1-T4); never fabricated across a namespace mismatch, dangling ref, unresolved ambiguity, an unmapped ref kind (chartRef kind HelmChart is deliberately never linked -- it names a different graph label, the Chart.yaml directory), or an invalid both-chart-and-chartRef HelmRelease",
}

// structuralEdgeTypes are core structural graph relationships with a real
// writer that are outside the SQL-relationship and content-containment
// domains this registry otherwise derives from.
var structuralEdgeTypes = map[string]string{
	"DEPENDS_ON":                 "repository dependency edge writer (reducer/code_import_repo_edge.go, reducer/manifestdep/repo_edge.go, reducer/package_consumption_repo_edge.go, reducer/dependency_domain.go)",
	"REPO_CONTAINS":              "generic Repository->File containment writer (cypher/canonical_node_cypher.go MERGE (r)-[:REPO_CONTAINS]->(f))",
	"DEPLOYS_FROM":               "canonical repository relationship edge writer (cypher/canonical/node/relationships_edges.go)",
	"DISCOVERS_CONFIG_IN":        "canonical repository relationship edge writer (cypher/canonical/node/relationships_edges.go)",
	"PROVISIONS_DEPENDENCY_FOR":  "canonical repository relationship edge writer (cypher/canonical/node/relationships_edges.go)",
	"USES_MODULE":                "canonical repository relationship edge writer (cypher/canonical/node/relationships_edges.go)",
	"READS_CONFIG_FROM":          "canonical repository relationship edge writer (cypher/canonical/node/relationships_edges.go)",
	"CORRELATES_DEPLOYABLE_UNIT": "deployable-unit correlation edge writer (cypher/canonical/node/deployable_unit_edges.go)",
}

// EdgeCoverage reports whether a graph relationship type is written by a
// known edge writer, and if not, why.
type EdgeCoverage struct {
	// EdgeType is the graph relationship type name (e.g. "INDEXES").
	EdgeType string
	// Materialized is true when a known writer produces this edge type.
	Materialized bool
	// Reason is a short human-readable explanation: the write-reason string
	// recorded on the edge when Materialized is true, or "no_writer" when
	// Materialized is false.
	Reason string
}

func materializedEdgeTypes() map[string]string {
	out := make(map[string]string, len(sqlRelationshipMaterializedEdgeTypes)+1+len(structuralEdgeTypes)+len(crossplaneMaterializedEdgeTypes)+len(fluxMaterializedEdgeTypes))
	for edgeType, reason := range sqlRelationshipMaterializedEdgeTypes {
		out[edgeType] = reason
	}
	out[contentContainmentEdgeType] = contentContainmentEdgeReason
	for edgeType, reason := range structuralEdgeTypes {
		out[edgeType] = reason
	}
	for edgeType, reason := range crossplaneMaterializedEdgeTypes {
		out[edgeType] = reason
	}
	for edgeType, reason := range fluxMaterializedEdgeTypes {
		out[edgeType] = reason
	}
	return out
}

// EdgeMaterializationCoverage reports whether edgeType is materialized by a
// known writer.
func EdgeMaterializationCoverage(edgeType string) EdgeCoverage {
	reasons := materializedEdgeTypes()
	if reason, ok := reasons[edgeType]; ok {
		return EdgeCoverage{EdgeType: edgeType, Materialized: true, Reason: reason}
	}
	return EdgeCoverage{EdgeType: edgeType, Materialized: false, Reason: "no_writer"}
}

// MaterializedEdgeTypeSet returns the set of edge types this registry knows
// to be materialized.
func MaterializedEdgeTypeSet() map[string]struct{} {
	reasons := materializedEdgeTypes()
	out := make(map[string]struct{}, len(reasons))
	for edgeType := range reasons {
		out[edgeType] = struct{}{}
	}
	return out
}
